package dns

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type failingCheckControl struct{ *testControl }

func (f failingCheckControl) Check(context.Context, string, string) error {
	return errors.New("injected checkzone failure")
}

func TestActivationRejectsInvalidCandidatesBeforeChangingCurrent(t *testing.T) {
	root := t.TempDir()
	control := &testControl{root: root, active: map[string]uint32{}}
	makeCandidate := func(name, serial, addr string) string {
		t.Helper()
		dir := t.TempDir()
		body := "$ORIGIN " + name + ".\n$TTL 300\n@ IN SOA ns.example.net. hostmaster.example.net. ( " + serial + " 3600 600 604800 300 )\napp IN A " + addr + "\n"
		if err := os.WriteFile(filepath.Join(dir, name+".zone"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	first := makeCandidate("example.test", "10", "192.0.2.10")
	if _, err := Activate(t.Context(), root, first, ActivationOptions{Initialize: true}, control); err != nil {
		t.Fatal(err)
	}
	control.active["example.test"] = 10
	old := mustReadCurrent(t, root)
	changed := makeCandidate("example.test", "11", "192.0.2.11")
	empty := t.TempDir()
	malformed := t.TempDir()
	if err := os.WriteFile(filepath.Join(malformed, "example.test.zone"), []byte("not a zone"), 0600); err != nil {
		t.Fatal(err)
	}
	unexpected := t.TempDir()
	if err := os.WriteFile(filepath.Join(unexpected, "unrelated.txt"), []byte("contents"), 0600); err != nil {
		t.Fatal(err)
	}
	unsafe := makeCandidate("example.test", "11", "192.0.2.11")
	if err := os.Chmod(filepath.Join(unsafe, "example.test.zone"), 0666); err != nil {
		t.Fatal(err)
	}
	negative := -1
	for _, tc := range []struct {
		name, candidate, want string
		options               ActivationOptions
		zoneControl           ZoneControl
	}{
		{"negative removal limit", changed, "non-negative", ActivationOptions{MaxRemovedRecords: &negative}, control},
		{"reinitialize active store", changed, "absent current link", ActivationOptions{Initialize: true}, control},
		{"missing candidate", filepath.Join(t.TempDir(), "missing"), "read candidate snapshot", ActivationOptions{}, control},
		{"empty candidate", empty, "invalid number", ActivationOptions{}, control},
		{"unexpected file", unexpected, "unexpected snapshot entry", ActivationOptions{}, control},
		{"malformed zone", malformed, "generated snapshot format", ActivationOptions{}, control},
		{"writable zone", unsafe, "not be writable", ActivationOptions{}, control},
		{"changed zone name", makeCandidate("other.test", "11", "192.0.2.11"), "managed zone set changed", ActivationOptions{}, control},
		{"stale serial", makeCandidate("example.test", "9", "192.0.2.11"), "needs a newer serial", ActivationOptions{}, control},
		{"checkzone failure", changed, "injected checkzone failure", ActivationOptions{}, failingCheckControl{control}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := Activate(t.Context(), root, tc.candidate, tc.options, tc.zoneControl); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("activation error=%v want %q", err, tc.want)
			}
			if mustReadCurrent(t, root) != old || control.reloads != 0 || control.active["example.test"] != 10 {
				t.Fatal("rejected candidate changed active DNS")
			}
		})
	}
	control.active["example.test"] = 9
	if _, err := Activate(t.Context(), root, changed, ActivationOptions{}, control); err == nil || !strings.Contains(err.Error(), "does not match the active snapshot") {
		t.Fatalf("served serial mismatch accepted: %v", err)
	}
	if mustReadCurrent(t, root) != old || control.reloads != 0 {
		t.Fatal("serial mismatch changed active DNS")
	}
}

func TestDNSRecoveryRejectsUnsafeRecords(t *testing.T) {
	first := "generation-123"
	second := "generation-456"
	third := "generation-789"
	for _, tc := range []struct {
		name, record, want string
		mode               os.FileMode
	}{
		{"public record", first + "\n" + second + "\n" + third + "\n", "invalid DNS recovery record", 0644},
		{"truncated record", first + "\n" + second + "\n", "invalid DNS recovery record", 0600},
		{"path traversal", first + "\n../outside\n" + third + "\n", "invalid generation", 0600},
		{"duplicate target", first + "\n" + first + "\n" + third + "\n", "invalid generation", 0600},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			lock := filepath.Join(root, ".dns-apply-lock")
			if err := os.Mkdir(lock, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(lock, "recovery")
			if err := os.WriteFile(path, []byte(tc.record), tc.mode); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, tc.mode); err != nil {
				t.Fatal(err)
			}
			control := &testControl{root: root, active: map[string]uint32{}}
			if err := RecoverZones(t.Context(), root, control, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unsafe recovery accepted: %v", err)
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != tc.record || control.reloads != 0 || control.queries != 0 {
				t.Fatalf("rejected recovery changed record or NSD: %v", err)
			}
		})
	}
}

