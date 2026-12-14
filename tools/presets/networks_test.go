package main

import (
	"net/netip"
	"path/filepath"
	"slices"
	"testing"
)

func TestIPv6SpecialPurposeScope(t *testing.T) {
	for _, raw := range []string{
		"2001:2::/48", "2001:2::1/128", "2001:2::/32", "2001:1::/126",
		"2001:1::2/127", // Two distinct public anycast assignments, not one network.
		"2001:4::/32", "2001:10::/32", "2001::/32", "2002:c000:201::/48", "3fff:1::/48",
	} {
		if publicNetwork(netip.MustParsePrefix(raw)) {
			t.Errorf("accepted special-purpose range %s", raw)
		}
	}
	for _, raw := range []string{
		"2001:1::1/128", "2001:1::2/128", "2001:1::3/128", "2001:3::/32",
		"2001:4:112::/48", "2001:20::/32", "2001:3f::/32", "2001:200::/32", "2620:4f:8000::/48",
	} {
		if !publicNetwork(netip.MustParsePrefix(raw)) {
			t.Errorf("rejected public assignment %s", raw)
		}
	}
}

func TestNetworkSnapshot(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tools/presets/data/example.cidr")
	const raw = "2001:4860::/32\n8.8.8.0/24\n"
	writeFile(t, path, raw)
	source := &networkSnapshot{URL: "https://example.org/cidr.txt", Checked: "2026-12-14", SHA256: hashBytes([]byte(raw))}
	spec := presetSpec{ID: "example", Network: source}
	catalog := []preset{{ID: "example", Domains: []string{"example.org"}}}
	if err := applyNetwork(root, catalog, spec); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(catalog[0].Prefixes, []string{"8.8.8.0/24", "2001:4860::/32"}) {
		t.Fatal(catalog)
	}
	if err := applyNetwork(root, catalog, spec); err == nil {
		t.Fatal("accepted a second source of prefixes")
	}
	if err := applyNetwork(root, nil, spec); err == nil {
		t.Fatal("accepted missing catalog entry")
	}
	for _, invalid := range []string{
		"", "0.0.0.0/0", "10.0.0.0/16", "192.0.0.0/16", "2001:db8::/32", "::/0",
		"8.8.8.1/24", "8.8.8.0/24\n8.8.8.0/25", "8.8.8.0/24\n8.8.8.0/24", "invalid",
	} {
		writeFile(t, path, invalid)
		source.SHA256 = hashBytes([]byte(invalid))
		if err := applyNetwork(root, []preset{{ID: spec.ID}}, spec); err == nil {
			t.Errorf("accepted %q", invalid)
		}
	}
	writeFile(t, path, raw)
	if err := applyNetwork(root, []preset{{ID: spec.ID}}, spec); err == nil {
		t.Fatal("accepted changed snapshot without a new digest")
	}
}
