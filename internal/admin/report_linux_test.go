package admin

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/dns"
)

func TestReportComparesInventoryWithServedZone(t *testing.T) {
	root := t.TempDir()
	generation := filepath.Join(root, "generation-1")
	if err := os.Mkdir(generation, 0755); err != nil {
		t.Fatal(err)
	}
	zone := "$ORIGIN example.internal.\n$TTL 300\n@ IN SOA ns.example.internal. hostmaster.example.internal. ( 7 3600 600 604800 300 )\n@ IN NS ns.example.internal.\n" +
		"ns.example.internal. IN A 192.0.2.1\nold.example.internal. IN A 192.0.2.20\nweb.example.internal. IN A 192.0.2.10\n"
	if err := os.WriteFile(filepath.Join(generation, "example.internal.zone"), []byte(zone), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("generation-1", filepath.Join(root, "current")); err != nil {
		t.Fatal(err)
	}
	inventory, err := dns.NewInventory([]dns.Record{
		{Name: "web.example.internal", Type: "A", Value: "192.0.2.10"},
		{Name: "old.example.internal", Type: "A", Value: "192.0.2.21"},
		{Name: "new.example.internal", Type: "A", Value: "192.0.2.30"},
	})
	if err != nil {
		t.Fatal(err)
	}
	report := BuildReport(Source{
		CertificateDir: t.TempDir(), ZoneDir: root,
		LoadInventory: func() (InventorySnapshot, error) { return InventorySnapshot{Inventory: inventory}, nil },
	}, time.Now())
	if report.DNS.State != "ok" || report.DNS.Generation != "generation-1" {
		t.Fatalf("dns state = %+v", report.DNS)
	}
	want := map[string]string{"web.example.internal": "applied", "old.example.internal": "pending", "new.example.internal": "pending"}
	for _, domain := range report.Domains {
		if domain.DNS != want[domain.Name] {
			t.Fatalf("%s dns = %s; want %s", domain.Name, domain.DNS, want[domain.Name])
		}
		if domain.Name == "old.example.internal" && (len(domain.ServedAddresses) != 1 || domain.ServedAddresses[0] != "192.0.2.20") {
			t.Fatalf("old served = %v", domain.ServedAddresses)
		}
	}
	if report.Summary().DNSPending != 2 {
		t.Fatalf("summary = %+v", report.Summary())
	}
}
