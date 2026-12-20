package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCommandsRejectMissingConfiguration(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.yaml")
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"server", []string{"server", "--config", missing, "--check-config"}, 2, "read server config"},
		{"pull", []string{"pull", "--config", missing}, 2, "read client config"},
		{"pull dry run", []string{"pull", "--dry-run", "--config", missing}, 2, "read client config"},
		{"status options", []string{"status"}, 2, "Usage:"},
		{"status", []string{"status", "--config", missing}, 2, "read client config"},
		{"publish options", []string{"cert", "publish"}, 2, "Usage"},
		{"publish", []string{"cert", "publish", "--config", missing, "--name", "web.example.test", "--certificate", missing, "--private-key", missing}, 2, "read server config"},
		{"renew options", []string{"cert", "renew"}, 2, "Usage"},
		{"renew", []string{"cert", "renew", "--config", missing, "--dry-run"}, 2, "config"},
		{"publication status options", []string{"cert", "status"}, 2, "Usage"},
		{"publication status", []string{"cert", "status", "--config", missing}, 2, "config"},
		{"fetch options", []string{"dns", "fetch"}, 2, "Usage"},
		{"fetch", []string{"dns", "fetch", "--config", missing}, 2, "config"},
		{"fetch status", []string{"dns", "fetch", "--status", "--config", missing}, 2, "config"},
		{"pipeline", []string{"pipeline", "--config", missing, "--check"}, 2, "config"},
		{"sync options", []string{"dns", "sync", "--config", missing}, 2, "Usage"},
		{"sync", []string{"dns", "sync", "--config", missing, "--dry-run"}, 1, "config"},
		{"apply options", []string{"dns", "apply", "--candidate", missing}, 2, "Usage"},
		{"remote DNS endpoint", []string{"dns", "apply", "--candidate", missing, "--zone-dir", dir, "--nsd-config", missing, "--dns-address", "192.0.2.10:53"}, 2, "loopback"},
		{"diff options", []string{"dns", "diff", "--candidate", missing}, 2, "Usage"},
		{"diff missing snapshot", []string{"dns", "diff", "--candidate", missing, "--baseline", missing}, 1, "baseline snapshot"},
		{"update options", []string{"update", "unexpected"}, 2, "Usage"},
		{"development update check", []string{"update", "--check"}, 1, "tagged stable release"},
		{"version options", []string{"--version", "unexpected"}, 2, "Usage:"},
		{"nested help", []string{"help", "help"}, 2, "Usage:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if got := run(t.Context(), tc.args, &stdout, &stderr); got != tc.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want exit=%d and %q", got, &stdout, &stderr, tc.code, tc.want)
			}
		})
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("rejected commands modified local state: %v, %v", entries, err)
	}
	var stdout, stderr bytes.Buffer
	if code := run(t.Context(), []string{"--version"}, &stdout, &stderr); code != 0 || strings.TrimSpace(stdout.String()) != releaseVersion || stderr.Len() != 0 {
		t.Fatalf("version response: %d, %q, %q", code, &stdout, &stderr)
	}
}

func TestConfigureRejectsInvalidArgumentsBeforeWriting(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "client")
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, []byte("invalid certificate"), 0600); err != nil {
		t.Fatal(err)
	}
	client := []string{"client", "--out", out, "--id", "node", "--name", "web.example.test", "--url", "https://example.test", "--unit", "web.service"}
	dns := []string{"dns", "--out", out, "--cache", filepath.Join(dir, "cache.json"), "--zone", "example.test", "--primary", "ns.example.test", "--fallback-prefix", "192.0.2"}
	server := []string{"server", "--out", out, "--id", "node", "--name", "web.example.test", "--trust-ca", ca, "--issuer", ca, "--tls-cert", ca, "--tls-key", ca, "--zone", "example.test", "--fallback-prefix", "192.0.2"}
	missingHash := filepath.Join(dir, "missing.sha256")
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"missing CA option", client, 2, "--trust-ca or --ca-sha256"},
		{"manual CA without TLS CA", append(append([]string{}, client...), "--trust-ca", ca), 1, "--server-ca is required"},
		{"relative TLS CA", append(append([]string{}, client...), "--trust-ca", ca, "--server-ca", "relative.pem"), 1, "--server-ca must be an absolute path"},
		{"conflicting CA options", append(append([]string{}, client...), "--trust-ca", ca, "--ca-sha256", strings.Repeat("0", 64)), 1, "mutually exclusive"},
		{"invalid TLS CA", append(append([]string{}, client...), "--server-ca", ca, "--ca-sha256", strings.Repeat("0", 64)), 1, "--server-ca contains no certificates"},
		{"missing TLS CA file", append(append([]string{}, client...), "--server-ca", filepath.Join(dir, "missing.pem"), "--ca-sha256", strings.Repeat("0", 64)), 1, "read --server-ca"},
		{"incomplete Sheets settings", append(append([]string{}, dns...), "--spreadsheet-id", "test-id"), 2, "requires --spreadsheet-id, --service-account"},
		{"empty nameserver", append(append([]string{}, dns...), "--nameserver", " "), 2, "value must not be empty"},
		{"extra DNS argument", append(append([]string{}, dns...), "extra"), 2, "Usage"},
		{"missing DNS options", []string{"dns"}, 2, "Usage"},
		{"missing client unit", []string{"client", "--out", out, "--id", "node", "--name", "web.example.test", "--trust-ca", ca, "--url", "https://example.test"}, 2, "Usage"},
		{"invalid client ID", append(append([]string{}, client...), "--id", "../escape", "--trust-ca", ca), 2, "Usage"},
		{"server without inventory", append(append([]string{}, server...), "--token-hash", missingHash), 1, "exactly one of --cache and --csv"},
		{"server missing token hash", append(append([]string{}, server...), "--token-hash", missingHash, "--cache", filepath.Join(dir, "cache.json")), 1, "inspect client token hash"},
		{"server token hash directory", append(append([]string{}, server...), "--token-hash", dir, "--cache", filepath.Join(dir, "cache.json")), 1, "regular file containing a lowercase SHA-256"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			if code := runConfigure(tc.args, strings.NewReader(""), &stdout, &stderr); code != tc.code || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit=%d stdout=%q stderr=%q; want %d and %q", code, &stdout, &stderr, tc.code, tc.want)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("failed configuration left output directory: %v", err)
			}
		})
	}
}
