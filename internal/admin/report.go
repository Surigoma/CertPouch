// Package admin serves a read-only web view of inventory names, DNS
// activation and certificate publication state.
package admin

import (
	"net/netip"
	"slices"
	"time"

	"github.com/Surigoma/CertPouch/internal/dns"
	"github.com/Surigoma/CertPouch/internal/storage"
)

// InventorySnapshot is one read of the configured DNS inventory.
type InventorySnapshot struct {
	Inventory dns.Inventory
	// FetchedAt is the last successful Sheets fetch. It is zero when the
	// source has no fetch record, such as CSV files.
	FetchedAt time.Time
	// Stale reports that the cache exceeds inventory.max_age.
	Stale bool
}

// Source tells the view where state lives. Every field is read-only.
type Source struct {
	CertificateDir string
	// ZoneDir is dns.nsd.zone_dir. Empty disables the DNS activation check.
	ZoneDir string
	// Targets are explicitly configured certificate names.
	Targets []string
	// InventoryCertificates makes every inventory name a certificate target.
	InventoryCertificates bool
	// LoadInventory is nil when no inventory is configured.
	LoadInventory func() (InventorySnapshot, error)
	ExpiresWithin time.Duration
}

type Report struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Inventory   InventoryState `json:"inventory"`
	DNS         DNSState       `json:"dns"`
	Domains     []Domain       `json:"domains"`
}

type InventoryState struct {
	// State is ok, stale, unavailable, or not_configured.
	State     string     `json:"state"`
	FetchedAt *time.Time `json:"fetched_at,omitempty"`
	Count     int        `json:"count"`
}

type DNSState struct {
	// State is ok, unavailable, or not_configured.
	State       string     `json:"state"`
	Generation  string     `json:"generation,omitempty"`
	ActivatedAt *time.Time `json:"activated_at,omitempty"`
}

type Domain struct {
	Name string `json:"name"`
	// Kind is host, alias, or target (a configured certificate name that is
	// not in the inventory).
	Kind      string   `json:"kind"`
	Addresses []string `json:"addresses"`
	// DNS is applied, pending, unknown, or not_applicable.
	DNS             string   `json:"dns"`
	ServedAddresses []string `json:"served_addresses,omitempty"`
	// Certificate is nil when the name is not a certificate target.
	Certificate *storage.PublicationStatus `json:"certificate,omitempty"`
}

// BuildReport reads the current state. Partial failures are reported in the
// result rather than hiding the rows that could be read.
func BuildReport(source Source, now time.Time) Report {
	report := Report{
		GeneratedAt: now.UTC(),
		Inventory:   InventoryState{State: "not_configured"},
		DNS:         DNSState{State: "not_configured"},
		Domains:     []Domain{},
	}
	var served *dns.ServedSnapshot
	if source.ZoneDir != "" {
		snapshot, err := dns.ReadServedSnapshot(source.ZoneDir)
		if err != nil {
			report.DNS.State = "unavailable"
		} else {
			served = &snapshot
			activated := snapshot.ActivatedAt
			report.DNS = DNSState{State: "ok", Generation: snapshot.Generation, ActivatedAt: &activated}
		}
	}
	targets := make(map[string]bool, len(source.Targets))
	for _, name := range source.Targets {
		targets[name] = true
	}
	listed := make(map[string]bool)
	if source.LoadInventory != nil {
		snapshot, err := source.LoadInventory()
		switch {
		case err != nil:
			report.Inventory.State = "unavailable"
		case snapshot.Stale:
			report.Inventory.State = "stale"
		default:
			report.Inventory.State = "ok"
		}
		if !snapshot.FetchedAt.IsZero() {
			fetched := snapshot.FetchedAt.UTC()
			report.Inventory.FetchedAt = &fetched
		}
		for _, entry := range snapshot.Inventory.Entries() {
			domain := Domain{Name: entry.Name, Kind: "host", Addresses: addressStrings(entry.Addresses), DNS: "unknown"}
			if entry.Alias {
				domain.Kind = "alias"
			}
			if served != nil {
				current := served.Addresses(entry.Name)
				if slices.Equal(current, entry.Addresses) {
					domain.DNS = "applied"
				} else {
					domain.DNS = "pending"
					domain.ServedAddresses = addressStrings(current)
				}
			}
			if source.InventoryCertificates || targets[entry.Name] {
				status := storage.InspectPublication(source.CertificateDir, entry.Name, now, source.ExpiresWithin)
				domain.Certificate = &status
			}
			listed[entry.Name] = true
			report.Domains = append(report.Domains, domain)
		}
		report.Inventory.Count = len(report.Domains)
	}
	for _, name := range source.Targets {
		if listed[name] {
			continue
		}
		status := storage.InspectPublication(source.CertificateDir, name, now, source.ExpiresWithin)
		report.Domains = append(report.Domains, Domain{Name: name, Kind: "target", Addresses: []string{}, DNS: "not_applicable", Certificate: &status})
	}
	slices.SortFunc(report.Domains, func(a, b Domain) int {
		switch {
		case a.Name < b.Name:
			return -1
		case a.Name > b.Name:
			return 1
		}
		return 0
	})
	return report
}

func addressStrings(addresses []netip.Addr) []string {
	values := make([]string, 0, len(addresses))
	for _, addr := range addresses {
		values = append(values, addr.String())
	}
	return values
}

// Summary counts rows for the page header.
type Summary struct {
	Hosts, Aliases, Targets         int
	DNSPending                      int
	CertValid, CertExpiring, CertNG int
}

func (report Report) Summary() Summary {
	var summary Summary
	for _, domain := range report.Domains {
		switch domain.Kind {
		case "host":
			summary.Hosts++
		case "alias":
			summary.Aliases++
		default:
			summary.Targets++
		}
		if domain.DNS == "pending" {
			summary.DNSPending++
		}
		if domain.Certificate == nil {
			continue
		}
		switch domain.Certificate.State {
		case "valid":
			summary.CertValid++
		case "expiring":
			summary.CertExpiring++
		default:
			summary.CertNG++
		}
	}
	return summary
}

// GeneratedAtPtr lets the page template share one time formatter.
func (report Report) GeneratedAtPtr() *time.Time {
	return &report.GeneratedAt
}

// NeedsAttention reports a DNS change not yet applied or a certificate that
// is not plainly valid.
func (domain Domain) NeedsAttention() bool {
	if domain.DNS == "pending" || domain.DNS == "unknown" {
		return true
	}
	return domain.Certificate != nil && domain.Certificate.State != "valid"
}
