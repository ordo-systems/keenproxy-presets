package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

const (
	discordSnapshotPath = "tools/presets/data/discord-media.snapshot.txt"
	discordResolver     = "https://dns.google/resolve"
	discordResolverLine = "# resolver: " + discordResolver
	discordObservedKey  = "# observed_at: "
	discordFirst        = 14000
	discordLast         = 14147
	discordHostCount    = discordLast - discordFirst + 1
)

// IANA special-purpose space not already excluded by IsGlobalUnicast or IsPrivate.
// The snapshot permits only ordinary public IPv4 unicast addresses.
var discordSpecialIPv4 = [...]netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.31.196.0/24"),
	netip.MustParsePrefix("192.52.193.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("192.175.48.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

type discordSnapshot struct {
	observedAt time.Time
	rows       [discordHostCount][]netip.Addr
}

func discordHost(i int) string {
	return fmt.Sprintf("finland%d.discord.gg", discordFirst+i)
}

func publicDiscordIPv4(a netip.Addr) bool {
	if !a.Is4() || !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, special := range discordSpecialIPv4 {
		if special.Contains(a) {
			return false
		}
	}
	return true
}

func loadDiscordSnapshot(path string) (*discordSnapshot, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := parseDiscordSnapshot(string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func parseDiscordSnapshot(raw string) (*discordSnapshot, error) {
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(raw, "\r\n", "\n"), "\n"), "\n")
	if len(lines) != 2+discordHostCount {
		return nil, fmt.Errorf("expected two provenance lines and %d hostname rows, got %d lines", discordHostCount, len(lines))
	}
	if lines[0] != discordResolverLine {
		return nil, errors.New("invalid resolver provenance")
	}
	observed, ok := strings.CutPrefix(lines[1], discordObservedKey)
	when, err := time.Parse(time.RFC3339, observed)
	if !ok || err != nil || when.IsZero() || when.UTC().Format(time.RFC3339) != observed {
		return nil, errors.New("observation timestamp must be in UTC (RFC3339, whole seconds)")
	}
	s := &discordSnapshot{observedAt: when}
	for i, line := range lines[2:] {
		host, ips, ok := strings.Cut(line, " ")
		if !ok || host != discordHost(i) {
			return nil, fmt.Errorf("expected hostname %s at line %d", discordHost(i), i+3)
		}
		for ip := range strings.SplitSeq(ips, " ") {
			a, err := netip.ParseAddr(ip)
			if err != nil {
				return nil, fmt.Errorf("%s: invalid address %q", host, ip)
			}
			s.rows[i] = append(s.rows[i], a)
		}
	}
	return s, nil
}

func (s *discordSnapshot) addresses() (map[netip.Addr]struct{}, error) {
	distinct := make(map[netip.Addr]struct{}, discordHostCount)
	for i, row := range s.rows {
		if len(row) == 0 {
			return nil, fmt.Errorf("%s: no A records", discordHost(i))
		}
		for j, a := range row {
			if !publicDiscordIPv4(a) {
				return nil, fmt.Errorf("%s: non-public IPv4 address %s", discordHost(i), a)
			}
			if j > 0 && !row[j-1].Less(a) {
				return nil, fmt.Errorf("%s: addresses must be unique and numerically sorted", discordHost(i))
			}
			distinct[a] = struct{}{}
		}
	}
	// The reporter observed 148 addresses for 148 names. Reject collapse to a
	// much smaller set even if every hostname still has an A record.
	if len(distinct)*10 < discordHostCount*9 {
		return nil, fmt.Errorf("only %d distinct addresses for %d hostnames (need at least 90%%)", len(distinct), discordHostCount)
	}
	return distinct, nil
}

func (s *discordSnapshot) marshal() string {
	var b strings.Builder
	fmt.Fprintln(&b, discordResolverLine)
	fmt.Fprintln(&b, discordObservedKey+s.observedAt.Format(time.RFC3339))
	for i, row := range s.rows {
		b.WriteString(discordHost(i))
		for _, a := range row {
			b.WriteByte(' ')
			b.WriteString(a.String())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (s *discordSnapshot) sourceNote() string {
	return fmt.Sprintf("## Discord media IPv4\n\nThe `discord` preset includes exact `/32` prefixes from the project-owned `%s`, observed at `%s` via [Google Public DNS](%s). The snapshot covers only `%s`–`%s`, not every Discord region or media endpoint.\n",
		discordSnapshotPath, s.observedAt.Format(time.RFC3339), discordResolver, discordHost(0), discordHost(discordHostCount-1))
}

func includeDiscordPrefixes(legacy []preset, managed map[string]preset, s *discordSnapshot) error {
	for _, p := range legacy {
		if p.ID != "discord" {
			continue
		}
		additions := managed[p.ID]
		if len(p.Prefixes) != 0 || len(additions.Prefixes) != 0 {
			return errors.New("Discord prefixes must come only from the DNS snapshot")
		}
		addrs, err := s.addresses()
		if err != nil {
			return fmt.Errorf("Discord media snapshot: %w", err)
		}
		additions.Prefixes = make([]string, 0, len(addrs))
		for a := range addrs {
			additions.Prefixes = append(additions.Prefixes, netip.PrefixFrom(a, 32).String())
		}
		slices.Sort(additions.Prefixes)
		managed[p.ID] = additions
		return nil
	}
	return errors.New("Discord compatibility preset is missing")
}

func refreshDiscordSnapshot(ctx context.Context, path string, lookup func(context.Context, string) ([]netip.Addr, error)) error {
	old, err := loadDiscordSnapshot(path)
	if err != nil {
		return err
	}
	oldAddresses, err := old.addresses()
	if err != nil {
		return fmt.Errorf("current Discord media snapshot: %w", err)
	}
	next := &discordSnapshot{observedAt: time.Now().UTC().Truncate(time.Second)}
	var wg sync.WaitGroup
	var failures [discordHostCount]error
	sem := make(chan struct{}, 12)
	for i := range next.rows {
		sem <- struct{}{}
		wg.Go(func() {
			defer func() { <-sem }()
			addrs, err := lookup(ctx, discordHost(i))
			if err != nil {
				failures[i] = err
				return
			}
			slices.SortFunc(addrs, netip.Addr.Compare)
			next.rows[i] = slices.Compact(addrs)
		})
	}
	wg.Wait()
	for i, err := range failures {
		if err != nil {
			return fmt.Errorf("Discord DNS %s: %w; snapshot unchanged", discordHost(i), err)
		}
	}
	nextAddresses, err := next.addresses()
	if err != nil {
		return fmt.Errorf("Discord DNS: %w; snapshot unchanged", err)
	}
	if len(nextAddresses)*10 < len(oldAddresses)*9 {
		return fmt.Errorf("Discord DNS addresses dropped from %d to %d (more than 10%%); snapshot unchanged", len(oldAddresses), len(nextAddresses))
	}
	for i, row := range next.rows {
		if !slices.Equal(row, old.rows[i]) {
			return writeDiscordSnapshot(path, next.marshal())
		}
	}
	return nil
}

func writeDiscordSnapshot(path, contents string) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".discord-media-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, writeErr := f.WriteString(contents)
	if err := errors.Join(writeErr, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func lookupDiscordA(ctx context.Context, client *http.Client, host string) ([]netip.Addr, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, discordResolver+"?name="+host+".&type=A", nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("resolver HTTP status %s", resp.Status)
	}
	const maxBody = 64 << 10
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(raw) > maxBody {
		return nil, errors.New("oversized DNS answer")
	}
	return parseDiscordA(host, raw)
}

func parseDiscordA(host string, raw []byte) ([]netip.Addr, error) {
	type record struct {
		Name string `json:"name"`
		Type uint16 `json:"type"`
		Data string `json:"data"`
	}
	var reply struct {
		Status    *int     `json:"Status"`
		Truncated *bool    `json:"TC"`
		Question  []record `json:"Question"`
		Answer    []record `json:"Answer"`
	}
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	if reply.Status == nil || reply.Truncated == nil {
		return nil, errors.New("missing DNS status or truncation flag")
	}
	if *reply.Status != dns.RcodeSuccess {
		return nil, fmt.Errorf("DNS status %d", *reply.Status)
	}
	if *reply.Truncated {
		return nil, errors.New("truncated DNS answer")
	}
	name := dns.Fqdn(host)
	matchesName := func(got string) bool {
		return strings.HasSuffix(got, ".") && dns.CanonicalName(got) == name
	}
	if len(reply.Question) != 1 || !matchesName(reply.Question[0].Name) || reply.Question[0].Type != dns.TypeA {
		return nil, errors.New("unexpected DNS question")
	}
	if len(reply.Answer) == 0 {
		return nil, errors.New("no A records")
	}
	addrs := make([]netip.Addr, 0, len(reply.Answer))
	for _, a := range reply.Answer {
		if !matchesName(a.Name) || a.Type != dns.TypeA {
			return nil, errors.New("unexpected DNS answer (only direct A records are accepted)")
		}
		addr, err := netip.ParseAddr(a.Data)
		if err != nil {
			return nil, fmt.Errorf("invalid A record %q", a.Data)
		}
		addrs = append(addrs, addr)
	}
	return addrs, nil
}
