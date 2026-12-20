package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/pki"
)

type rejectedOutput struct{}

func (rejectedOutput) Write([]byte) (int, error) { return 0, errors.New("injected output failure") }

func TestRenewalReportsPreflightAndReportingFailures(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "web.example.test"
	server := config.Server{CertificateDir: dir, Policies: map[string]pki.Policy{name: {}}}
	renewal := config.Renewal{Profiles: []config.RenewalProfile{{Name: name}}}
	var output bytes.Buffer
	bad := server
	bad.CertificateDir = filepath.Join(dir, "missing")
	if err := renewCertificates(t.Context(), bad, renewal, true, &output); err == nil {
		t.Fatal("missing store accepted")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := renewCertificates(ctx, server, renewal, true, &output); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled renewal: %v", err)
	}
	if err := renewCertificates(t.Context(), server, config.Renewal{Profiles: []config.RenewalProfile{{Name: "unknown.example.test"}}}, true, &output); err == nil || !strings.Contains(err.Error(), "not configured on the server") {
		t.Fatalf("unknown profile accepted: %v", err)
	}
	if err := renewCertificates(t.Context(), server, renewal, true, rejectedOutput{}); err == nil || !strings.Contains(err.Error(), "injected output failure") {
		t.Fatalf("output failure hidden: %v", err)
	}
	if err := renewCertificates(t.Context(), server, renewal, false, &output); err == nil {
		t.Fatal("renewal with no signing key succeeded")
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("failed renewal created state: %v %v", entries, err)
	}
}

func TestRenewalContinuesAfterInvalidPublication(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0700); err != nil {
		t.Fatal(err)
	}
	const broken, healthy = "broken.example.internal", "healthy.example.internal"
	if err := os.WriteFile(filepath.Join(dir, broken), nil, 0600); err != nil {
		t.Fatal(err)
	}
	server := config.Server{CertificateDir: dir, Policies: map[string]pki.Policy{broken: {}, healthy: {}}}
	renewal := config.Renewal{Profiles: []config.RenewalProfile{{Name: broken}, {Name: healthy}}}
	var out bytes.Buffer
	err := renewCertificates(t.Context(), server, renewal, true, &out)
	if err == nil || !strings.Contains(err.Error(), broken) || !strings.Contains(out.String(), healthy+"\tissue") {
		t.Fatalf("output=%q error=%v", out.String(), err)
	}
}
