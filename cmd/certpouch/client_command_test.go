package main

import (
	"bytes"
	"encoding/pem"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/distribution"
)

func TestClientCommandBootstrapsPinnedCA(t *testing.T) {
	base := t.TempDir()
	var bundle []byte
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		distribution.WithCAEndpoint(bundle, http.NotFoundHandler()).ServeHTTP(w, r)
	}))
	server.StartTLS()
	defer server.Close()
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: server.Certificate().Raw})
	bundle = caPEM
	write := func(name, body string) string {
		t.Helper()
		path := filepath.Join(base, name)
		if err := os.WriteFile(path, []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	trust := write("roots.pem", string(caPEM))
	serverConfig := func(endpoint bool) string {
		return write("server.yaml", fmt.Sprintf(`certificates:
  store_dir: %q
  trust_ca_file: %q
  issuer: {certificate_file: %q}
  targets: [{name: web.example.internal}]
distribution:
  ca_endpoint: %t
  tls: {certificate_file: %q, private_key_file: %q}
  clients: []
`, filepath.Join(base, "store"), trust, trust, endpoint, trust, trust))
	}
	var stdout, stderr bytes.Buffer
	run := func(args ...string) int {
		stdout.Reset()
		stderr.Reset()
		return runConfigure(args, strings.NewReader(""), &stdout, &stderr)
	}

	if code := run("client-command", "--config", serverConfig(false), "--url", server.URL); code != 2 ||
		!strings.Contains(stderr.String(), "distribution.ca_endpoint") {
		t.Fatalf("disabled endpoint: exit %d: %s", code, &stderr)
	}
	out := filepath.Join(base, "client")
	if code := run("client-command", "--config", serverConfig(true), "--url", server.URL,
		"--id", "web", "--name", "web.example.internal", "--unit", "nginx.service", "--out", out); code != 0 {
		t.Fatalf("client-command exit %d: %s", code, &stderr)
	}
	pin := distribution.CertificateSHA256(server.Certificate())
	line := strings.TrimSpace(stdout.String())
	if !strings.HasPrefix(line, "certpouch configure client ") || !strings.Contains(line, "--ca-sha256 "+pin) {
		t.Fatalf("unexpected client command: %s", line)
	}
	t.Run("configure client from printed command", func(t *testing.T) {
		if runtime.GOOS != "linux" {
			t.Skip("configure client deploys certificates only on Linux")
		}
		if code := run(shellWords(t, line)[2:]...); code != 0 {
			t.Fatalf("configure client from printed command exit %d: %s", code, &stderr)
		}
		got, err := os.ReadFile(filepath.Join(out, "trust-ca.pem"))
		if err != nil || !bytes.Equal(got, caPEM) {
			t.Fatalf("fetched trust anchor: %v", err)
		}
		cfg, err := config.LoadClient(filepath.Join(out, "client.yaml"))
		if err != nil || !cfg.Targets[0].Policy.IssuerFromChain || cfg.TLSRoots == nil {
			t.Fatalf("generated client config: %+v, %v", cfg.Targets, err)
		}
	})

	if code := run("client-command", "--config", serverConfig(true), "--url", server.URL); code != 0 ||
		!strings.Contains(stdout.String(), "--id CLIENT_ID") || !strings.Contains(stderr.String(), "Replace CLIENT_ID") {
		t.Fatalf("placeholders: exit %d: %s %s", code, &stdout, &stderr)
	}
	if code := run("client-command", "--config", serverConfig(true), "--url", server.URL, "--action", "reload"); code != 0 || !strings.Contains(stdout.String(), "--action reload") {
		t.Fatalf("client command ignored requested action: %d %s", code, &stderr)
	}
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"client-command"}, "Usage:"},
		{[]string{"client-command", "--config", serverConfig(true), "--url", server.URL, "--out", "relative"}, "Usage:"},
		{[]string{"client-command", "--config", serverConfig(true), "--url", server.URL, "--action", "start"}, "invalid --id"},
		{[]string{"client-command", "--config", serverConfig(true), "--url", server.URL, "--id", "../escape"}, "invalid --id"},
	} {
		if code := run(tc.args...); code != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
			t.Fatalf("invalid client command arguments accepted: %d %s", code, &stderr)
		}
	}
	if code := run("client-command", "--config", serverConfig(true), "--url", "http://example.test"); code != 2 {
		t.Fatalf("plain HTTP URL accepted: %d", code)
	}
	other := filepath.Join(base, "other")
	if code := run("client", "--out", other, "--url", server.URL, "--id", "web", "--name", "web.example.internal",
		"--unit", "nginx.service", "--ca-sha256", strings.Repeat("0", 64)); code != 1 ||
		!strings.Contains(stderr.String(), "does not contain every pinned certificate") {
		t.Fatalf("wrong pin: exit %d: %s", code, &stderr)
	}
	if _, err := os.Stat(other); !os.IsNotExist(err) {
		t.Fatalf("failed bootstrap left a configuration directory: %v", err)
	}
}

// shellWords splits the subset of POSIX shell syntax shellQuote produces.
func shellWords(t *testing.T, line string) []string {
	t.Helper()
	var words []string
	var word strings.Builder
	inWord, quoted := false, false
	for _, r := range line {
		switch {
		case r == '\'':
			quoted, inWord = !quoted, true
		case r == ' ' && !quoted:
			if inWord {
				words = append(words, word.String())
				word.Reset()
			}
			inWord = false
		case r == '\\' && !quoted:
			// Only the '\'' escape is produced; the quote that follows is literal.
			inWord = true
			word.WriteRune('\'')
			quoted = true
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if quoted {
		t.Fatalf("unterminated quote in %q", line)
	}
	if inWord {
		words = append(words, word.String())
	}
	return words
}

func TestShellQuote(t *testing.T) {
	if got := shellWords(t, shellQuote(`C:\it's dir`)); len(got) != 1 || got[0] != `C:\it's dir` {
		t.Fatalf("shellQuote round trip: %q", got)
	}
	for in, want := range map[string]string{
		"https://certs.example.internal:8443": "https://certs.example.internal:8443",
		"a b":                                 "'a b'",
		"it's":                                `'it'\''s'`,
		"$(id)":                               "'$(id)'",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}
