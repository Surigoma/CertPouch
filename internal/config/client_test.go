package config

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Surigoma/CertPouch/internal/distribution"
)

func TestLoadClientDeployment(t *testing.T) {
	issuer := writeTestIssuer(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "client.yaml")
	token := filepath.Join(dir, "token")
	state := filepath.Join(dir, "state")
	dest := filepath.Join(dir, "web")
	const name = "web.example.internal"
	if err := os.WriteFile(token, []byte("test-token\r\n"), 0600); err != nil {
		t.Fatal(err)
	}
	base := fmt.Sprintf(`server: {url: "https://certs.example.internal", ca_file: %q}
client: {id: "web", token_file: %q, state_dir: %q}
validation: {trust_ca_file: %q, issuer_certificate: %q}
certificates:
  - name: %q
    destination: %q
`, issuer, token, state, issuer, issuer, name, dest)
	const command = `    command:
      args: ["reload-app", "service name", "$ENV"]
      timeout: 10s
      verify_tls: {address: "127.0.0.1:8443", server_name: "web.example.internal", timeout: 2s}
`
	writeConfig := func(t *testing.T, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeConfig(t, base+command)
	client, err := LoadClient(path)
	if err != nil {
		t.Fatal(err)
	}
	if client.Token != "test-token" || client.TLSRoots == nil || len(client.Targets) != 1 {
		t.Fatal("client authentication or deployment settings were not loaded")
	}
	target := client.Targets[0]
	if !slices.Equal(target.CommandArgs, []string{"reload-app", "service name", "$ENV"}) ||
		target.CommandTimeout != 10*time.Second || target.TLSAddress != "127.0.0.1:8443" ||
		target.TLSServerName != name || target.TLSVerifyTimeout != 2*time.Second ||
		filepath.Dir(target.StateFile) != state || !slices.Equal(target.Policy.DNS, []string{name}) {
		t.Fatalf("unexpected deployment settings: %+v", target)
	}
	if err := os.Remove(token); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadClient(path); err == nil || !strings.Contains(err.Error(), "read client token file") {
		t.Fatalf("LoadClient with missing token: %v", err)
	}
	local, err := LoadLocalClient(path)
	if err != nil || len(local.Targets) != 1 || local.Targets[0].StateFile != target.StateFile {
		t.Fatalf("local status cannot find the deployment state: %+v, %v", local.Targets, err)
	}
	ipConfig := strings.Replace(base, fmt.Sprintf("token_file: %q", token), "auth: ip", 1)
	writeConfig(t, ipConfig)
	ipClient, err := LoadClient(path)
	if err != nil || ipClient.Auth != distribution.AuthIP || ipClient.Token != "" {
		t.Fatalf("IP client configuration: %v", err)
	}
	writeConfig(t, strings.Replace(ipConfig, "auth: ip", "auth: mtls", 1))
	if _, err := LoadClient(path); err == nil || !strings.Contains(err.Error(), "requires absolute client.tls_certificate") {
		t.Fatalf("mTLS configuration without credentials: %v", err)
	}

	chainIssuer := strings.Replace(base, fmt.Sprintf("issuer_certificate: %q", issuer), "issuer_from_chain: true", 1)
	writeConfig(t, chainIssuer)
	fromChain, err := LoadLocalClient(path)
	if err != nil || !fromChain.Targets[0].Policy.IssuerFromChain || fromChain.Targets[0].Policy.Issuer != nil {
		t.Fatalf("issuer_from_chain configuration: %+v, %v", fromChain.Targets, err)
	}
	writeConfig(t, chainIssuer+fmt.Sprintf("    issuer_certificate: %q\n", issuer))
	pinned, err := LoadLocalClient(path)
	if err != nil || pinned.Targets[0].Policy.IssuerFromChain || pinned.Targets[0].Policy.Issuer == nil {
		t.Fatalf("per-certificate issuer should override issuer_from_chain: %v", err)
	}

	for _, tc := range []struct {
		name, config, want string
	}{
		{"issuer and chain issuer", strings.Replace(base, "issuer_certificate:", "issuer_from_chain: true, issuer_certificate:", 1), "incompatible with validation.issuer_certificate"},
		{"no issuer", strings.Replace(base, fmt.Sprintf(", issuer_certificate: %q", issuer), "", 1), "issuer path and expected SANs are required"},
		{"two activation mechanisms", base + command + "    service: {unit: web.service, action: reload}\n", "cannot configure both service and command"},
		{"empty executable", base + "    command: {args: [\"\"]}\n", "requires an executable"},
		{"invalid command timeout", base + strings.Replace(command, "10s", "0s", 1), "must be a positive duration"},
		{"invalid verification timeout", base + strings.Replace(command, "2s", "3m", 1), "must be between 1s and 2m"},
		{"overlapping deployments", base + fmt.Sprintf("  - {name: other.example.internal, destination: %q}\n", filepath.Join(dest, "other")), "destinations must not overlap"},
		{"duplicate target name", base + fmt.Sprintf("  - {name: %q, destination: %q}\n", name, filepath.Join(dir, "other")), "unique name"},
		{"relative destination", strings.Replace(base, fmt.Sprintf("destination: %q", dest), "destination: relative", 1), "absolute destination"},
		{"root destination", strings.Replace(base, fmt.Sprintf("destination: %q", dest), fmt.Sprintf("destination: %q", filepath.VolumeName(dest)+string(filepath.Separator)), 1), "filesystem root"},
		{"empty target list", strings.Split(base, "certificates:")[0] + "certificates: []\n", "configure at least one certificate"},
		{"unknown auth", strings.Replace(base, "client: {", "client: {auth: unknown, ", 1), "client.auth must be"},
		{"IP mode with token", strings.Replace(base, "client: {", "client: {auth: ip, ", 1), "token_file is incompatible"},
		{"IP mode with TLS key", strings.Replace(ipConfig, "auth: ip", "auth: ip, tls_private_key: key.pem", 1), "incompatible with client TLS credentials"},
		{"relative trust CA", strings.Replace(base, fmt.Sprintf("trust_ca_file: %q", issuer), "trust_ca_file: ca.pem", 1), "paths must be absolute"},
		{"relative state path", strings.Replace(base, fmt.Sprintf("state_dir: %q", state), "state_dir: state", 1), "paths must be absolute"},
		{"missing validation CA", strings.Replace(base, fmt.Sprintf("trust_ca_file: %q", issuer), fmt.Sprintf("trust_ca_file: %q", filepath.Join(dir, "missing.pem")), 1), "load certificate validation CA"},
		{"service action absent", base + "    service: {unit: web.service}\n", "requires unit and action"},
		{"TLS address absent", base + "    service: {unit: web.service, action: reload, verify_tls: {server_name: web.example.internal}}\n", "requires address and server_name"},
		{"NUL in command argument", base + "    command: {args: [app, \"\\0\"]}\n", "cannot contain NUL"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfig(t, tc.config)
			if _, err := LoadLocalClient(path); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("LoadLocalClient error = %v, want %q", err, tc.want)
			}
		})
	}
	for _, tc := range []struct{ name, config, want string }{
		{"relative network CA", strings.Replace(ipConfig, fmt.Sprintf("ca_file: %q", issuer), "ca_file: ca.pem", 1), "TLS CA and token paths must be absolute"},
		{"missing network CA", strings.Replace(ipConfig, fmt.Sprintf("ca_file: %q", issuer), fmt.Sprintf("ca_file: %q", filepath.Join(dir, "missing.pem")), 1), "load TLS CA"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeConfig(t, tc.config)
			if cfg, err := LoadClient(path); err == nil || !strings.Contains(err.Error(), tc.want) || cfg.TLSRoots != nil || len(cfg.Targets) != 0 {
				t.Fatalf("expected rejected configuration: %v", err)
			}
		})
	}
}

func TestLoadTLSClientCertificate(t *testing.T) {
	pub, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, pub, private)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cert, key, invalid := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "invalid.pem")
	for path, data := range map[string][]byte{cert: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), key: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER}), invalid: []byte("invalid")} {
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := loadTLSClientCertificate(cert, key); err != nil || got == nil || len(got.Certificate) != 1 || !slices.Equal(got.Certificate[0], der) {
		t.Fatalf("valid mTLS pair rejected: %v", err)
	}
	missing := filepath.Join(dir, "missing.pem")
	for _, tc := range []struct{ name, cert, key, want string }{
		{"missing certificate", missing, key, "read mTLS client certificate"},
		{"missing key", cert, missing, "read mTLS client key"},
		{"invalid pair", cert, invalid, "invalid mTLS client certificate and key pair"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := loadTLSClientCertificate(tc.cert, tc.key); got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid mTLS pair: %v", err)
			}
		})
	}
}
