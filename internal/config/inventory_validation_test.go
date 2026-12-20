package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/dns"
)

func TestInventoryRejectsInvalidSources(t *testing.T) {
	dir := t.TempDir()
	csv := filepath.Join(dir, "inventory.csv")
	if err := os.WriteFile(csv, []byte("content"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, want string
		doc        inventoryDocument
	}{
		{"no source", "exactly one", inventoryDocument{}},
		{"both sources", "exactly one", inventoryDocument{CacheFile: csv, CSVFiles: []string{csv}}},
		{"relative cache", "absolute path", inventoryDocument{CacheFile: "relative.json"}},
		{"relative CSV", "unique absolute path", inventoryDocument{CSVFiles: []string{"relative.csv"}}},
		{"duplicate CSV", "unique absolute path", inventoryDocument{CSVFiles: []string{csv, csv}}},
		{"missing CSV", "read DNS CSV source", inventoryDocument{CSVFiles: []string{filepath.Join(dir, "missing.csv")}}},
		{"CSV with freshness limit", "inventory.max_age requires", inventoryDocument{CSVFiles: []string{csv}, MaxAge: "1h"}},
		{"too small freshness limit", "inventory.max_age requires", inventoryDocument{CacheFile: csv, MaxAge: "1ms"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			inv, err := tc.doc.load()
			if inv.HostCount() != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid inventory returned: %v", err)
			}
		})
	}
}

func TestDNSConfigurationRejectsInvalidSources(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	for _, tc := range []struct{ name, body, want string }{
		{"missing inventory", "dns: {zone: example.test}\n", "DNS generation requires inventory"},
		{"relative cache", "inventory: {cache_file: relative.json}\ndns: {zone: example.test}\n", "absolute path"},
		{"invalid max age", fmt.Sprintf("inventory: {cache_file: %q, max_age: 1ms}\ndns: {zone: example.test}\n", filepath.Join(dir, "inventory.json")), "inventory.max_age requires"},
		{"unknown YAML", "unexpected: true\n", "invalid YAML"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if err := ValidateDNSConfig(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid DNS configuration accepted: %v", err)
			}
		})
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("inventory: {cache_file: %q}\ndns: {zone: example.test}\n", filepath.Join(dir, "cache.json"))), 0600); err != nil {
		t.Fatal(err)
	}
	if zones, err := RenderFetchedDNSZones(path, "", dns.Inventory{}, true); len(zones) != 0 || err == nil || !strings.Contains(err.Error(), "explicit dns.zones.reverse_zones") {
		t.Fatalf("unbounded startup accepted: %v", err)
	}
}

func TestSheetsFetchConfigurationRejectsUnsafeInputs(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "server.yaml")
	cache := filepath.Join(dir, "cache.json")
	invalid := filepath.Join(dir, "invalid.json")
	credentials := filepath.Join(dir, "credentials.json")
	if err := os.WriteFile(invalid, []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	// Parsing credentials only needs syntactic service-account fields; no network request is made.
	if err := os.WriteFile(credentials, []byte(`{"type":"service_account","client_email":"test@example.iam.gserviceaccount.com","private_key":"placeholder","token_uri":"https://oauth2.googleapis.com/token"}`), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ name, body, want string }{
		{"no inventory", "dns: {zone: example.test}\n", "absolute inventory.cache_file"},
		{"malformed config", "unknown: true\n", "invalid YAML"},
		{"relative credentials", fmt.Sprintf("inventory: {cache_file: %q, sheets: {credentials_file: relative.json}}\n", cache), "absolute path"},
		{"missing credentials", fmt.Sprintf("inventory: {cache_file: %q, sheets: {credentials_file: %q}}\n", cache, filepath.Join(dir, "missing.json")), "read inventory.sheets.credentials_file"},
		{"invalid credentials", fmt.Sprintf("inventory: {cache_file: %q, sheets: {credentials_file: %q}}\n", cache, invalid), "invalid Google service account"},
		{"invalid spreadsheet", fmt.Sprintf("inventory: {cache_file: %q, sheets: {credentials_file: %q, spreadsheet_id: 'invalid id', ranges: ['Sheet!A2:G10']}}\n", cache, credentials), "invalid spreadsheet ID"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.body), 0600); err != nil {
				t.Fatal(err)
			}
			if cfg, err := LoadSheetsFetch(path); cfg.CacheFile != "" || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid Sheets configuration accepted: %v", err)
			}
		})
	}
	if err := os.WriteFile(path, []byte(fmt.Sprintf("inventory: {cache_file: %q, max_age: 1ms}\n", cache)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadSheetsCacheStatus(path, time.Now); err == nil || !strings.Contains(err.Error(), "inventory.max_age requires") {
		t.Fatalf("invalid status limit accepted: %v", err)
	}
}
