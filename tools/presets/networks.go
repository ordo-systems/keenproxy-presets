package main

import (
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Network snapshots contain routing facts. The source URL is attribution only.
type networkSnapshot struct {
	URL     string `yaml:"url"`
	Checked string `yaml:"checked"`
	SHA256  string `yaml:"sha256"`
}

// applyNetwork attaches a single pinned source without changing the preset's domains.
func applyNetwork(root string, catalog []preset, spec presetSpec) error {
	i := slices.IndexFunc(catalog, func(p preset) bool { return p.ID == spec.ID })
	if i < 0 || len(catalog[i].Prefixes) != 0 {
		return fmt.Errorf("expected an existing preset without prefixes")
	}
	n := spec.Network
	u, err := url.Parse(n.URL)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("invalid network source URL")
	}
	if _, err := time.Parse(time.DateOnly, n.Checked); err != nil || filepath.Base(spec.ID) != spec.ID {
		return fmt.Errorf("invalid network snapshot metadata")
	}
	raw, err := os.ReadFile(filepath.Join(root, "tools/presets/data", spec.ID+".cidr"))
	if err != nil {
		return err
	}
	if hashBytes(raw) != n.SHA256 {
		return fmt.Errorf("network snapshot SHA-256 mismatch")
	}
	var networks []netip.Prefix
	for _, line := range strings.Split(strings.TrimSuffix(string(raw), "\n"), "\n") {
		p, err := netip.ParsePrefix(line)
		if err != nil || p.Masked().String() != line || !publicNetwork(p) {
			return fmt.Errorf("invalid public CIDR %q", line)
		}
		for _, other := range networks {
			if p.Overlaps(other) {
				return fmt.Errorf("overlapping prefixes %s and %s", p, other)
			}
		}
		networks = append(networks, p)
	}
	slices.SortFunc(networks, func(a, b netip.Prefix) int { return a.Addr().Compare(b.Addr()) })
	for _, p := range networks {
		catalog[i].Prefixes = append(catalog[i].Prefixes, p.String())
	}
	return nil
}

// Globally reachable exceptions within the IETF protocol block (2001::/23).
// https://www.iana.org/assignments/iana-ipv6-special-registry/
var publicIETFNetworks = []netip.Prefix{
	netip.MustParsePrefix("2001:1::1/128"),
	netip.MustParsePrefix("2001:1::2/128"),
	netip.MustParsePrefix("2001:1::3/128"),
	netip.MustParsePrefix("2001:3::/32"),
	netip.MustParsePrefix("2001:4:112::/48"),
	netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2001:30::/28"),
}

// Require review before broadening the supported scope beyond /16 or /32.
func publicNetwork(p netip.Prefix) bool {
	if p.Addr().Is4() {
		return p.Bits() >= 16 && p.Addr().IsGlobalUnicast() && !p.Addr().IsPrivate() &&
			!slices.ContainsFunc(discordSpecialIPv4[:], p.Overlaps)
	}
	if p.Bits() < 32 || !netip.MustParsePrefix("2000::/3").Contains(p.Addr()) {
		return false
	}
	if p.Overlaps(netip.MustParsePrefix("2001::/23")) {
		return slices.ContainsFunc(publicIETFNetworks, func(allowed netip.Prefix) bool {
			return p.Bits() >= allowed.Bits() && allowed.Contains(p.Addr())
		})
	}
	// Documentation ranges and 6to4, whose global reachability is not guaranteed.
	return !p.Overlaps(netip.MustParsePrefix("2001:db8::/32")) &&
		!p.Overlaps(netip.MustParsePrefix("3fff::/20")) &&
		!p.Overlaps(netip.MustParsePrefix("2002::/16"))
}
