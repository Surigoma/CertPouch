package dns

import (
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// writeServedSnapshot builds a managed directory whose current link points at
// one generation, as dns apply leaves it.
func writeServedSnapshot(t *testing.T, zones map[string]string) string {
	t.Helper()
	root := t.TempDir()
	generation := filepath.Join(root, "generation-1")
	if err := os.Mkdir(generation, 0755); err != nil {
		t.Fatal(err)
	}
	for name, body := range zones {
		if err := os.WriteFile(filepath.Join(generation, name+".zone"), []byte(body), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("generation-1", filepath.Join(root, "current")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	return root
}

func TestReadServedSnapshotCollectsAddressRecords(t *testing.T) {
	inventory, err := NewInventory([]Record{
		{Name: "web.example.internal", Type: "A", Value: "192.0.2.10"},
		{Name: "web.example.internal", Type: "AAAA", Value: "2001:db8::10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	zones, err := RenderZones(inventory, ZoneOptions{
		Forward: "example.internal", Primary: "ns.example.internal", Mailbox: "hostmaster.example.internal",
		Nameservers: []string{"ns.example.internal"}, TTL: 300, Serial: 1, Refresh: 3600, Retry: 600, Expire: 604800, NegativeTTL: 300,
		StaticRecords: []StaticRecord{{Zone: "example.internal", Owner: "ns.example.internal.", Type: "A", Value: "192.0.2.1"}, {Zone: "example.internal", Owner: "_acme.example.internal.", Type: "TXT", Value: "token"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, zone := range zones {
		files[zone.Name] = string(zone.Contents)
	}
	snapshot, err := ReadServedSnapshot(writeServedSnapshot(t, files))
	if err != nil {
		t.Fatal(err)
	}
	want := []netip.Addr{netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("2001:db8::10")}
	if got := snapshot.Addresses("WEB.example.internal."); !slices.Equal(got, want) {
		t.Fatalf("served addresses = %v; want %v", got, want)
	}
	if snapshot.Generation != "generation-1" || snapshot.ActivatedAt.IsZero() {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if got := snapshot.Addresses("absent.example.internal"); len(got) != 0 {
		t.Fatalf("absent name served %v", got)
	}
}

func TestReadServedSnapshotRejectsBrokenAddress(t *testing.T) {
	body := "$ORIGIN example.internal.\n$TTL 300\n@ IN SOA ns.example.internal. hostmaster.example.internal. ( 1 3600 600 604800 300 )\n@ IN NS ns.example.internal.\nweb.example.internal. IN A not-an-ip\n"
	if _, err := ReadServedSnapshot(writeServedSnapshot(t, map[string]string{"example.internal": body})); err == nil || !strings.Contains(err.Error(), "invalid address") {
		t.Fatalf("broken record accepted: %v", err)
	}
}
