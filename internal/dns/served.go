package dns

import (
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ServedSnapshot is the address view of the managed snapshot that `current`
// references. It is what NSD was last confirmed to serve by `dns apply`.
type ServedSnapshot struct {
	Generation  string
	ActivatedAt time.Time
	addresses   map[string][]netip.Addr
}

// Addresses returns the A and AAAA values for one absolute owner name.
func (snapshot ServedSnapshot) Addresses(name string) []netip.Addr {
	return snapshot.addresses[strings.ToLower(strings.TrimSuffix(name, "."))]
}

// ReadServedSnapshot reads the address records of the active managed snapshot.
// It only reads files and never contacts NSD.
func ReadServedSnapshot(directory string) (ServedSnapshot, error) {
	zones, err := readManagedSnapshot(directory)
	if err != nil {
		return ServedSnapshot{}, err
	}
	link := filepath.Join(directory, "current")
	target, err := os.Readlink(link)
	if err != nil {
		return ServedSnapshot{}, err
	}
	info, err := os.Lstat(link)
	if err != nil {
		return ServedSnapshot{}, err
	}
	snapshot := ServedSnapshot{Generation: target, ActivatedAt: info.ModTime().UTC(), addresses: make(map[string][]netip.Addr)}
	for _, zone := range zones {
		for line := range strings.SplitSeq(string(zone.body[zone.end:]), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 4 || fields[1] != "IN" || (fields[2] != "A" && fields[2] != "AAAA") {
				continue
			}
			owner, ok := hostname(fields[0])
			if !ok || !strings.HasSuffix(fields[0], ".") {
				// Static records may use owners that inventory names cannot.
				continue
			}
			addr, err := netip.ParseAddr(fields[3])
			if err != nil {
				return ServedSnapshot{}, fmt.Errorf("zone %s has an invalid address record", zone.name)
			}
			snapshot.addresses[owner] = append(snapshot.addresses[owner], addr)
		}
	}
	for name, addresses := range snapshot.addresses {
		slices.SortFunc(addresses, netip.Addr.Compare)
		snapshot.addresses[name] = slices.Compact(addresses)
	}
	return snapshot, nil
}