func TestStartupFailureWithoutPreviousZonesLeavesNoActiveSnapshot(t *testing.T) {
	root, candidate := t.TempDir(), t.TempDir()
	body := "$ORIGIN example.test.\n$TTL 300\n@ IN SOA ns.example.net. hostmaster.example.net. ( 1 3600 600 604800 300 )\n"
	if err := os.WriteFile(filepath.Join(candidate, "example.test.zone"), []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	control := &testControl{root: root, active: map[string]uint32{}}
	var memberships [][]string
	reconfigure := func(_ context.Context, names []string) error {
		memberships = append(memberships, append([]string(nil), names...))
		if len(names) != 0 {
			return errors.New("injected reconfigure failure")
		}
		return nil
	}
	if err := PrepareZones(t.Context(), root, candidate, control, reconfigure); err == nil || !strings.Contains(err.Error(), "injected reconfigure failure") {
		t.Fatalf("failed startup: %v", err)
	}
	if len(memberships) != 2 || len(memberships[0]) != 1 || len(memberships[1]) != 0 {
		t.Fatalf("initial failed startup did not restore empty membership: %v", memberships)
	}
	if _, err := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(err) {
		t.Fatalf("failed startup left a current snapshot: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, ".dns-apply-lock", "startup-recovery")); !os.IsNotExist(err) {
		t.Fatalf("successful rollback left recovery record: %v", err)
	}
}

func TestDNSRecoveryRejectsAmbiguousStartupState(t *testing.T) {
	root := t.TempDir()
	lock := filepath.Join(root, ".dns-apply-lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if err := recordDNSChange(lock, "startup-recovery", "", "generation-123"); err != nil {
		t.Fatal(err)
	}
	control := &testControl{root: root, active: map[string]uint32{}}
	if err := RecoverZones(t.Context(), root, control, nil); err == nil || !strings.Contains(err.Error(), "requires the managed NSD include") {
		t.Fatalf("startup recovery without reconfiguration accepted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(lock, "startup-recovery")); err != nil {
		t.Fatal(err)
	}
	if err := recordDNSChange(lock, "recovery", "generation-123", "generation-456", "generation-789"); err != nil {
		t.Fatal(err)
	}
	if err := RecoverZones(t.Context(), root, control, func(context.Context, []string) error {
		t.Error("ambiguous record attempted reconfiguration")
		return nil
	}); err == nil || !strings.Contains(err.Error(), "single recovery record") {
		t.Fatalf("two transactions accepted: %v", err)
	}
	if control.queries != 0 || control.reloads != 0 {
		t.Fatal("unsafe recovery contacted NSD")
	}
}

func TestDNSOperationsRejectUnsafeManagementDirectories(t *testing.T) {
	root := t.TempDir()
	candidate := t.TempDir()
	control := &testControl{root: root, active: map[string]uint32{}}
	if err := os.WriteFile(filepath.Join(candidate, "example.test.zone"), []byte("$ORIGIN example.test.\n$TTL 300\n@ IN SOA ns.example.net. hostmaster.example.net. ( 1 3600 600 604800 300 )\n"), 0600); err != nil {
		t.Fatal(err)
	}
	unsafe := filepath.Join(root, "unsafe")
	if err := os.Mkdir(unsafe, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unsafe, 0777); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, want string }{{"relative", "absolute"}, {unsafe, "writable only by its owner"}} {
		if _, err := Activate(t.Context(), tc.path, candidate, ActivationOptions{Initialize: true}, control); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("unsafe activation accepted: %v", err)
		}
		if err := PrepareZones(t.Context(), tc.path, candidate, control, func(context.Context, []string) error { return nil }); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("unsafe startup accepted: %v", err)
		}
		if err := RecoverZones(t.Context(), tc.path, control, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("unsafe recovery accepted: %v", err)
		}
	}
	if _, err := ReadManagedSerials("relative"); err == nil {
		t.Fatal("relative managed snapshot accepted")
	}
	if _, err := ReadCandidateSerials("relative"); err == nil {
		t.Fatal("relative candidate accepted")
	}
	if _, err := Activate(t.Context(), root, candidate, ActivationOptions{}, control); err == nil || !strings.Contains(err.Error(), "current must reference") {
		t.Fatalf("activation without initialization accepted: %v", err)
	}
	if _, err := Activate(t.Context(), root, candidate, ActivationOptions{Initialize: true}, failingCheckControl{control}); err == nil || !strings.Contains(err.Error(), "checkzone") {
		t.Fatalf("unchecked initial snapshot accepted: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(root, "current")); !os.IsNotExist(err) {
		t.Fatalf("failed initial activation changed current: %v", err)
	}
	lock, guard, err := acquireActivationLock(root)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Close()
	if _, err := Activate(t.Context(), root, candidate, ActivationOptions{Initialize: true}, control); err == nil || !strings.Contains(err.Error(), "acquire DNS activation lock") {
		t.Fatalf("concurrent activation accepted: %v", err)
	}
	if err := PrepareZones(t.Context(), root, candidate, control, func(context.Context, []string) error { return nil }); err == nil {
		t.Fatal("concurrent startup accepted")
	}
	if err := RecoverZones(t.Context(), root, control, nil); err == nil {
		t.Fatal("concurrent recovery accepted")
	}
	if _, err := os.Stat(lock); err != nil {
		t.Fatal(err)
	}
}

type testControl struct {
	root    string
	active  map[string]uint32
	fail    bool
	reloads int
	queries int
}

func (*testControl) Check(context.Context, string, string) error { return nil }

func TestPrepareZonesRollsBackMembership(t *testing.T) {
	root := t.TempDir()
	control := &testControl{root: root, active: make(map[string]uint32)}
	candidate := func(names ...string) string {
		t.Helper()
		dir := t.TempDir()
		for _, name := range names {
			body := "$ORIGIN " + name + ".\n$TTL 300\n@ IN SOA ns.example.net. hostmaster.example.net. ( 1 3600 600 604800 300 )\n"
			if err := os.WriteFile(filepath.Join(dir, name+".zone"), []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	apply := func(ctx context.Context, names []string) error {
		clear(control.active)
		for _, name := range names {
			if err := control.Reload(ctx, name); err != nil {
				return err
			}
		}
		return nil
	}
	first := candidate("example.internal")
	if err := PrepareZones(t.Context(), root, first, control, apply); err != nil {
		t.Fatal(err)
	}
	before := mustReadCurrent(t, root)
	control.fail = true
	second := candidate("example.internal", "2.0.192.in-addr.arpa")
	if err := PrepareZones(t.Context(), root, second, control, apply); err == nil {
		t.Fatal("expected injected startup failure")
	}
	if mustReadCurrent(t, root) != before || len(control.active) != 1 || control.active["example.internal"] != 1 {
		t.Fatal("previous zone membership was not restored")
	}
	if err := PrepareZones(t.Context(), root, second, control, apply); err != nil {
		t.Fatal(err)
	}
	if len(control.active) != 2 {
		t.Fatal("new zone was not registered")
	}
	// Simulate an exit after the link and NSD membership changed, before commit.
	lock := filepath.Join(root, ".dns-apply-lock")
	if err := recordDNSChange(lock, "startup-recovery", before, mustReadCurrent(t, root)); err != nil {
		t.Fatal(err)
	}
	if err := RecoverZones(t.Context(), root, control, apply); err != nil {
		t.Fatal(err)
	}
	if mustReadCurrent(t, root) != before || len(control.active) != 1 || control.active["example.internal"] != 1 {
		t.Fatal("startup recovery did not restore the previous zone set")
	}
}

func (c *testControl) Reload(_ context.Context, zone string) error {
	c.reloads++
	if c.fail {
		c.fail = false
		return errors.New("injected reload failure")
	}
	body, err := os.ReadFile(filepath.Join(c.root, "current", zone+".zone"))
	if err != nil {
		return err
	}
	z, err := parseSnapshotZone(zone, body)
	if err == nil {
		c.active[zone] = z.serial
	}
	return err
}

func (c *testControl) ServedSerial(_ context.Context, name string) (uint32, error) {
	c.queries++
	return c.active[name], nil
}

func TestActivateRestoresPreviousRecordsWithNewSerial(t *testing.T) {
	root := t.TempDir()
	control := &testControl{root: root, active: make(map[string]uint32)}
	candidate := func(ip string, serial uint32) string {
		t.Helper()
		dir := t.TempDir()
		inventory, err := NewInventory([]Record{{Name: "app.example.internal", Type: "A", Value: ip}})
		if err != nil {
			t.Fatal(err)
		}
		zones, err := RenderZones(inventory, ZoneOptions{
			Forward: "example.internal", Primary: "ns.example.net", Mailbox: "hostmaster.example.internal",
			Nameservers: []string{"ns.example.net"}, TTL: 300, Serial: serial, Refresh: 3600,
			Retry: 600, Expire: 604800, NegativeTTL: 300,
		})
		if err != nil {
			t.Fatal(err)
		}
		for _, zone := range zones {
			if err := os.WriteFile(filepath.Join(dir, zone.Name+".zone"), zone.Contents, 0600); err != nil {
				t.Fatal(err)
			}
		}
		return dir
	}
	first := candidate("192.0.2.10", 1)
	if _, err := Activate(t.Context(), root, first, ActivationOptions{Initialize: true}, control); err != nil {
		t.Fatal(err)
	}
	control.active["example.internal"], control.active["2.0.192.in-addr.arpa"] = 1, 1
	zero := 0
	if result, err := Activate(t.Context(), root, candidate("192.0.2.10", 2), ActivationOptions{MaxRemovedRecords: &zero}, control); err != nil || result != "unchanged" || control.reloads != 0 {
		t.Fatalf("unchanged zones should not reload: %s, %v, %d", result, err, control.reloads)
	}
	next := candidate("192.0.2.11", 2)
	before := mustReadCurrent(t, root)
	queries := control.queries
	one := 1
	if _, err := Activate(t.Context(), root, next, ActivationOptions{MaxRemovedRecords: &one}, control); err == nil ||
		!strings.Contains(err.Error(), "replaces 2 DNS records") {
		t.Fatalf("expected the aggregate A and PTR replacement to exceed the limit: %v", err)
	}
	if mustReadCurrent(t, root) != before || control.queries != queries || control.reloads != 0 {
		t.Fatal("a rejected candidate changed the active generation or contacted NSD")
	}
	control.fail = true
	two := 2
	if _, err := Activate(t.Context(), root, next, ActivationOptions{MaxRemovedRecords: &two}, control); err == nil ||
		!strings.Contains(err.Error(), "previous records restored") {
		t.Fatalf("expected successful rollback and failed activation: %v", err)
	}
	active, err := readSnapshot(filepath.Join(root, mustReadCurrent(t, root)))
	if err != nil {
		t.Fatal(err)
	}
	for _, zone := range active {
		if zone.serial != 3 || control.active[zone.name] != 3 || strings.Contains(string(zone.body), "192.0.2.11") {
			t.Fatalf("active snapshot not restored: %s", zone.body)
		}
	}
	if _, err := Activate(t.Context(), root, candidate("192.0.2.12", 4), ActivationOptions{}, control); err != nil {
		t.Fatalf("retry with a newer serial: %v", err)
	}

	t.Run("interrupted after only one zone was reloaded", func(t *testing.T) {
		ctx := t.Context()
		prior := mustReadCurrent(t, root)
		old, err := readManagedSnapshot(root)
		if err != nil {
			t.Fatal(err)
		}
		next, err := readSnapshot(candidate("192.0.2.13", 5))
		if err != nil {
			t.Fatal(err)
		}
		changed, restored, err := planActivation(old, next)
		if err != nil {
			t.Fatal(err)
		}
		newTarget, err := saveSnapshot(ctx, root, next, control)
		if err != nil {
			t.Fatal(err)
		}
		rollback, err := saveSnapshot(ctx, root, restored, control)
		if err != nil {
			t.Fatal(err)
		}
		lock := filepath.Join(root, ".dns-apply-lock")
		if err := recordDNSChange(lock, "recovery", prior, newTarget, rollback); err != nil {
			t.Fatal(err)
		}
		if err := switchSnapshot(root, lock, newTarget); err != nil {
			t.Fatal(err)
		}
		if err := control.Reload(ctx, changed[0]); err != nil {
			t.Fatal(err)
		}
		other := changed[1]
		previousSerial := control.active[other]
		control.active[other] = 100
		if err := RecoverZones(ctx, root, control, nil); err == nil || !strings.Contains(err.Error(), "outside the recovery record") {
			t.Fatalf("unexpected SOA serial was accepted: %v", err)
		}
		if mustReadCurrent(t, root) != newTarget {
			t.Fatal("unknown SOA serial changed the active snapshot")
		}
		control.active[other] = previousSerial
		if err := RecoverZones(ctx, root, control, nil); err != nil {
			t.Fatal(err)
		}
		if current := mustReadCurrent(t, root); current != rollback {
			t.Fatalf("recovered generation = %s, want %s", current, rollback)
		}
		if err := confirmServed(ctx, control, restored); err != nil {
			t.Fatal(err)
		}
		if _, err := Activate(ctx, root, candidate("192.0.2.13", 7), ActivationOptions{}, control); err != nil {
			t.Fatalf("sync after recovery: %v", err)
		}
	})
}

func mustReadCurrent(t *testing.T, root string) string {
	t.Helper()
	current, err := os.Readlink(filepath.Join(root, "current"))
	if err != nil {
		t.Fatal(err)
	}
	return current
}
