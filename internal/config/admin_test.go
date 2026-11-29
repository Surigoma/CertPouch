package config

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/admin"
)

func adminTestConfig(t *testing.T, section string) (string, string) {
	t.Helper()
	ca := writeTestIssuer(t)
	dir := t.TempDir()
	key := filepath.Join(dir, "listener.key")
	if err := os.WriteFile(key, []byte("test placeholder"), 0600); err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`distribution:
  listen: "0.0.0.0:8443"
  tls: {certificate_file: %q, private_key_file: %q}
certificates:
  store_dir: %q
  trust_ca_file: %q
  targets:
    - {name: web.example.internal, issuer_certificate: %q}
%s`, ca, key, dir, ca, ca, section)
	path := filepath.Join(dir, "server.yaml")
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	return path, dir
}

func TestAdminIsDisabledUnlessConfigured(t *testing.T) {
	path, _ := adminTestConfig(t, "")
	cfg, err := LoadServer(path)
	if err != nil || cfg.Admin != nil {
		t.Fatalf("admin = %+v, %v", cfg.Admin, err)
	}
}

func TestAdminDefaults(t *testing.T) {
	path, dir := adminTestConfig(t, "admin:\n  auth: none\n")
	cfg, err := LoadServer(path)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Admin
	if a == nil || a.Listen != DefaultAdminListen || a.Access.Auth != admin.AuthNone ||
		a.TLSCertificate != cfg.TLSCertificate || a.TLSPrivateKey != cfg.TLSPrivateKey {
		t.Fatalf("admin = %+v", a)
	}
	if a.Source.CertificateDir != dir || a.Source.ExpiresWithin != 30*24*time.Hour ||
		!slices.Equal(a.Source.Targets, []string{"web.example.internal"}) || a.Source.LoadInventory != nil {
		t.Fatalf("source = %+v", a.Source)
	}
}

func TestAdminTokenAndIPAccess(t *testing.T) {
	hashFile := filepath.Join(t.TempDir(), "admin.sha256")
	digest := sha256.Sum256([]byte("admin-token"))
	if err := os.WriteFile(hashFile, []byte(hex.EncodeToString(digest[:])+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path, _ := adminTestConfig(t, fmt.Sprintf("admin:\n  listen: \"127.0.0.1:9443\"\n  auth: token\n  token_hash_file: %q\n", hashFile))
	cfg, err := LoadServer(path)
	if err != nil || cfg.Admin.Access.TokenHash != digest || cfg.Admin.Listen != "127.0.0.1:9443" {
		t.Fatalf("token admin = %+v, %v", cfg.Admin, err)
	}
	path, _ = adminTestConfig(t, "admin:\n  auth: ip\n  allowed_ips: [192.0.2.0/24, \"::ffff:198.51.100.7\"]\n")
	cfg, err = LoadServer(path)
	want := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24"), netip.MustParsePrefix("198.51.100.7/32")}
	if err != nil || !slices.Equal(cfg.Admin.Access.AllowedIPs, want) {
		t.Fatalf("ip admin = %+v, %v", cfg.Admin, err)
	}
}

func TestAdminRejectsUnsafeSettings(t *testing.T) {
	absent := filepath.Join(t.TempDir(), "absent")
	missingKey := fmt.Sprintf("admin:\n  auth: none\n  tls: {certificate_file: %q, private_key_file: %q}\n", absent+".crt", absent+".key")
	tests := []struct{ name, section, want string }{
		{"auth omitted", "admin:\n  listen: \"127.0.0.1:9443\"\n", "admin.auth must be none, token, or ip"},
		{"unknown auth", "admin:\n  auth: basic\n", "admin.auth must be none, token, or ip"},
		{"unknown key", "admin:\n  auth: none\n  password: x\n", "invalid YAML"},
		{"bad listen", "admin:\n  auth: none\n  listen: \"127.0.0.1\"\n", "admin.listen must contain a valid host and port"},
		{"same port as wildcard distribution", "admin:\n  auth: none\n  listen: \"127.0.0.1:8443\"\n", "admin.listen must differ from distribution.listen"},
		{"token without hash", "admin:\n  auth: token\n", "admin.token_hash_file"},
		{"relative hash", "admin:\n  auth: token\n  token_hash_file: admin.sha256\n", "absolute path"},
		{"hash with none", "admin:\n  auth: none\n  token_hash_file: /admin.sha256\n", "admin.token_hash_file requires admin.auth token"},
		{"ips with none", "admin:\n  auth: none\n  allowed_ips: [192.0.2.1]\n", "admin.allowed_ips requires admin.auth ip"},
		{"ip without ips", "admin:\n  auth: ip\n", "admin.auth ip requires admin.allowed_ips"},
		{"invalid ip", "admin:\n  auth: ip\n  allowed_ips: [admin.example.internal]\n", "invalid allowed IP"},
		{"half tls", "admin:\n  auth: none\n  tls: {certificate_file: /admin.crt}\n", "admin.tls requires both"},
		{"relative tls", "admin:\n  auth: none\n  tls: {certificate_file: admin.crt, private_key_file: admin.key}\n", "admin.tls paths must be absolute"},
		{"missing tls key", missingKey, "check admin.tls.private_key_file"},
		{"negative expiry window", "admin:\n  auth: none\n  expires_within: -1h\n", "admin.expires_within"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path, _ := adminTestConfig(t, tc.section)
			if _, err := LoadServer(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadServer error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestAdminInventoryViewFlagsStaleCache(t *testing.T) {
	dir := t.TempDir()
	cache := filepath.Join(dir, "inventory.json")
	raw := []byte(`{"valueRanges":[{"values":[["","192.0.2","10","web","","","app"]]}]}`)
	if err := os.WriteFile(cache, raw, 0600); err != nil {
		t.Fatal(err)
	}
	fetched := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	sum := sha256.Sum256(raw)
	record := fmt.Sprintf(`{"fetched_at":%q,"sha256":%q}`, fetched.Format(time.RFC3339), hex.EncodeToString(sum[:]))
	if err := os.WriteFile(cache+".freshness.json", []byte(record), 0600); err != nil {
		t.Fatal(err)
	}
	doc := inventoryDocument{CacheFile: cache, FallbackPrefix: "198.51.100", Zone: "example.internal"}
	view, err := doc.loadForView(time.Now)
	if err != nil || view.Stale || !view.FetchedAt.Equal(fetched) || view.Inventory.HostCount() != 2 {
		t.Fatalf("fresh view = %+v, %v", view, err)
	}
	doc.MaxAge = "1m"
	view, err = doc.loadForView(time.Now)
	if err != nil || !view.Stale || view.Inventory.HostCount() != 2 {
		t.Fatalf("stale view = %+v, %v", view, err)
	}
	if err := os.Remove(cache + ".freshness.json"); err != nil {
		t.Fatal(err)
	}
	doc.MaxAge = ""
	view, err = doc.loadForView(time.Now)
	if err != nil || !view.FetchedAt.IsZero() || view.Inventory.HostCount() != 2 {
		t.Fatalf("view without fetch record = %+v, %v", view, err)
	}
}
