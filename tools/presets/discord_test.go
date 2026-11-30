package main

import (
	"bytes"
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
	root := filepath.Join("..", "..")
	prefixes, note, err := loadDiscordPrefixes(root)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := loadCatalog("compatibility.json")
	if err != nil {
		t.Fatal(err)
	}
	managed := map[string]preset{}
	if err := includeDiscordPrefixes(legacy, managed, prefixes); err != nil {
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
	regional, err := filepath.Glob(filepath.Join(root, discordRegionalDir, "*.txt"))
	if err != nil || len(regional) == 0 {
		t.Fatalf("expected checked-in regional snapshots: %v", err)
	}
	for _, path := range append([]string{filepath.Join(root, discordSnapshotPath)}, regional...) {
		rel, err := filepath.Rel(root, path)
		if err != nil || !strings.Contains(note, "`"+filepath.ToSlash(rel)+"`") {
			t.Fatalf("missing source note for %s: %v", path, err)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n")[2:] {
			for _, ip := range strings.Fields(line)[1:] {
				expected[ip+"/32"] = true
			}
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
	s := &discordSnapshot{
		observedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		rows:       make([]discordRow, discordHostCount),
	}
	for i := range s.rows {
		s.rows[i] = discordRow{
			host: discordHost(i),
			addrs: []netip.Addr{
				netip.AddrFrom4([4]byte{11, 0, 0, byte(i + 1)}),
				netip.AddrFrom4([4]byte{11, 0, 1, byte(i + 1)}),
			},
		}
	}
	return s
}

func TestDiscordSnapshotAcceptsCRLF(t *testing.T) {
	want := discordFixture().marshal()
	s, err := parseDiscordSnapshot(discordFinland, strings.ReplaceAll(want, "\n", "\r\n"))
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
			if _, err := parseDiscordSnapshot(discordFinland, candidate); err == nil {
				t.Fatal("accepted malformed snapshot")
			}
		})
	}
}

const discordTestHeader = discordResolverLine + "\n" + discordObservedKey + "2026-01-01T00:00:00Z\n"

func TestDiscordRegionalCatalog(t *testing.T) {
	root := t.TempDir()
	writeFile(t, filepath.Join(root, discordSnapshotPath), discordFixture().marshal())
	dir := filepath.Join(root, discordRegionalDir)
	writeFile(t, filepath.Join(dir, "us-south.txt"), discordTestHeader+"us-south6.discord.gg 11.2.0.1\n")
	writeFile(t, filepath.Join(dir, "stage-scale.txt"), discordTestHeader+
		"stage-scale10.discord.gg 11.0.0.2 11.0.0.10\nstage-scale2.discord.gg 11.2.0.1\n")
	writeFile(t, filepath.Join(dir, "nested", "ignored.txt"), "not a source")

	prefixes, _, err := loadDiscordPrefixes(root)
	if err != nil {
		t.Fatal(err)
	}
	// Both regions share one address; Stage Scale also shares two with Finland.
	if len(prefixes) != 2*discordHostCount+1 || !slices.Contains(prefixes, "11.2.0.1/32") || !slices.IsSorted(prefixes) {
		t.Fatalf("unexpected combined prefixes: %d entries", len(prefixes))
	}
}

