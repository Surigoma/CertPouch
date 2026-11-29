package config

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"

	"github.com/Surigoma/CertPouch/internal/admin"
	"github.com/Surigoma/CertPouch/internal/dns"
)

// DefaultAdminListen keeps the admin view on loopback unless an operator
// chooses another address.
const DefaultAdminListen = "127.0.0.1:8444"

// adminDocument is the optional admin section of server.yaml. Setting any
// key enables the view, and auth must then be chosen explicitly.
type adminDocument struct {
	Listen        string   `yaml:"listen"`
	Auth          string   `yaml:"auth"`
	TokenHashFile string   `yaml:"token_hash_file"`
	AllowedIPs    []string `yaml:"allowed_ips"`
	ExpiresWithin string   `yaml:"expires_within"`
	TLS           struct {
		CertificateFile string `yaml:"certificate_file"`
		PrivateKeyFile  string `yaml:"private_key_file"`
	} `yaml:"tls"`
}

func (doc adminDocument) configured() bool {
	return doc.Listen != "" || doc.Auth != "" || doc.TokenHashFile != "" || doc.AllowedIPs != nil ||
		doc.ExpiresWithin != "" || doc.TLS.CertificateFile != "" || doc.TLS.PrivateKeyFile != ""
}

// Admin is the validated admin listener and the read-only view it serves.
type Admin struct {
	Listen         string
	TLSCertificate string
	TLSPrivateKey  string
	Access         admin.Access
	Source         admin.Source
}

func (doc serverDocument) admin(server Server) (*Admin, error) {
	input := doc.Admin
	if !input.configured() {
		return nil, nil
	}
	result := &Admin{Listen: input.Listen, TLSCertificate: server.TLSCertificate, TLSPrivateKey: server.TLSPrivateKey}
	result.Access.Auth = admin.AuthMode(input.Auth)
	if !result.Access.Auth.Valid() {
		return nil, fmt.Errorf("admin.auth must be none, token, or ip")
	}
	if result.Listen == "" {
		result.Listen = DefaultAdminListen
	}
	if err := distinctListeners(result.Listen, server.Listen); err != nil {
		return nil, err
	}
	switch {
	case result.Access.Auth != admin.AuthToken && input.TokenHashFile != "":
		return nil, fmt.Errorf("admin.token_hash_file requires admin.auth token")
	case result.Access.Auth != admin.AuthIP && input.AllowedIPs != nil:
		return nil, fmt.Errorf("admin.allowed_ips requires admin.auth ip")
	}
	if result.Access.Auth == admin.AuthToken {
		hash, err := readTokenHash(input.TokenHashFile)
		if err != nil {
			return nil, fmt.Errorf("admin.token_hash_file: %w", err)
		}
		result.Access.TokenHash = hash
	}
	if result.Access.Auth == admin.AuthIP {
		if len(input.AllowedIPs) == 0 {
			return nil, fmt.Errorf("admin.auth ip requires admin.allowed_ips")
		}
		for _, value := range input.AllowedIPs {
			prefix, err := parseAllowedIP(value)
			if err != nil {
				return nil, fmt.Errorf("admin.allowed_ips: %w", err)
			}
			result.Access.AllowedIPs = append(result.Access.AllowedIPs, prefix)
		}
	}
	if (input.TLS.CertificateFile == "") != (input.TLS.PrivateKeyFile == "") {
		return nil, fmt.Errorf("admin.tls requires both certificate_file and private_key_file")
	}
	if input.TLS.CertificateFile != "" {
		if !filepath.IsAbs(input.TLS.CertificateFile) || !filepath.IsAbs(input.TLS.PrivateKeyFile) {
			return nil, fmt.Errorf("admin.tls paths must be absolute")
		}
		if _, err := checkedFile(input.TLS.PrivateKeyFile, true); err != nil {
			return nil, fmt.Errorf("check admin.tls.private_key_file %s: %w", input.TLS.PrivateKeyFile, err)
		}
		result.TLSCertificate, result.TLSPrivateKey = input.TLS.CertificateFile, input.TLS.PrivateKeyFile
	}
	result.Source = admin.Source{
		CertificateDir: server.CertificateDir, ExpiresWithin: 30 * 24 * time.Hour,
		InventoryCertificates: server.InventoryCertificates,
	}
	if value := input.ExpiresWithin; value != "" {
		duration, err := time.ParseDuration(value)
		if err != nil || duration < 0 {
			return nil, fmt.Errorf("admin.expires_within must be a non-negative duration")
		}
		result.Source.ExpiresWithin = duration
	}
	if doc.Deployment != nil && doc.Deployment.ZoneDir != "" {
		if !filepath.IsAbs(doc.Deployment.ZoneDir) {
			return nil, fmt.Errorf("dns.nsd.zone_dir must be an absolute path")
		}
		result.Source.ZoneDir = doc.Deployment.ZoneDir
	}
	if !server.InventoryCertificates {
		for name := range server.Policies {
			result.Source.Targets = append(result.Source.Targets, name)
		}
		slices.Sort(result.Source.Targets)
	}
	if source := doc.DNSInventory; source != nil {
		inventory := *source
		result.Source.LoadInventory = func() (admin.InventorySnapshot, error) { return inventory.loadForView(time.Now) }
	}
	return result, nil
}

