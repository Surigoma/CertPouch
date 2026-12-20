package storage

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Surigoma/CertPouch/internal/distribution"
	"github.com/Surigoma/CertPouch/internal/pki"
)

func TestLoadRejectsInvalidGenerationArtifacts(t *testing.T) {
	const name = "web.example.test"
	version := strings.Repeat("a", 32)
	for _, tc := range []struct {
		name, want string
		mutate     func(*testing.T, string, string)
	}{
		{"missing leaf", "read certificate.pem", func(t *testing.T, _, gen string) {
			if err := os.Remove(filepath.Join(gen, "certificate.pem")); err != nil {
				t.Fatal(err)
			}
		}},
		{"oversized chain", "size limit", func(t *testing.T, _, gen string) {
			if err := os.WriteFile(filepath.Join(gen, "chain.pem"), bytes.Repeat([]byte{'x'}, distribution.MaxDownloadBytes), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"generation missing", "regular directories", func(t *testing.T, _, gen string) {
			if err := os.Rename(gen, gen+"-moved"); err != nil {
				t.Fatal(err)
			}
		}},
		{"regular current file", "read current link", func(t *testing.T, root, _ string) {
			p := filepath.Join(root, name, "current")
			if err := os.Remove(p); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("invalid"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			if err := os.Chmod(root, 0700); err != nil {
				t.Fatal(err)
			}
			gen := filepath.Join(root, name, "versions", version)
			if err := os.MkdirAll(gen, 0700); err != nil {
				t.Fatal(err)
			}
			for file, data := range map[string]string{"certificate.pem": "leaf", "chain.pem": "", "private-key.pem": "key"} {
				if err := os.WriteFile(filepath.Join(gen, file), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(filepath.Join("versions", version), filepath.Join(root, name, "current")); err != nil {
				if os.IsPermission(err) {
					t.Skip("symlinks unavailable")
				}
				t.Fatal(err)
			}
			tc.mutate(t, root, gen)
			if got, err := Load(root, map[string]pki.Policy{name: {}}); err == nil || len(got) != 0 || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid generation returned: %v %v", len(got), err)
			}
		})
	}
}

func TestReadPublicationFilesRejectsMissingOrOversizedArtifacts(t *testing.T) {
	dir := t.TempDir()
	leaf, key := filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem")
	for path, data := range map[string]string{leaf: "leaf", key: "key"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := ReadPublicationFiles(leaf, "", key); err != nil || string(got.CertificatePEM) != "leaf" || string(got.PrivateKeyPEM) != "key" || len(got.ChainPEM) != 0 {
		t.Fatalf("read root-signed artifacts: %v", err)
	}
	for _, tc := range []struct{ name, leaf, chain, key, want string }{
		{"missing key path", leaf, "", "", "paths are required"},
		{"missing chain", leaf, filepath.Join(dir, "missing"), key, "read publication artifact"},
		{"missing directory", filepath.Join(dir, "missing", "cert.pem"), "", key, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got, err := ReadPublicationFiles(tc.leaf, tc.chain, tc.key); err == nil || !strings.Contains(err.Error(), tc.want) || len(got.PrivateKeyPEM)+len(got.CertificatePEM)+len(got.ChainPEM) != 0 {
				t.Fatalf("read failure returned artifacts: %v", err)
			}
		})
	}
	if got, err := Load("relative", nil); err == nil || len(got) != 0 || !strings.Contains(err.Error(), "absolute") {
		t.Fatalf("relative store: %v", err)
	}
	if got, err := Load(filepath.Join(dir, "absent"), nil); err == nil || len(got) != 0 || !strings.Contains(err.Error(), "inspect certificate directory") {
		t.Fatalf("missing store: %v", err)
	}
	if version, got, err := ReadPublicLeaf(dir, "../outside"); err == nil || version != "" || len(got) != 0 {
		t.Fatalf("invalid certificate name: %v", err)
	}
	if _, _, present, err := LoadDeployment(leaf); err == nil || present || !strings.Contains(err.Error(), "invalid deployment destination") {
		t.Fatalf("regular deployment file: %v", err)
	}
}

func TestLoadCurrent(t *testing.T) {
	root := t.TempDir()
	if err := os.Chmod(root, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "web.example.internal"
	version := strings.Repeat("a", 32)
	generation := filepath.Join(root, name, "versions", version)
	if err := os.MkdirAll(generation, 0700); err != nil {
		t.Fatal(err)
	}
	for file, contents := range map[string]string{
		"certificate.pem": "certificate", "chain.pem": "", "private-key.pem": "key",
	} {
		if err := os.WriteFile(filepath.Join(generation, file), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	policies := map[string]pki.Policy{name: {}}
	if got, err := Load(root, policies); err != nil || len(got) != 0 {
		t.Fatalf("unpublished certificate: len=%d err=%v", len(got), err)
	}
	if _, err := Load(root, map[string]pki.Policy{"../outside": {}}); err == nil {
		t.Fatal("accepted a certificate name outside the catalog")
	}
	current := filepath.Join(root, name, "current")
	if err := os.Symlink(filepath.Join("versions", version), current); err != nil {
		if os.IsPermission(err) {
			t.Skipf("creating symlinks requires additional privileges: %v", err)
		}
		t.Fatal(err)
	}
	got, err := Load(root, policies)
	if err != nil || len(got) != 1 {
		t.Fatalf("published certificate: len=%d err=%v", len(got), err)
	}
	if got[0].Name != name || got[0].Version != version || !got[0].Current ||
		string(got[0].Bundle.PrivateKeyPEM) != "key" {
		t.Fatal("did not read the named generation")
	}
	if err := os.Remove(current); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(generation, current); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(root, policies); err == nil {
		t.Fatal("accepted an absolute current link")
	}
}
