package deployment

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRecordSyncReplacesPreviousState(t *testing.T) {
	path := filepath.Join(t.TempDir(), ".sync.json")
	state := SyncState{
		Version: strings.Repeat("a", 32), Fingerprint: strings.Repeat("b", 64),
		SyncedAt: time.Now().UTC().Truncate(time.Second),
	}
	if err := RecordSync(path, state); err != nil {
		t.Fatal(err)
	}
	if err := RecordSyncFailure(path, "deployment"); err != nil {
		t.Fatal(err)
	}
	failed, err := ReadSync(path)
	if err != nil || failed.LastError != "deployment" || !failed.SyncedAt.Equal(state.SyncedAt) {
		t.Fatalf("failure should retain the previous sync: %+v, %v", failed, err)
	}
	state.SyncedAt = state.SyncedAt.Add(time.Minute)
	if err := RecordSync(path, state); err != nil {
		t.Fatal(err)
	}
	got, err := ReadSync(path)
	if err != nil || got.LastError != "" || got.Version != state.Version || got.Fingerprint != state.Fingerprint || !got.SyncedAt.Equal(state.SyncedAt) {
		t.Fatalf("unexpected stored state: %+v, %v", got, err)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("unexpected state file permissions: %v, %v", info, err)
	}
}

func TestRejectInvalidSyncStateWithoutOverwriting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	for _, tc := range []struct{ name, body string }{
		{"malformed JSON", "{"},
		{"unknown failure category", `{"last_error_category":"unexpected"}`},
		{"partial success", `{"version":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`},
		{"oversized", strings.Repeat(" ", 4097)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := ReadSync(path); err == nil {
				t.Fatal("invalid sync state read as valid")
			}
			if err := RecordSyncFailure(path, "deployment"); err == nil {
				t.Fatal("invalid state overwritten by failure")
			}
			if got, err := os.ReadFile(path); err != nil || string(got) != tc.body {
				t.Fatalf("invalid state changed: %v", err)
			}
		})
	}
	if err := RecordSync(path, SyncState{LastError: "unknown"}); err == nil {
		t.Fatal("unknown failure category written")
	}
	if err := RecordSync(filepath.Join(dir, "missing", "state.json"), SyncState{LastError: "planning"}); err == nil {
		t.Fatal("missing state directory accepted")
	}
	if err := RecordSync(dir, SyncState{LastError: "planning"}); err == nil {
		t.Fatal("state replaced directory")
	}
	if _, err := ReadSync(dir); err == nil {
		t.Fatal("directory accepted as state file")
	}
}
