package dns

import (
	"bytes"
	"strings"
	"testing"
)

func TestRenderZonesRejectsInconsistentNamesAndSerials(t *testing.T) {
	inventory, err := NewInventory([]Record{{Name: "app.example.test", Type: "A", Value: "192.0.2.10"}})
	if err != nil {
		t.Fatal(err)
	}
	base := ZoneOptions{Forward: "example.test", Primary: "ns.example.net", Mailbox: "hostmaster.example.test", Nameservers: []string{"ns.example.net"}, TTL: 300, Serial: 10, Refresh: 3600, Retry: 600, Expire: 604800, NegativeTTL: 300}
	for _, tc := range []struct {
		name, want string
		alter      func(*ZoneOptions)
	}{
		{"reverse forward zone", "invalid forward zone", func(o *ZoneOptions) { o.Forward = "2.0.192.in-addr.arpa" }},
		{"invalid NS", "invalid nameserver", func(o *ZoneOptions) { o.Nameservers = []string{"invalid name"} }},
		{"primary omitted", "nameservers must include", func(o *ZoneOptions) { o.Nameservers = []string{"other.example.net"} }},
		{"reverse zone invalid label count", "invalid IPv4 reverse zone", func(o *ZoneOptions) { o.ReverseZones = []string{"192.in-addr.arpa"} }},
		{"reverse zone invalid IP", "invalid IPv4 reverse zone", func(o *ZoneOptions) { o.ReverseZones = []string{"999.0.192.in-addr.arpa"} }},
		{"in-zone NS without glue", "lacks an address record", func(o *ZoneOptions) { o.Primary = "ns.example.test"; o.Nameservers = []string{o.Primary} }},
		{"unrelated previous serial", "previous serial refers to a zone not generated", func(o *ZoneOptions) { o.PreviousSerials = map[string]uint32{"unrelated.test": 1} }},
		{"duplicate normalized previous serial", "duplicate previous serial", func(o *ZoneOptions) { o.PreviousSerials = map[string]uint32{"example.test": 1, "EXAMPLE.TEST.": 1} }},
		{"missing prior serial", "previous SOA serial required", func(o *ZoneOptions) { o.AdvanceSerial = true; o.PreviousSerials = map[string]uint32{"example.test": 1} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := base
			tc.alter(&opts)
			if zones, err := RenderZones(inventory, opts); len(zones) != 0 || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("invalid zone configuration accepted: %v", err)
			}
		})
	}
}

func TestRenderConfiguredReverseZones(t *testing.T) {
	inventory, err := NewInventory([]Record{{Name: "app.example.internal", Type: "A", Value: "192.0.2.10"}})
	if err != nil {
		t.Fatal(err)
	}
	options := ZoneOptions{
		Forward: "example.internal", Primary: "ns1.example.net", Mailbox: "hostmaster.example.internal",
		Nameservers: []string{"ns1.example.net"}, TTL: 300, Serial: 1,
		Refresh: 3600, Retry: 600, Expire: 604800, NegativeTTL: 300,
		ReverseZones: []string{"2.0.192.in-addr.arpa", "100.51.198.in-addr.arpa"},
	}
	zones, err := RenderZones(inventory, options)
	if err != nil || len(zones) != 3 {
		t.Fatalf("expected forward and both configured reverse zones: %v, %v", zones, err)
	}
	if zones[0].Name != "100.51.198.in-addr.arpa" || bytes.Contains(zones[0].Contents, []byte(" IN PTR ")) {
		t.Fatal("configured empty reverse zone was not retained")
	}
	options.AllowEmptyInventory = true
	zones, err = RenderZones(Inventory{}, options)
	if err != nil || len(zones) != 3 {
		t.Fatalf("last host deletion did not retain all configured zones: %v, %v", zones, err)
	}
	options.ReverseZones = options.ReverseZones[1:]
	if _, err := RenderZones(inventory, options); err == nil {
		t.Fatal("accepted inventory outside the configured reverse zones")
	}
}

func TestRenderZones(t *testing.T) {
	inventory, err := NewInventory([]Record{
		{Name: "app.example.internal", Type: "A", Value: "192.0.2.10"},
		{Name: "app.example.internal", Type: "A", Value: "192.0.2.10"},
		{Name: "app.example.internal", Type: "AAAA", Value: "2001:db8::10"},
		{Name: "app.pvt.example.internal", Type: "A", Value: "192.0.2.10"},
	})
	if err != nil {
		t.Fatal(err)
	}
	options := ZoneOptions{
		Forward: "example.internal", Primary: "ns1.example.net", Mailbox: "hostmaster.example.internal",
		Nameservers: []string{"ns1.example.net"}, TTL: 300, Serial: 4294967295,
		Refresh: 3600, Retry: 600, Expire: 604800, NegativeTTL: 300,
	}
	zones, err := RenderZones(inventory, options)
	if err != nil || len(zones) != 2 {
		t.Fatalf("expected forward and reverse zones: %d, %v", len(zones), err)
	}
	if zones[0].Name != "2.0.192.in-addr.arpa" ||
		bytes.Count(zones[0].Contents, []byte("10.2.0.192.in-addr.arpa. IN PTR ")) != 2 ||
		zones[1].Name != "example.internal" ||
		bytes.Count(zones[1].Contents, []byte("app.example.internal. IN A 192.0.2.10")) != 1 ||
		!bytes.Contains(zones[1].Contents, []byte("app.example.internal. IN AAAA 2001:db8::10")) ||
		!bytes.Contains(zones[1].Contents, []byte("4294967295 3600 600 604800 300")) {
		t.Fatalf("invalid zone files:\n%s\n%s", zones[0].Contents, zones[1].Contents)
	}
	if _, err := RenderZones(Inventory{}, options); err == nil {
		t.Fatal("empty inventory accepted")
	}
	options.AdvanceSerial = true
	options.PreviousSerials = map[string]uint32{"example.internal": 4294967295, "2.0.192.in-addr.arpa": 41}
	zones, err = RenderZones(inventory, options)
	if err != nil || !bytes.Contains(zones[0].Contents, []byte("( 42 ")) || !bytes.Contains(zones[1].Contents, []byte("( 0 ")) {
		t.Fatalf("previous serials were not advanced correctly: %v, %v", zones, err)
	}
	options.AdvanceSerial = false
	if _, err := RenderZones(inventory, options); err == nil {
		t.Fatal("equal or older serial was accepted")
	}
	if newerSerial(1<<31, 0) || newerSerial(0, 1<<31) || !newerSerial(0, 4294967295) {
		t.Fatal("invalid RFC 1982 serial comparison")
	}
	options.Forward = "other.example.internal"
	if _, err := RenderZones(inventory, options); err == nil {
		t.Fatal("out-of-zone inventory accepted")
	}
}
