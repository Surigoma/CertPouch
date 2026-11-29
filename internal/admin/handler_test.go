package admin

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/dns"
)

// privateDir matches the certificate store's owner-only permission check.
func privateDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	return dir
}

func testSource(t *testing.T) Source {
	t.Helper()
	inventory, err := dns.NewInventory([]dns.Record{
		{Name: "web.pvt.example.internal", Type: "A", Value: "192.0.2.10"},
		{Name: "app.example.internal", Type: "A", Value: "192.0.2.10", Alias: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	fetched := time.Date(2026, 1, 2, 3, 4, 0, 0, time.UTC)
	return Source{
		CertificateDir: privateDir(t), Targets: []string{"web.pvt.example.internal", "static.example.internal"},
		ExpiresWithin: time.Hour,
		LoadInventory: func() (InventorySnapshot, error) {
			return InventorySnapshot{Inventory: inventory, FetchedAt: fetched}, nil
		},
	}
}

func testHandler(t *testing.T, access Access) *Handler {
	t.Helper()
	h, err := newHandler(access, testSource(t), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func request(method, path string) *http.Request {
	r := httptest.NewRequest(method, "https://admin.example.internal"+path, nil)
	r.TLS = &tls.ConnectionState{}
	r.RemoteAddr = "192.0.2.50:40000"
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestAccessValidation(t *testing.T) {
	hash := sha256.Sum256([]byte("secret"))
	prefix := []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}
	for name, access := range map[string]Access{
		"empty":           {},
		"unknown":         {Auth: "basic"},
		"none with ips":   {Auth: AuthNone, AllowedIPs: prefix},
		"none with token": {Auth: AuthNone, TokenHash: hash},
		"token no hash":   {Auth: AuthToken},
		"token with ips":  {Auth: AuthToken, TokenHash: hash, AllowedIPs: prefix},
		"ip no prefixes":  {Auth: AuthIP},
		"ip with token":   {Auth: AuthIP, AllowedIPs: prefix, TokenHash: hash},
	} {
		if _, err := NewHandler(access, Source{}, nil); err == nil {
			t.Errorf("%s: accepted invalid access", name)
		}
	}
}

func TestRequestGuards(t *testing.T) {
	h := testHandler(t, Access{Auth: AuthNone})
	plain := request(http.MethodGet, UIPath)
	plain.TLS = nil
	if w := serve(h, plain); w.Code != http.StatusBadRequest {
		t.Fatalf("plain HTTP status = %d", w.Code)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodHead} {
		w := serve(h, request(method, APIPath))
		if w.Code != http.StatusMethodNotAllowed || w.Header().Get("Allow") != http.MethodGet {
			t.Fatalf("%s status = %d allow=%q", method, w.Code, w.Header().Get("Allow"))
		}
	}
	if w := serve(h, request(http.MethodGet, "/ui/../etc/passwd")); w.Code == http.StatusOK {
		t.Fatal("served an unknown path")
	}
	if w := serve(h, request(http.MethodGet, "/api/v1/certificates")); w.Code != http.StatusNotFound {
		t.Fatalf("distribution path status = %d", w.Code)
	}
	w := serve(h, request(http.MethodGet, "/"))
	if w.Code != http.StatusFound || w.Header().Get("Location") != UIPath {
		t.Fatalf("root redirect = %d %q", w.Code, w.Header().Get("Location"))
	}
	for _, header := range []string{"Content-Security-Policy", "X-Content-Type-Options", "Referrer-Policy", "X-Frame-Options"} {
		if w.Header().Get(header) == "" {
			t.Fatalf("missing %s", header)
		}
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("admin responses must not be cached")
	}
}

func TestTokenAuthentication(t *testing.T) {
	h := testHandler(t, Access{Auth: AuthToken, TokenHash: sha256.Sum256([]byte("correct-token"))})
	missing := serve(h, request(http.MethodGet, UIPath))
	if missing.Code != http.StatusUnauthorized || !strings.HasPrefix(missing.Header().Get("WWW-Authenticate"), "Basic ") {
		t.Fatalf("missing token = %d %q", missing.Code, missing.Header().Get("WWW-Authenticate"))
	}
	wrong := request(http.MethodGet, UIPath)
	wrong.SetBasicAuth("admin", "wrong-token")
	if w := serve(h, wrong); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong token status = %d", w.Code)
	}
	if strings.Contains(missing.Body.String(), "correct-token") {
		t.Fatal("response disclosed the token")
	}
	basic := request(http.MethodGet, UIPath)
	basic.SetBasicAuth("", "correct-token")
	if w := serve(h, basic); w.Code != http.StatusOK {
		t.Fatalf("basic token status = %d", w.Code)
	}
	bearer := request(http.MethodGet, APIPath)
	bearer.Header.Set("Authorization", "Bearer correct-token")
	if w := serve(h, bearer); w.Code != http.StatusOK {
		t.Fatalf("bearer token status = %d", w.Code)
	}
}

func TestIPAuthentication(t *testing.T) {
	h := testHandler(t, Access{Auth: AuthIP, AllowedIPs: []netip.Prefix{netip.MustParsePrefix("192.0.2.0/24")}})
	if w := serve(h, request(http.MethodGet, UIPath)); w.Code != http.StatusOK {
		t.Fatalf("allowed source status = %d", w.Code)
	}
	mapped := request(http.MethodGet, UIPath)
	mapped.RemoteAddr = "[::ffff:192.0.2.60]:40000"
	if w := serve(h, mapped); w.Code != http.StatusOK {
		t.Fatalf("IPv4-mapped source status = %d", w.Code)
	}
	other := request(http.MethodGet, UIPath)
	other.RemoteAddr = "198.51.100.5:40000"
	// A forwarding header must not override the direct peer address.
	other.Header.Set("X-Forwarded-For", "192.0.2.10")
	if w := serve(h, other); w.Code != http.StatusForbidden {
		t.Fatalf("other source status = %d", w.Code)
	}
}

func TestDomainListPageAndAPI(t *testing.T) {
	h := testHandler(t, Access{Auth: AuthNone})
	page := serve(h, request(http.MethodGet, UIPath))
	if page.Code != http.StatusOK || !strings.HasPrefix(page.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("page = %d %q", page.Code, page.Header().Get("Content-Type"))
	}
	for _, text := range []string{"web.pvt.example.internal", "app.example.internal", "static.example.internal", "別名", "未発行", "2026-01-02 03:04 UTC"} {
		if !strings.Contains(page.Body.String(), text) {
			t.Fatalf("page lacks %q", text)
		}
	}
	for _, asset := range []string{"app.css", "app.js"} {
		if w := serve(h, request(http.MethodGet, UIPath+asset)); w.Code != http.StatusOK || w.Body.Len() == 0 {
			t.Fatalf("%s status = %d", asset, w.Code)
		}
	}
	api := serve(h, request(http.MethodGet, APIPath))
	var report Report
	if err := json.Unmarshal(api.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if report.Inventory.State != "ok" || report.Inventory.Count != 2 || report.DNS.State != "not_configured" || len(report.Domains) != 3 {
		t.Fatalf("report = %+v", report)
	}
	byName := map[string]Domain{}
	for _, domain := range report.Domains {
		byName[domain.Name] = domain
	}
	if d := byName["app.example.internal"]; d.Kind != "alias" || d.Certificate != nil || d.DNS != "unknown" {
		t.Fatalf("alias row = %+v", d)
	}
	if d := byName["web.pvt.example.internal"]; d.Kind != "host" || d.Certificate == nil || d.Certificate.State != "missing" {
		t.Fatalf("host row = %+v", d)
	}
	if d := byName["static.example.internal"]; d.Kind != "target" || d.DNS != "not_applicable" || d.Certificate == nil {
		t.Fatalf("static target row = %+v", d)
	}
}

func TestReportKeepsRowsWhenSourcesFail(t *testing.T) {
	source := Source{
		CertificateDir: t.TempDir(), Targets: []string{"static.example.internal"}, ZoneDir: t.TempDir() + "/absent",
		LoadInventory: func() (InventorySnapshot, error) { return InventorySnapshot{}, errors.New("cache unreadable") },
	}
	report := BuildReport(source, time.Now())
	if report.Inventory.State != "unavailable" || report.DNS.State != "unavailable" || len(report.Domains) != 1 {
		t.Fatalf("report = %+v", report)
	}
}

func TestReportIsCachedBriefly(t *testing.T) {
	calls := 0
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	source := Source{CertificateDir: t.TempDir(), LoadInventory: func() (InventorySnapshot, error) {
		calls++
		return InventorySnapshot{}, nil
	}}
	h, err := newHandler(Access{Auth: AuthNone}, source, nil, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	serve(h, request(http.MethodGet, APIPath))
	serve(h, request(http.MethodGet, UIPath))
	now = now.Add(cacheTTL)
	serve(h, request(http.MethodGet, APIPath))
	if calls != 2 {
		t.Fatalf("inventory reads = %d; want 2", calls)
	}
}