// distinctListeners rejects an admin address that would collide with the
// distribution listener, including a wildcard host on the same port.
func distinctListeners(adminListen, distributionListen string) error {
	host, port, err := net.SplitHostPort(adminListen)
	number, portErr := strconv.ParseUint(port, 10, 16)
	if err != nil || portErr != nil || number == 0 {
		return fmt.Errorf("admin.listen must contain a valid host and port")
	}
	otherHost, otherPort, err := net.SplitHostPort(distributionListen)
	if err != nil || port != otherPort {
		return nil
	}
	wildcard := func(value string) bool {
		addr, err := netip.ParseAddr(value)
		return value == "" || (err == nil && addr.IsUnspecified())
	}
	if host == otherHost || wildcard(host) || wildcard(otherHost) {
		return fmt.Errorf("admin.listen must differ from distribution.listen")
	}
	return nil
}

func parseAllowedIP(value string) (netip.Prefix, error) {
	prefix, err := netip.ParsePrefix(value)
	if err == nil {
		return prefix.Masked(), nil
	}
	addr, err := netip.ParseAddr(value)
	if err != nil || addr.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("invalid allowed IP or CIDR")
	}
	addr = addr.Unmap()
	return netip.PrefixFrom(addr, addr.BitLen()), nil
}

// loadForView reads the inventory for display. A stale cache is still shown
// and flagged; distribution keeps rejecting it on its own path.
func (doc inventoryDocument) loadForView(now func() time.Time) (admin.InventorySnapshot, error) {
	if doc.CacheFile == "" {
		inventory, err := doc.load()
		return admin.InventorySnapshot{Inventory: inventory}, err
	}
	if !filepath.IsAbs(doc.CacheFile) {
		return admin.InventorySnapshot{}, fmt.Errorf("inventory.cache_file must be an absolute path")
	}
	maxAge, err := doc.freshnessMaxAge()
	if err != nil {
		return admin.InventorySnapshot{}, err
	}
	_, recordErr := os.Lstat(doc.CacheFile + dns.CacheFreshnessSuffix)
	verify := maxAge != 0 || recordErr == nil
	raw, freshness, err := readInventoryCache(doc.CacheFile, 16<<20, now, maxAge, verify)
	stale := errors.Is(err, dns.ErrStaleCache)
	if err != nil && !stale {
		return admin.InventorySnapshot{}, err
	}
	inventory, err := dns.ReadLegacyCache(bytes.NewReader(raw), doc.FallbackPrefix, doc.Zone)
	return admin.InventorySnapshot{Inventory: inventory, FetchedAt: freshness.FetchedAt, Stale: stale}, err
}
