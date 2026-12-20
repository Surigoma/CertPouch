package dns

import (
	"bytes"
	"strings"
	"testing"
)

func TestStaticRecordsRejectInvalidValuesAndAliases(t *testing.T) {
	inv, err := NewInventory([]Record{{Name: "app.example.test", Type: "A", Value: "192.0.2.10"}})
	if err != nil {
		t.Fatal(err)
	}
	priority := uint16(10)
	for _, tc := range []struct {
		name, want string
		record     StaticRecord
	}{
		{"malformed zone", "invalid zone", StaticRecord{Zone: "invalid zone", Owner: "@", Type: "TXT", Value: "x"}},
		{"zone outside set", "outside the candidate set", StaticRecord{Zone: "other.test", Owner: "@", Type: "TXT", Value: "x"}},
		{"CNAME apex", "CNAME at the zone apex", StaticRecord{Owner: "@", Type: "CNAME", Value: "app.example.test"}},
		{"non-MX priority", "only MX accepts", StaticRecord{Owner: "@", Type: "TXT", Value: "x", Priority: &priority}},
		{"invalid A", "invalid A address", StaticRecord{Owner: "app.example.test", Type: "A", Value: "2001:db8::1"}},
		{"invalid target", "invalid target name", StaticRecord{Owner: "alias.example.test", Type: "CNAME", Value: "invalid name"}},
		{"missing MX priority", "MX requires a priority", StaticRecord{Owner: "@", Type: "MX", Value: "mail.example.test"}},
		{"TXT quote", "TXT requires", StaticRecord{Owner: "@", Type: "TXT", Value: `"invalid`}},
		{"unknown type", "unsupported static record type", StaticRecord{Owner: "@", Type: "SRV", Value: "x"}},
		{"multiple alias targets", "CNAME has multiple targets", StaticRecord{Owner: "alias.example.test", Type: "CNAME", Value: "other.example.test"}},
		{"alias and address", "CNAME conflicts with another record", StaticRecord{Owner: "app.example.test", Type: "CNAME", Value: "other.example.test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := ZoneOptions{Forward: "example.test", Primary: "ns.example.net", Mailbox: "hostmaster.example.test", Nameservers: []string{"ns.example.net"}, TTL: 300, Serial: 1, Refresh: 3600, Retry: 600, Expire: 604800, NegativeTTL: 300, StaticRecords: []StaticRecord{{Owner: "alias.example.test", Type: "CNAME", Value: "app.example.test"}, tc.record}}
			if zones, err := RenderZones(inv, opts); len(zones) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid static record accepted: %v", err)
			}
		})
	}
}

func TestStaticRecordsMergeWithInventory(t *testing.T) {
	inventory, err := NewInventory([]Record{{Name: "app.example.internal", Type: "A", Value: "192.0.2.10"}})
	if err != nil {
		t.Fatal(err)
	}
	const forward = "example.internal"
	priority := uint16(10)
	options := ZoneOptions{
		Forward: forward, Primary: "ns.example.internal", Mailbox: "hostmaster.example.internal",
		Nameservers: []string{"ns.example.internal"}, TTL: 300, Serial: 1, Refresh: 3600,
		Retry: 600, Expire: 604800, NegativeTTL: 300,
		StaticRecords: []StaticRecord{
			{Owner: "ns.example.internal.", Type: "A", Value: "192.0.2.53"},
			{Owner: "www.example.internal.", Type: "CNAME", Value: "app.example.internal."},
			{Owner: "_policy.example.internal.", Type: "TXT", Value: "status=ready; state=active"},
			{Owner: "@", Type: "MX", Priority: &priority, Value: "mail.example.net."},
			{Zone: "2.0.192.in-addr.arpa", Owner: "53.2.0.192.in-addr.arpa.", Type: "PTR", Value: "ns.example.internal."},
		},
	}
	zones, err := RenderZones(inventory, options)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"app.example.internal. IN A 192.0.2.10",
		"www.example.internal. IN CNAME app.example.internal.",
		"_policy.example.internal. IN TXT \"status=ready; state=active\"",
		"example.internal. IN MX 10 mail.example.net.",
	} {
		if !bytes.Contains(zones[1].Contents, []byte(line)) {
			t.Fatalf("expected forward record: %q", line)
		}
	}
	if !bytes.Contains(zones[0].Contents, []byte("53.2.0.192.in-addr.arpa. IN PTR ns.example.internal.")) {
		t.Fatal("expected static PTR")
	}
	baseline := options.StaticRecords
	for _, extra := range []StaticRecord{
		{Owner: "app.example.internal", Type: "CNAME", Value: "www.example.internal"},
		{Owner: "loop.example.internal", Type: "CNAME", Value: "loop.example.internal"},
		{Owner: "outside.example.net", Type: "TXT", Value: "invalid"},
		{Owner: "test.example.internal", Type: "TXT", Value: "injected\n@"},
		{Owner: "test.example.internal..", Type: "TXT", Value: "invalid"},
	} {
		options.StaticRecords = append(append([]StaticRecord(nil), baseline...), extra)
		if _, err := RenderZones(inventory, options); err == nil {
			t.Fatalf("accepted invalid static record: %+v", extra)
		}
	}
}
