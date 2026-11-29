package storage

import (
	"time"

	"github.com/Surigoma/CertPouch/internal/pki"
)

// PublicationStatus describes the public leaf of the current generation.
// It never reads private keys.
type PublicationStatus struct {
	Name        string     `json:"name"`
	Version     string     `json:"version,omitempty"`
	State       string     `json:"state"`
	NotBefore   *time.Time `json:"not_before,omitempty"`
	NotAfter    *time.Time `json:"not_after,omitempty"`
	Fingerprint string     `json:"fingerprint,omitempty"`
}

// InspectPublication reports valid, expiring, expired, not_yet_valid,
// invalid, missing, or unreadable for one published certificate name.
func InspectPublication(directory, name string, now time.Time, threshold time.Duration) PublicationStatus {
	version, body, err := ReadPublicLeaf(directory, name)
	item := PublicationStatus{Name: name, Version: version, State: "unreadable"}
	if err != nil {
		return item
	}
	if version == "" {
		item.State = "missing"
		return item
	}
	description, err := pki.DescribeLeaf(body)
	if err != nil {
		item.State = "invalid"
		return item
	}
	start, end := description.Leaf.NotBefore.UTC(), description.Leaf.NotAfter.UTC()
	item.NotBefore, item.NotAfter, item.Fingerprint = &start, &end, description.Fingerprint
	switch {
	case description.Leaf.IsCA || !start.Before(end):
		item.State = "invalid"
	case now.Before(start):
		item.State = "not_yet_valid"
	case !now.Before(end):
		item.State = "expired"
	case !end.After(now.Add(threshold)):
		item.State = "expiring"
	default:
		item.State = "valid"
	}
	return item
}
