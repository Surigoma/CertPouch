package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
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
	"github.com/Surigoma/CertPouch/internal/dns"
)

// TestPullBootstrapPlacesFirstGenerationWithoutServiceAction covers the
// container flow: the consumer does not exist yet, so the configured command
// would fail, and bootstrap must place the certificate without running it.
func TestPullBootstrapPlacesFirstGenerationWithoutServiceAction(t *testing.T) {
	base := t.TempDir()
	write := func(name string, data []byte, mode os.FileMode) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, data, mode); err != nil {
			t.Fatal(err)
		}
		return path
	}
	store, destination := filepath.Join(base, "store"), filepath.Join(base, "destination")
	for _, dir := range []string{store, destination} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	certs := workflowCertificates(t)
	caFile := write("ca.pem", certs.caPEM, 0600)
	tlsCertFile, tlsKeyFile := write("tls.pem", certs.listener.cert, 0600), write("tls.key", certs.listener.key, 0600)
	firstFile, firstKeyFile := write("first.pem", certs.first.cert, 0600), write("first.key", certs.first.key, 0600)
	secondFile, secondKeyFile := write("second.pem", certs.second.cert, 0600), write("second.key", certs.second.key, 0600)
	rawToken := make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		t.Fatal(err)
	}
	token := base64.RawURLEncoding.EncodeToString(rawToken)
	tokenFile := write("token", []byte(token+"\n"), 0600)
	hashFile := write("token.sha256", []byte(fmt.Sprintf("%x\n", sha256.Sum256([]byte(token)))), 0600)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}
	inventory := []byte(`{"valueRanges":[{"values":[["","127.0.0","1","node","","","web"]]}]}`)
	cache := write("inventory.json", inventory, 0600)
	write("inventory.json"+dns.CacheFreshnessSuffix, []byte(fmt.Sprintf(`{"fetched_at":%q,"sha256":%q}`,
		time.Now().UTC().Format(time.RFC3339Nano), fmt.Sprintf("%x", sha256.Sum256(inventory)))), 0600)
	serverConfig := write("server.yaml", []byte(fmt.Sprintf(`
distribution:
  listen: %q
  refresh_interval: "1s"
  tls: {certificate_file: %q, private_key_file: %q}
  clients:
    - {id: bootstrap, enabled: true, token_hash_file: %q}
certificates:
  store_dir: %q
  trust_ca_file: %q
  targets:
    - {name: web.example.internal, expected_dns_sans: [web.example.internal], issuer_certificate: %q}
inventory: {cache_file: %q, fallback_prefix: "127.0.0", max_age: "1h"}
dns: {zone: example.internal}
`, addr, tlsCertFile, tlsKeyFile, hashFile, store, caFile, caFile, cache)), 0600)
	commandLog := filepath.Join(base, "command.log")
	command := write("restart-container", []byte("#!/bin/sh\nprintf 'ran\\n' >> \"$1\"\nexit 1\n"), 0700)
	clientConfig := write("client.yaml", []byte(fmt.Sprintf(`
server: {url: %q, ca_file: %q}
client: {id: bootstrap, token_file: %q}
validation: {trust_ca_file: %q}
certificates:
  - name: web.example.internal
    destination: %q
    expected_dns_sans: [web.example.internal]
    issuer_certificate: %q
    command:
      args: [%q, %q]
      timeout: 1s
      verify_tls: {address: "127.0.0.1:1", server_name: web.example.internal, timeout: 1s}
`, "https://"+addr, caFile, tokenFile, caFile, destination, caFile, command, commandLog)), 0600)

	var output, diagnostic bytes.Buffer
	publish := func(cert, key string) string {
		t.Helper()
		output.Reset()
		diagnostic.Reset()
		if code := runPublish([]string{"--config", serverConfig, "--name", "web.example.internal", "--certificate", cert, "--private-key", key}, &output, &diagnostic); code != 0 {
			t.Fatalf("publish exit %d: %s", code, &diagnostic)
		}
		fields := strings.Fields(output.String())
		if len(fields) != 2 {
			t.Fatalf("unexpected publish response: %s", &output)
		}
		return fields[1]
	}
	pull := func(args ...string) (int, string) {
		t.Helper()
		output.Reset()
		diagnostic.Reset()
		code := runPull(t.Context(), append(args, "--config", clientConfig), &output, &diagnostic)
		return code, output.String()
	}
	current := func() string {
		t.Helper()
		link, err := os.Readlink(filepath.Join(destination, "current"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Base(link)
	}

	first := publish(firstFile, firstKeyFile)
	ctx, cancel := context.WithCancel(t.Context())
	result := make(chan int, 1)
	go func() {
		result <- runServerWith(ctx, []string{"--config", serverConfig}, io.Discard, io.Discard, func(cfg *config.Server) {
			if cfg.PublicationRefresh != 0 {
				cfg.PublicationRefresh = 50 * time.Millisecond
			}
		})
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-result:
		case <-time.After(5 * time.Second):
			t.Error("server did not stop")
		}
	})
	roots := x509.NewCertPool()
	roots.AddCert(certs.ca)
	health := &http.Client{Timeout: 300 * time.Millisecond, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS12},
	}}
	defer health.CloseIdleConnections()
	ready := false
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if resp, err := health.Get("https://" + addr + "/api/v1/health"); err == nil {
			resp.Body.Close()
			if ready = resp.StatusCode == http.StatusOK; ready {
				break
			}
		}
	}
	if !ready {
		t.Fatal("HTTPS server did not become ready")
	}

	if code, out := pull("--bootstrap", "--dry-run"); code != 0 || out != "web.example.internal\tinstall\t"+first+"\n" {
		t.Fatalf("bootstrap preview = %d %q: %s", code, out, &diagnostic)
	}
	if _, err := os.Lstat(filepath.Join(destination, "current")); !os.IsNotExist(err) {
		t.Fatalf("preview changed the destination: %v", err)
	}
	if code, out := pull("--bootstrap"); code != 0 || out != "web.example.internal\tinstall\t"+first+"\n" {
		t.Fatalf("bootstrap = %d %q: %s", code, out, &diagnostic)
	}
	if current() != first {
		t.Fatalf("current = %s, want %s", current(), first)
	}
	for _, name := range []string{"certificate.pem", "chain.pem", "fullchain.pem", "private-key.pem"} {
		if _, err := os.Stat(filepath.Join(destination, "current", name)); err != nil {
			t.Fatalf("missing %s: %v", name, err)
		}
	}
	if _, err := os.Stat(commandLog); !os.IsNotExist(err) {
		t.Fatalf("bootstrap ran the deployment command: %v", err)
	}
	if code, out := pull("--bootstrap"); code != 0 || out != "web.example.internal\tunchanged\t"+first+"\n" {
		t.Fatalf("repeated bootstrap = %d %q: %s", code, out, &diagnostic)
	}

	second := publish(secondFile, secondKeyFile)
	want := "web.example.internal\tpresent\t" + second + "\n"
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		code, out := pull("--bootstrap", "--dry-run")
		if code == 0 && out == want {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("bootstrap preview after update = %d %q: %s", code, out, &diagnostic)
		}
	}
	if code, out := pull("--bootstrap"); code != 0 || out != want {
		t.Fatalf("bootstrap with existing generation = %d %q: %s", code, out, &diagnostic)
	}
	if current() != first {
		t.Fatalf("bootstrap replaced the existing generation: %s", current())
	}
	if _, err := os.Stat(commandLog); !os.IsNotExist(err) {
		t.Fatalf("bootstrap ran the deployment command: %v", err)
	}

	// An interrupted transaction needs the service-aware recovery of a
	// regular pull, so bootstrap must refuse it without touching anything.
	lock := filepath.Join(destination, ".pull-lock")
	if err := os.Mkdir(lock, 0700); err != nil {
		t.Fatal(err)
	}
	if code, _ := pull("--bootstrap"); code != 1 || !strings.Contains(diagnostic.String(), "interrupted deployment is pending") {
		t.Fatalf("bootstrap accepted an interrupted deployment: %d: %s", code, &diagnostic)
	}
	if _, err := os.Lstat(lock); err != nil {
		t.Fatalf("bootstrap removed the interrupted transaction: %v", err)
	}
}
