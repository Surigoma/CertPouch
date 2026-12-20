package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestApplyVerifiedRelease(t *testing.T) {
	if runtime.GOARCH != "amd64" && runtime.GOARCH != "arm64" {
		t.Skip("no release archive for this architecture")
	}
	const oldVersion, newVersion = "v0.2.1", "v0.10.0"
	build := t.TempDir()
	module := "module github.com/" + repository + "/cmd/certpouch\n"
	if err := os.WriteFile(filepath.Join(build, "go.mod"), []byte(module), 0600); err != nil {
		t.Fatal(err)
	}
	source := fmt.Sprintf("package main\nimport \"fmt\"\nfunc main() { fmt.Println(%q) }\n", newVersion)
	if err := os.WriteFile(filepath.Join(build, "main.go"), []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	command := exec.CommandContext(t.Context(), "go", "build", "-o", "certpouch", ".")
	command.Dir = build
	command.Env = append(os.Environ(), "CGO_ENABLED=0", "GOWORK=off")
	if out, err := command.CombinedOutput(); err != nil {
		t.Fatalf("build release fixture: %v\n%s", err, out)
	}
	body, err := os.ReadFile(filepath.Join(build, "certpouch"))
	if err != nil {
		t.Fatal(err)
	}
	name := "certpouch-linux-" + runtime.GOARCH
	var compressed bytes.Buffer
	gz := gzip.NewWriter(&compressed)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: name + "/certpouch", Mode: 0755, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	uninstaller := []byte("#!/bin/sh\n# release uninstaller\n")
	if err := tw.WriteHeader(&tar.Header{Name: name + "/uninstall.sh", Mode: 0755, Size: int64(len(uninstaller))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(uninstaller); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		label          string
		latest         string
		badDigest      bool
		locked         bool
		managed        bool
		tampered       bool
		update         bool
		badArchive     bool
		unsafePrevious bool
		unsafeBinary   bool
		unsafeParent   bool
		wrongVersion   bool
	}{
		{label: "update", latest: newVersion, update: true},
		{label: "managed update", latest: newVersion, managed: true, update: true},
		{label: "managed checksum failure", latest: newVersion, managed: true, badDigest: true},
		{label: "managed binary modified", latest: newVersion, managed: true, tampered: true},
		{label: "checksum failure", latest: newVersion, badDigest: true},
		{label: "concurrent update", latest: newVersion, locked: true},
		{label: "no downgrade", latest: "v0.1.0"},
		{label: "bad archive contents", latest: newVersion, badArchive: true},
		{label: "unsafe previous link", latest: newVersion, unsafePrevious: true},
		{label: "writable executable", latest: newVersion, unsafeBinary: true},
		{label: "writable executable directory", latest: newVersion, unsafeParent: true},
		{label: "wrong executable version", latest: "v0.11.0", wrongVersion: true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			folder := t.TempDir()
			if err := os.Chmod(folder, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, "certpouch")
			original := []byte("original binary")
			data := filepath.Join(folder, "share", "certpouch")
			manifest := filepath.Join(data, manifestName)
			oldManifest := ""
			if tc.managed {
				path = filepath.Join(folder, "bin", "certpouch")
				for _, dir := range []string{filepath.Dir(path), filepath.Dir(data), data} {
					if err := os.Mkdir(dir, 0700); err != nil {
						t.Fatal(err)
					}
				}
				recorded := sha256.Sum256(original)
				oldManifest = fmt.Sprintf("format=1\nbinary=%s\nsha256=%x\nuninstaller=%s\n",
					path, recorded, filepath.Join(data, "uninstall.sh"))
				if err := os.WriteFile(manifest, []byte(oldManifest), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(data, "uninstall.sh"), []byte("old uninstaller"), 0755); err != nil {
					t.Fatal(err)
				}
				if tc.tampered {
					original = []byte("locally modified binary")
				}
			}
			if err := os.WriteFile(path, original, 0700); err != nil {
				t.Fatal(err)
			}
			if tc.unsafeBinary {
				if err := os.Chmod(path, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafeParent {
				if err := os.Chmod(filepath.Dir(path), 0777); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafePrevious {
				if err := os.Symlink(path, path+".previous"); err != nil {
					t.Fatal(err)
				}
			}
			running, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.locked {
				guard, err := lockUpdate(path + ".update-lock")
				if err != nil {
					t.Fatal(err)
				}
				defer guard.Close()
			}
			payload := compressed.String()
			if tc.badArchive {
				payload = "invalid archive"
			}
			g := github{client: &http.Client{Transport: testTransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case latestURL:
					return testResponse(http.StatusOK, fmt.Sprintf(`{"tag_name":%q}`, tc.latest)), nil
				case downloadURL + tc.latest + "/SHA256SUMS":
					if !tc.update && !tc.badDigest && !tc.badArchive && !tc.unsafePrevious && !tc.wrongVersion {
						t.Fatal("download attempted when no update should be installed")
					}
					hash := sha256.Sum256([]byte(payload))
					if tc.badDigest {
						hash[0] ^= 0xff
					}
					return testResponse(http.StatusOK, fmt.Sprintf("%x  %s.tar.gz\n", hash, name)), nil
				case downloadURL + tc.latest + "/" + name + ".tar.gz":
					return testResponse(http.StatusOK, payload), nil
				default:
					t.Fatalf("unexpected request to %s", r.URL)
					return nil, nil
				}
			})}}
			if _, changed, err := g.apply(t.Context(), path, running, oldVersion); changed != tc.update ||
				(err != nil) != (tc.badDigest || tc.locked || tc.tampered || tc.badArchive || tc.unsafePrevious || tc.unsafeBinary || tc.unsafeParent || tc.wrongVersion) {
				t.Fatalf("update result = %t, %v", changed, err)
			}
			got, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.update {
				previous, err := os.ReadFile(path + ".previous")
				if err != nil || !bytes.Equal(got, body) || !bytes.Equal(previous, original) {
					t.Fatal("verified release or rollback binary is missing")
				}
			} else if !bytes.Equal(got, original) {
				t.Fatal("update modified the executable despite not installing a release")
			}
			if !tc.managed {
				return
			}
			recorded, err := os.ReadFile(manifest)
			if err != nil {
				t.Fatal(err)
			}
			script, err := os.ReadFile(filepath.Join(data, "uninstall.sh"))
			if err != nil {
				t.Fatal(err)
			}
			if tc.update {
				want := fmt.Sprintf("format=1\nbinary=%s\nsha256=%x\nuninstaller=%s\n",
					path, sha256.Sum256(body), filepath.Join(data, "uninstall.sh"))
				if string(recorded) != want || !bytes.Equal(script, uninstaller) {
					t.Fatalf("managed install metadata was not updated:\n%s", recorded)
				}
			} else if string(recorded) != oldManifest || string(script) != "old uninstaller" {
				t.Fatal("failed update modified managed install metadata")
			}
			if leftovers, _ := filepath.Glob(filepath.Join(data, ".certpouch-update-*")); len(leftovers) != 0 {
				t.Fatalf("staging directories were left behind: %v", leftovers)
			}
		})
	}
}

func TestExtractReleaseRejectsUnsafeMembers(t *testing.T) {
	const member = "release/certpouch"
	for _, tc := range []struct {
		name, want string
		headers    []tar.Header
		existing   bool
	}{
		{"missing", "no bounded executable", []tar.Header{{Name: "other", Typeflag: tar.TypeReg, Size: 1}}, false},
		{"symlink", "invalid executable member", []tar.Header{{Name: member, Typeflag: tar.TypeSymlink, Linkname: "../outside"}}, false},
		{"empty", "invalid executable member", []tar.Header{{Name: member, Typeflag: tar.TypeReg}}, false},
		{"duplicate", "invalid executable member", []tar.Header{{Name: member, Typeflag: tar.TypeReg, Size: 1}, {Name: member, Typeflag: tar.TypeReg, Size: 1}}, false},
		{"existing destination", "file exists", []tar.Header{{Name: member, Typeflag: tar.TypeReg, Size: 1}}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			tw := tar.NewWriter(gz)
			for _, h := range tc.headers {
				if err := tw.WriteHeader(&h); err != nil {
					t.Fatal(err)
				}
				if h.Size > 0 {
					if _, err := tw.Write(bytes.Repeat([]byte{'x'}, int(h.Size))); err != nil {
						t.Fatal(err)
					}
				}
			}
			if err := tw.Close(); err != nil {
				t.Fatal(err)
			}
			if err := gz.Close(); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(t.TempDir(), "binary")
			if tc.existing {
				if err := os.WriteFile(dest, []byte("original"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := extractExecutable(&buf, member, dest, 0700); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid archive accepted: %v", err)
			}
			if tc.existing {
				if got, err := os.ReadFile(dest); err != nil || string(got) != "original" {
					t.Fatalf("existing file overwritten: %q %v", got, err)
				}
			}
		})
	}
}

func TestManagedInstallRejectsMalformedManifest(t *testing.T) {
	for _, tc := range []struct {
		name, want                              string
		mutate                                  func(string, string) string
		unsafeDir, unsafeManifest, unsafeScript bool
	}{
		{name: "duplicate field", want: "invalid CertPouch install manifest", mutate: func(s, _ string) string { return s + "format=1\n" }},
		{name: "wrong binary", want: "invalid CertPouch install manifest", mutate: func(s, bin string) string { return strings.Replace(s, bin, bin+"-other", 1) }},
		{name: "writable data", want: "data directory", unsafeDir: true},
		{name: "writable manifest", want: "invalid CertPouch install manifest", unsafeManifest: true},
		{name: "unsafe uninstaller", want: "uninstaller path is unsafe", unsafeScript: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			binary := filepath.Join(dir, "certpouch")
			data := filepath.Join(dir, "data")
			if err := os.Mkdir(data, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(binary, []byte("original"), 0700); err != nil {
				t.Fatal(err)
			}
			script := filepath.Join(data, "uninstall.sh")
			manifest := filepath.Join(data, manifestName)
			body := fmt.Sprintf("format=1\nbinary=%s\nsha256=%x\nuninstaller=%s\n", binary, sha256.Sum256([]byte("original")), script)
			if tc.mutate != nil {
				body = tc.mutate(body, binary)
			}
			if err := os.WriteFile(manifest, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			if tc.unsafeDir {
				if err := os.Chmod(data, 0777); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafeManifest {
				if err := os.Chmod(manifest, 0666); err != nil {
					t.Fatal(err)
				}
			}
			if tc.unsafeScript {
				if err := os.Symlink(binary, script); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := loadManagedInstall(data, binary); got != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unsafe manifest accepted: %v", err)
			}
			if got, err := os.ReadFile(binary); err != nil || string(got) != "original" {
				t.Fatalf("binary changed: %q %v", got, err)
			}
		})
	}
}
