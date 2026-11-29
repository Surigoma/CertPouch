package dns

import (
	"strings"
	"testing"
)

func TestEntriesDistinguishAliases(t *testing.T) {
	cache := `{"valueRanges":[{"values":[["","192.0.2","10","web","","","app"],["","","11","app"]]}]}`
	inventory, err := ReadLegacyCache(strings.NewReader(cache), "198.51.100", "example.internal")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, entry := range inventory.Entries() {
		got[entry.Name] = entry.Alias
	}
	want := map[string]bool{"web.pvt.example.internal": false, "app.example.internal": true, "app.pvt.example.internal": false}
	if len(got) != len(want) {
		t.Fatalf("entries = %v", got)
	}
	for name, alias := range want {
		if got[name] != alias {
			t.Fatalf("entry %s alias = %v; want %v", name, got[name], alias)
		}
	}
}
