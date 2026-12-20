package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/distribution"
	"github.com/Surigoma/CertPouch/internal/pki"
)

func TestServerAdminAndDynamicInventoryRefresh(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	material := workflowCertificates(t)
	ca := write("ca.pem", material.caPEM)
	caKey := write("ca.key", material.caKeyPEM)
	cert := write("tls.pem", material.listener.cert)
	key := write("tls.key", material.listener.key)
	cache := write("cache.json", []byte(`{"valueRanges":[{"values":[["","127.0.0","1","web","",""]]}]}`))
	store := filepath.Join(dir, "store")
	if err := os.Mkdir(store, 0700); err != nil {
		t.Fatal(err)
	}
	zoneDir := filepath.Join(dir, "zones")
	if err := os.Mkdir(zoneDir, 0700); err != nil {
		t.Fatal(err)
	}
	port := func() net.Listener {
		t.Helper()
		l, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	distributionListener, adminListener := port(), port()
	address, adminAddress := distributionListener.Addr().String(), adminListener.Addr().String()
	if err := distributionListener.Close(); err != nil {
		t.Fatal(err)
	}
	if err := adminListener.Close(); err != nil {
		t.Fatal(err)
	}
	configBody := fmt.Sprintf(`distribution:
  listen: %q
  auth: ip
  refresh_interval: 1s
  tls: {certificate_file: %q, private_key_file: %q}
certificates:
  store_dir: %q
  trust_ca_file: %q
  issuer: {certificate_file: %q, private_key_file: %q}
  validity: 1h
  renew_before: 1m
inventory: {cache_file: %q, fallback_prefix: "127.0.0"}
dns:
  zone: example.internal
  nsd: {zone_dir: %q}
admin:
  listen: %q
  auth: none
  expires_within: 2h
  tls: {certificate_file: %q, private_key_file: %q}
`, address, cert, key, store, ca, ca, caKey, cache, zoneDir, adminAddress, cert, key)
	path := write("server.yaml", []byte(configBody))
	var out, diagnostics bytes.Buffer
	if code := runServer(t.Context(), []string{"--config", path, "--check-config"}, &out, &diagnostics); code != 0 {
		t.Fatalf("check config: %d %s", code, &diagnostics)
	}
	invalidKey := write("invalid.key", []byte("not a TLS key"))
	// Replace only the separate admin key, leaving the distribution pair valid.
	adminStart := strings.LastIndex(configBody, "  tls:")
	adminInvalid := configBody[:adminStart] + strings.Replace(configBody[adminStart:], fmt.Sprintf("%q", key), fmt.Sprintf("%q", invalidKey), 1)
	badPath := write("bad.yaml", []byte(adminInvalid))
	diagnostics.Reset()
	if code := runServer(t.Context(), []string{"--config", badPath, "--check-config"}, &out, &diagnostics); code != 1 || !strings.Contains(diagnostics.String(), "check admin TLS key pair") {
		t.Fatalf("invalid admin TLS: %d %s", code, &diagnostics)
	}
	missingStore := strings.Replace(configBody, fmt.Sprintf("store_dir: %q", store), fmt.Sprintf("store_dir: %q", filepath.Join(dir, "missing")), 1)
	invalidRevocations := write("revocations.yaml", []byte("client_ids: []\n"))
	revocationBody := strings.Replace(configBody, "  auth: ip\n", fmt.Sprintf("  auth: ip\n  revocation_file: %q\n", invalidRevocations), 1)
	for _, tc := range []struct {
		name, body, want string
		code             int
	}{{"missing store", missingStore, "inspect certificate directory", 1}, {"invalid revocation list", revocationBody, "explicit client_ids", 2}} {
		t.Run(tc.name, func(t *testing.T) {
			p := write("preflight.yaml", []byte(tc.body))
			var stdout, stderr bytes.Buffer
			if code := runServer(t.Context(), []string{"--config", p, "--check-config"}, &stdout, &stderr); code != tc.code || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("unsafe server preflight: %d %s", code, &stderr)
			}
		})
	}
	occupied := port()
	occupiedAddress := occupied.Addr().String()
	occupiedConfig := write("occupied.yaml", []byte(strings.Replace(configBody, fmt.Sprintf("listen: %q", address), fmt.Sprintf("listen: %q", occupiedAddress), 1)))
	failedCtx, failedCancel := context.WithTimeout(t.Context(), 3*time.Second)
	diagnostics.Reset()
	code := runServer(failedCtx, []string{"--config", occupiedConfig}, &out, &diagnostics)
	failedCancel()
	occupied.Close()
	if code != 1 || !strings.Contains(diagnostics.String(), "address already in use") {
		t.Fatalf("listener bind failure hidden: %d %s", code, &diagnostics)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan int, 1)
	refreshes := make(chan error, 10)
	go func() {
		result <- runServerWith(ctx, []string{"--config", path}, io.Discard, io.Discard, func(cfg *config.Server) {
			cfg.InventoryRefresh = 20 * time.Millisecond
			cfg.PublicationRefresh = 20 * time.Millisecond
			original := cfg.ReloadInventoryPublications
			cfg.ReloadInventoryPublications = func() (map[string]pki.Policy, []distribution.Client, error) {
				p, c, err := original()
				select {
				case refreshes <- err:
				default:
				}
				return p, c, err
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case code := <-result:
			if code != 0 {
				t.Errorf("server exit %d", code)
			}
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	roots := x509.NewCertPool()
	roots.AddCert(material.ca)
	client := &http.Client{Timeout: 250 * time.Millisecond, Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12}}}
	defer client.CloseIdleConnections()
	for deadline := time.Now().Add(5 * time.Second); ; {
		resp, err := client.Get("https://" + adminAddress + "/ui/api/domains")
		if err == nil {
			body, readErr := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != 200 || readErr != nil || !bytes.Contains(body, []byte("web")) {
				t.Fatalf("admin response %d %s %v", resp.StatusCode, body, readErr)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("admin listener unavailable: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-refreshes:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("inventory refresh never ran")
	}
	if err := os.WriteFile(cache, []byte("malformed"), 0600); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(5 * time.Second)
	for {
		select {
		case err := <-refreshes:
			if err != nil {
				return
			}
		case <-deadline:
			t.Fatal("invalid inventory was not rejected during refresh")
		}
	}
}
