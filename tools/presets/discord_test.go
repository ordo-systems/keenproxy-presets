package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestDiscordCatalogExport(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("data", filepath.Base(discordSnapshotPath)))
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := parseDiscordSnapshot(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := loadCatalog("compatibility.json")
	if err != nil {
		t.Fatal(err)
	}
	managed := map[string]preset{}
	if err := includeDiscordPrefixes(legacy, managed, snapshot); err != nil {
		t.Fatal(err)
	}
	out, err := assembleCatalog(legacy, managed, nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := marshalCatalog(out)
	if err != nil {
		t.Fatal(err)
	}
	var exported []preset
	if err := json.Unmarshal(encoded, &exported); err != nil {
		t.Fatal(err)
	}

	expected := map[string]bool{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n")[2:] {
		for _, ip := range strings.Fields(line)[1:] {
			expected[ip+"/32"] = true
		}
	}
	if len(exported) != len(legacy) || len(expected) == 0 {
		t.Fatal("unexpected catalog size or empty snapshot")
	}
	for i, p := range exported {
		original := legacy[i]
		if original.ID == "discord" {
			if len(p.Prefixes) != len(expected) || !slices.IsSorted(p.Prefixes) {
				t.Fatalf("Discord prefixes: got %d entries, want %d sorted entries", len(p.Prefixes), len(expected))
			}
			for _, prefix := range p.Prefixes {
				if !expected[prefix] {
					t.Fatalf("unexpected or duplicate prefix %q", prefix)
				}
				delete(expected, prefix)
			}
			p.Prefixes = original.Prefixes
		}
		if !reflect.DeepEqual(p, original) {
			t.Fatalf("preset %q did not preserve compatibility metadata and rules", original.ID)
		}
	}
}

func discordFixture() *discordSnapshot {
	s := &discordSnapshot{observedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	for i := range s.rows {
		s.rows[i] = []netip.Addr{
			netip.AddrFrom4([4]byte{11, 0, 0, byte(i + 1)}),
			netip.AddrFrom4([4]byte{11, 0, 1, byte(i + 1)}),
		}
	}
	return s
}

func TestDiscordSnapshotAcceptsCRLF(t *testing.T) {
	want := discordFixture().marshal()
	s, err := parseDiscordSnapshot(strings.ReplaceAll(want, "\n", "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.marshal(); got != want {
		t.Fatal("CRLF checkout changed the snapshot")
	}
}

func TestDiscordSnapshotRejectsMalformed(t *testing.T) {
	s := discordFixture().marshal()
	for name, candidate := range map[string]string{
		"empty":           "",
		"missing row":     strings.Replace(s, "finland14000.discord.gg 11.0.0.1 11.0.1.1\n", "", 1),
		"duplicate host":  strings.Replace(s, "finland14000.discord.gg", "finland14001.discord.gg", 1),
		"undeclared host": strings.Replace(s, "finland14000.discord.gg", "finland13999.discord.gg", 1),
		"empty addresses": strings.Replace(s, "11.0.0.1 11.0.1.1\n", "\n", 1),
		"bad provenance":  strings.Replace(s, discordResolverLine, "# resolver: unknown", 1),
		"bad timestamp":   strings.Replace(s, "2026-01-01T00:00:00Z", "today", 1),
		"malformed IP":    strings.Replace(s, "11.0.0.1 ", "11.0.0.1/24 ", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseDiscordSnapshot(candidate); err == nil {
				t.Fatal("accepted malformed snapshot")
			}
		})
	}
}

func TestDiscordPublicIPv4(t *testing.T) {
	if !publicDiscordIPv4(netip.MustParseAddr("35.217.20.191")) {
		t.Fatal("rejected public IPv4")
	}
	for _, ip := range []string{"0.1.2.3", "10.1.2.3", "100.64.0.1", "127.0.0.1", "169.254.1.2", "192.0.2.1", "198.18.1.2", "224.0.0.1", "240.0.0.1", "::ffff:35.217.20.191", "2001:4860::1"} {
		if publicDiscordIPv4(netip.MustParseAddr(ip)) {
			t.Errorf("accepted %s", ip)
		}
	}
}

func TestDiscordDNSAnswer(t *testing.T) {
	const good = `{"Status":0,"TC":false,"Question":[{"name":"finland14000.discord.gg.","type":1}],"Answer":[{"name":"finland14000.discord.gg.","type":1,"data":"11.0.0.1"}]}`
	for _, reply := range []string{good, strings.ReplaceAll(good, "finland14000.discord.gg.", "Finland14000.Discord.GG.")} {
		if got, err := parseDiscordA(discordHost(0), []byte(reply)); err != nil || !slices.Equal(got, []netip.Addr{netip.MustParseAddr("11.0.0.1")}) {
			t.Fatalf("direct A answer: got %v, %v", got, err)
		}
	}
	for name, reply := range map[string]string{
		"malformed":       `{"Status":0`,
		"missing flag":    strings.Replace(good, `"TC":false,`, "", 1),
		"NXDOMAIN":        strings.Replace(good, `"Status":0`, `"Status":3`, 1),
		"truncated":       strings.Replace(good, `"TC":false`, `"TC":true`, 1),
		"wrong question":  strings.Replace(good, "finland14000.discord.gg.", "wrong.example.", 1),
		"no direct IP":    `{"Status":0,"TC":false,"Question":[{"name":"finland14000.discord.gg.","type":1}]}`,
		"unrelated owner": strings.Replace(good, `"Answer":[{"name":"finland14000.discord.gg."`, `"Answer":[{"name":"other.example."`, 1),
		"alias answer":    strings.Replace(good, `"type":1,"data"`, `"type":5,"data"`, 1),
		"bad IP":          strings.Replace(good, "11.0.0.1", "11.0.0.256", 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseDiscordA(discordHost(0), []byte(reply)); err == nil {
				t.Fatal("accepted invalid DNS result")
			}
		})
	}
}

func TestDiscordRefresh(t *testing.T) {
	seed := discordFixture()
	previous := seed.marshal()
	known := make(map[string]int, discordHostCount)
	for i := range seed.rows {
		known[discordHost(i)] = i
	}
	for _, tc := range []struct {
		name    string
		wantErr string
	}{
		{"timeout", "timeout"},
		{"missing", "no A records"},
		{"unroutable", "non-public IPv4"},
		{"collapse", "distinct addresses"},
		{"shrink", "more than 10%"},
		{"unchanged", ""},
		{"changed", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "discord.snapshot")
			writeFile(t, path, previous)
			replacement := netip.MustParseAddr("11.0.0.2") // Also belongs to the next hostname.
			err := refreshDiscordSnapshot(t.Context(), path, func(_ context.Context, hostname string) ([]netip.Addr, error) {
				i, ok := known[hostname]
				if !ok {
					return nil, errors.New("queried undeclared hostname")
				}
				a, b := seed.rows[i][0], seed.rows[i][1]
				switch {
				case tc.name == "timeout" && i == 0:
					return nil, errors.New("timeout")
				case tc.name == "missing" && i == 0:
					return nil, nil
				case tc.name == "unroutable" && i == 0:
					return []netip.Addr{a, netip.MustParseAddr("192.168.1.1")}, nil
				case tc.name == "collapse":
					return []netip.Addr{replacement}, nil
				case tc.name == "shrink":
					return []netip.Addr{a}, nil
				case tc.name == "changed" && i == 0:
					a = replacement
				}
				return []netip.Addr{b, a, b}, nil
			})
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("refresh error = %v, want %q", err, tc.wantErr)
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if tc.name != "changed" {
				if string(raw) != previous {
					t.Fatal("last good snapshot changed")
				}
				return
			}
			after, err := parseDiscordSnapshot(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			if after.observedAt.Equal(seed.observedAt) || !slices.Equal(after.rows[0], []netip.Addr{replacement, seed.rows[0][1]}) {
				t.Fatalf("changed snapshot did not record the new address and timestamp: %s %v", after.observedAt, after.rows[0])
			}
			managed := map[string]preset{}
			if err := includeDiscordPrefixes([]preset{{ID: "discord"}}, managed, after); err != nil {
				t.Fatal(err)
			}
			prefixes := managed["discord"].Prefixes
			for _, prefix := range []string{"11.0.0.2/32", "11.0.0.3/32"} {
				if !slices.Contains(prefixes, prefix) {
					t.Errorf("missing exact prefix %s", prefix)
				}
			}
			if len(prefixes) != 2*discordHostCount-1 || slices.Contains(prefixes, "11.0.0.1/32") {
				t.Errorf("duplicate or stale addresses in %d exported prefixes", len(prefixes))
			}
		})
	}
}