func TestDiscordRegionalCatalogRejectsInvalid(t *testing.T) {
	const host1 = "stage-scale10.discord.gg"
	const host2 = "stage-scale2.discord.gg"
	const valid = discordTestHeader + host1 + " 11.0.0.2 11.0.0.10\n" + host2 + " 11.0.0.3\n"
	for _, tc := range []struct {
		name, file, snapshot, want string
	}{
		{"empty", "stage-scale.txt", "", "at least one hostname"},
		{"no hosts", "stage-scale.txt", discordTestHeader, "at least one hostname"},
		{"bad region", "Stage-scale.txt", valid, "invalid Discord region"},
		{"duplicate Finland", "finland.txt", valid, "original snapshot path"},
		{"wrong timestamp", "stage-scale.txt", strings.Replace(valid, "Z\n", "+00:00\n", 1), "timestamp must be in UTC"},
		{"wrong region", "stage-scale.txt", strings.Replace(valid, host1, "santiago10.discord.gg", 1), "invalid stage-scale hostname"},
		{"wrong suffix", "stage-scale.txt", strings.Replace(valid, host1, host1+".example", 1), "invalid stage-scale hostname"},
		{"trailing dot", "stage-scale.txt", strings.Replace(valid, host1, host1+".", 1), "invalid stage-scale hostname"},
		{"non-numeric", "stage-scale.txt", strings.Replace(valid, host1, "stage-scalea.discord.gg", 1), "invalid stage-scale hostname"},
		{"duplicate host", "stage-scale.txt", strings.Replace(valid, host2, host1, 1), "unique and lexically sorted"},
		{"unsorted hosts", "stage-scale.txt", discordTestHeader + host2 + " 11.0.0.2\n" + host1 + " 11.0.0.3\n", "unique and lexically sorted"},
		{"private IP", "stage-scale.txt", strings.Replace(valid, "11.0.0.2", "192.168.1.1", 1), "non-public IPv4"},
		{"duplicate IP", "stage-scale.txt", strings.Replace(valid, "11.0.0.10", "11.0.0.2", 1), "unique and numerically sorted"},
		{"unsorted IPs", "stage-scale.txt", strings.Replace(valid, "11.0.0.2 11.0.0.10", "11.0.0.10 11.0.0.2", 1), "unique and numerically sorted"},
		{"collapsed", "stage-scale.txt", discordTestHeader + host1 + " 11.0.0.2\n" + host2 + " 11.0.0.2\n", "only 1 distinct addresses"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			writeFile(t, filepath.Join(root, discordSnapshotPath), discordFixture().marshal())
			writeFile(t, filepath.Join(root, discordRegionalDir, tc.file), tc.snapshot)
			_, _, err := loadDiscordPrefixes(root)
			if err == nil || !strings.Contains(err.Error(), tc.file) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("build error = %v, want %s: %s", err, tc.file, tc.want)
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
	for i, row := range seed.rows {
		known[row.host] = i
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
			path := filepath.Join(t.TempDir(), filepath.Base(discordSnapshotPath))
			writeFile(t, path, previous)
			replacement := netip.MustParseAddr("11.0.0.2") // Also belongs to the next hostname.
			err := refreshDiscordSnapshot(t.Context(), path, discordFinland, func(_ context.Context, hostname string) ([]netip.Addr, error) {
				i, ok := known[hostname]
				if !ok {
					return nil, errors.New("queried undeclared hostname")
				}
				a, b := seed.rows[i].addrs[0], seed.rows[i].addrs[1]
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
			after, err := parseDiscordSnapshot(discordFinland, string(raw))
			if err != nil {
				t.Fatal(err)
			}
			if after.observedAt.Equal(seed.observedAt) || !slices.Equal(after.rows[0].addrs, []netip.Addr{replacement, seed.rows[0].addrs[1]}) {
				t.Fatalf("changed snapshot did not record the new address and timestamp: %s %v", after.observedAt, after.rows[0].addrs)
			}
			addrs, err := after.addresses()
			if err != nil {
				t.Fatal(err)
			}
			if _, stale := addrs[netip.MustParseAddr("11.0.0.1")]; len(addrs) != 2*discordHostCount-1 || stale {
				t.Errorf("duplicate or stale addresses in %d refreshed addresses", len(addrs))
			}
		})
	}
}

func TestDiscordRefreshRegions(t *testing.T) {
	const stageHost = "stage-scale1.discord.gg"
	const southHost = "us-south1.discord.gg"
	const stage = discordTestHeader + stageHost + " 11.1.0.1 11.1.0.2\n"
	const south = discordTestHeader + southHost + " 11.2.0.1\n"
	for _, tc := range []struct {
		name, southAddr string
	}{
		{"partial change", "11.2.0.2"},
		{"partial no change", "11.2.0.1"},
		{"total failure", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			dir := filepath.Join(root, discordRegionalDir)
			finlandPath := filepath.Join(root, discordSnapshotPath)
			stagePath := filepath.Join(dir, "stage-scale.txt")
			southPath := filepath.Join(dir, "us-south.txt")
			finland := discordFixture().marshal()
			writeFile(t, finlandPath, finland)
			writeFile(t, stagePath, stage)
			writeFile(t, southPath, south)
			var diagnostics bytes.Buffer
			err := refreshDiscordSnapshots(t.Context(), root, func(_ context.Context, host string) ([]netip.Addr, error) {
				switch host {
				case stageHost:
					// Still one distinct address for one name, but below this region's prior count.
					return []netip.Addr{netip.MustParseAddr("11.1.0.1")}, nil
				case southHost:
					if tc.southAddr != "" {
						return []netip.Addr{netip.MustParseAddr(tc.southAddr)}, nil
					}
				}
				return nil, errors.New("resolver timeout")
			}, &diagnostics)
			if (err != nil) != (tc.southAddr == "") {
				t.Fatalf("refresh error = %v; diagnostics = %s", err, diagnostics.String())
			}
			for _, want := range []string{`region "finland"`, `region "stage-scale"`, "more than 10%"} {
				if !strings.Contains(diagnostics.String(), want) {
					t.Errorf("missing %q in diagnostics: %s", want, diagnostics.String())
				}
			}
			if strings.Contains(diagnostics.String(), `region "us-south"`) != (tc.southAddr == "") {
				t.Errorf("wrong US South failure status: %s", diagnostics.String())
			}

			for path, want := range map[string]string{finlandPath: finland, stagePath: stage, southPath: south} {
				got, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if path == southPath && tc.southAddr == "11.2.0.2" {
					s, err := parseDiscordSnapshot("us-south", string(got))
					if err != nil || s.rows[0].host != southHost ||
						!slices.Equal(s.rows[0].addrs, []netip.Addr{netip.MustParseAddr(tc.southAddr)}) ||
						s.observedAt.Equal(time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)) {
						t.Fatalf("US South did not refresh its original hostname: %s (%v)", got, err)
					}
				} else if string(got) != want {
					t.Errorf("changed the prior snapshot %s", path)
				}
			}
		})
	}
}
