package main

import (
	"bytes"
	"context"
	"crypto/x509"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/config"
	"github.com/Surigoma/CertPouch/internal/deployment"
	"github.com/Surigoma/CertPouch/internal/pki"
)

func TestInspectStatusChecksActualGenerationAndSyncRecord(t *testing.T) {
	dir := t.TempDir()
	material := workflowCertificates(t)
	roots := x509.NewCertPool()
	roots.AddCert(material.ca)
	policy := pki.Policy{Roots: roots, Issuer: material.ca, IPs: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	target := config.Target{Name: "listener.example.test", Destination: dir, StateFile: filepath.Join(dir, ".sync.json"), Policy: policy}
	s, err := deployment.Begin(deployment.Options{Destination: dir, UID: -1, GID: -1, CertificateMode: 0644, PrivateKeyMode: 0600})
	if err != nil {
		t.Fatal(err)
	}
	version := strings.Repeat("a", 32)
	bundle := pki.Bundle{CertificatePEM: material.listener.cert, PrivateKeyPEM: material.listener.key}
	if err := s.Install(t.Context(), version, bundle, func(context.Context) error { return nil }); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	desc, err := pki.DescribeLeaf(bundle.CertificatePEM)
	if err != nil {
		t.Fatal(err)
	}
	if got := inspectStatus(target, now); got.State != "installed" || got.Version != version || len(got.IPs) != 1 || got.IPs[0] != "127.0.0.1" {
		t.Fatalf("valid state: %+v", got)
	}
	if got := inspectStatus(target, desc.Leaf.NotAfter); got.State != "expired" {
		t.Fatalf("expiry boundary: %+v", got)
	}
	invalid := target
	invalid.Policy.IPs = []netip.Addr{netip.MustParseAddr("192.0.2.10")}
	if got := inspectStatus(invalid, now); got.State != "invalid" {
		t.Fatalf("SAN mismatch was hidden: %+v", got)
	}
	if err := deployment.RecordSync(target.StateFile, deployment.SyncState{Version: strings.Repeat("b", 32), Fingerprint: desc.Fingerprint, SyncedAt: now.UTC()}); err != nil {
		t.Fatal(err)
	}
	if got := inspectStatus(target, now); got.State != "state_mismatch" || got.LastSync != nil {
		t.Fatalf("mismatched state was hidden: %+v", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "current", "certificate.pem"), []byte("not PEM"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "current", "fullchain.pem"), []byte("not PEM\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if got := inspectStatus(target, now); got.State != "invalid" {
		t.Fatalf("unparseable leaf was hidden: %+v", got)
	}
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, material.caPEM, 0600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "status.yaml")
	body := fmt.Sprintf(`validation: {trust_ca_file: %q, issuer_certificate: %q}
certificates:
  - {name: z.example.test, destination: %q}
  - {name: a.example.test, destination: %q}
`, ca, ca, filepath.Join(dir, "z"), filepath.Join(dir, "a"))
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	var output, diagnostics bytes.Buffer
	if code := runStatus([]string{"--config", path}, &output, &diagnostics); code != 1 || strings.Index(output.String(), "a.example.test") > strings.Index(output.String(), "z.example.test") {
		t.Fatalf("unexpected status order or code: %d %s", code, &output)
	}
	diagnostics.Reset()
	if code := runStatus([]string{"--config", path}, rejectedOutput{}, &diagnostics); code != 1 || !strings.Contains(diagnostics.String(), "injected output failure") {
		t.Fatalf("status concealed write failure: %d %s", code, &diagnostics)
	}
}
