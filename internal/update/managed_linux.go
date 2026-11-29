package update

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const manifestName = "install-manifest"

// managedInstall is an installation recorded by scripts/install.sh. Updating it
// keeps the manifest hash and the bundled uninstaller in step with the binary.
type managedInstall struct {
	data        string
	uninstaller string
	staging     string
	staged      string
}

func loadManagedInstall(data, binary string) (*managedInstall, error) {
	invalid := fmt.Errorf("invalid CertPouch install manifest: %s", filepath.Join(data, manifestName))
	dir, err := os.Lstat(data)
	if err != nil || !dir.IsDir() || !ownedAndProtected(dir) {
		return nil, fmt.Errorf("the install data directory must be owned by the update user and protected from other writers")
	}
	manifest := filepath.Join(data, manifestName)
	info, err := os.Lstat(manifest)
	if err != nil || !info.Mode().IsRegular() || !ownedAndProtected(info) || info.Size() > maxMetadataBytes {
		return nil, invalid
	}
	body, err := os.ReadFile(manifest)
	if err != nil {
		return nil, err
	}
	fields := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(body), "\n"), "\n") {
		key, value, ok := strings.Cut(line, "=")
		if _, seen := fields[key]; !ok || seen {
			return nil, invalid
		}
		fields[key] = value
	}
	m := &managedInstall{data: data, uninstaller: filepath.Join(data, "uninstall.sh")}
	if len(fields) != 4 || fields["format"] != "1" || fields["binary"] != binary ||
		fields["uninstaller"] != m.uninstaller || !validDigest(fields["sha256"]) {
		return nil, invalid
	}
	actual, err := fileDigest(binary)
	if err != nil {
		return nil, err
	}
	if actual != fields["sha256"] {
		return nil, fmt.Errorf("installed executable does not match the install manifest; reinstall with install.sh")
	}
	if info, err := os.Lstat(m.uninstaller); err == nil && (!info.Mode().IsRegular() || !ownedAndProtected(info)) {
		return nil, fmt.Errorf("installed uninstaller path is unsafe")
	} else if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	return m, nil
}

func validDigest(value string) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(decoded) == sha256.Size && strings.ToLower(value) == value
}

func fileDigest(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// stageUninstaller extracts the release uninstaller next to its destination.
func (m *managedInstall) stageUninstaller(archive *os.File, member string) error {
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(m.data, ".certpouch-update-")
	if err != nil {
		return err
	}
	m.staging = staging
	staged := filepath.Join(staging, "uninstall.sh")
	if err := extractExecutable(archive, member, staged, 0755); err != nil {
		return fmt.Errorf("extract release uninstaller: %w", err)
	}
	m.staged = staged
	return nil
}

func (m *managedInstall) cleanup() {
	if m.staging != "" {
		os.RemoveAll(m.staging)
	}
}

func (m *managedInstall) installUninstaller() error {
	if err := os.Rename(m.staged, m.uninstaller); err != nil {
		return err
	}
	return syncDir(m.data)
}

// recordExecutable atomically rewrites the manifest for the switched binary.
func (m *managedInstall) recordExecutable(binary string) error {
	digest, err := fileDigest(binary)
	if err != nil {
		return err
	}
	content := fmt.Sprintf("format=1\nbinary=%s\nsha256=%s\nuninstaller=%s\n", binary, digest, m.uninstaller)
	temp := filepath.Join(m.staging, manifestName)
	file, err := os.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
	if err != nil {
		return err
	}
	_, err = file.WriteString(content)
	if err == nil {
		err = file.Chmod(0644)
	}
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return fmt.Errorf("write install manifest: %w", err)
	}
	if err := os.Rename(temp, filepath.Join(m.data, manifestName)); err != nil {
		return fmt.Errorf("write install manifest: %w", err)
	}
	return syncDir(m.data)
}

func syncDir(path string) error {
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}
