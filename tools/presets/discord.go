package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/miekg/dns"
)

const (
	discordSnapshotPath = "tools/presets/data/discord-media.snapshot.txt"
	discordRegionalDir  = "tools/presets/data/discord-media"
	discordFinland      = "finland"
	discordHostSuffix   = ".discord.gg"
	discordResolver     = "https://dns.google/resolve"
	discordResolverLine = "# resolver: " + discordResolver
	discordObservedKey  = "# observed_at: "
	discordFirst        = 14000
	discordLast         = 14147
	discordHostCount    = discordLast - discordFirst + 1
)

const discordHostnameRevision = "54ccc5b89a31b5e38514e4b6ac3414fa08a37024"

var discordRegionName = regexp.MustCompile(`^[a-z]+(-[a-z]+)*$`)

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
	rows       []discordRow
}

type discordRow struct {
	host  string
	addrs []netip.Addr
}

type discordSnapshotSource struct {
	region string
	path   string // Relative to the repository root, with slash separators.
}

func discordHost(i int) string {
	return fmt.Sprintf("finland%d.discord.gg", discordFirst+i)
}

func discordRegionalHost(region, host string) bool {
	label, ok := strings.CutSuffix(host, discordHostSuffix)
	if !ok || len(label) > 63 {
		return false
	}
	id, ok := strings.CutPrefix(label, region)
	if !ok || id == "" {
		return false
	}
	for i := range len(id) {
		if id[i] < '0' || id[i] > '9' {
			return false
		}
	}
	return true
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

func discordSnapshotSources(root string) ([]discordSnapshotSource, error) {
	dir := filepath.Join(root, discordRegionalDir)
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%s: expected a snapshot directory", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	sources := make([]discordSnapshotSource, 1, len(entries)+1)
	sources[0] = discordSnapshotSource{region: discordFinland, path: discordSnapshotPath}
	for _, entry := range entries {
		if region, ok := strings.CutSuffix(entry.Name(), ".txt"); ok {
			sources = append(sources, discordSnapshotSource{region: region, path: discordRegionalDir + "/" + entry.Name()})
		}
	}
	if len(sources) == 1 {
		return nil, fmt.Errorf("%s: no regional snapshots", dir)
	}
	return sources, nil
}

func loadDiscordSnapshot(path, region string) (*discordSnapshot, error) {
	if region == discordFinland && filepath.Base(path) != filepath.Base(discordSnapshotPath) {
		return nil, fmt.Errorf("%s: Finland must use its original snapshot path", path)
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected a regular snapshot file", path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	s, err := parseDiscordSnapshot(region, string(raw))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return s, nil
}

func parseDiscordSnapshot(region, raw string) (*discordSnapshot, error) {
	if !discordRegionName.MatchString(region) {
		return nil, fmt.Errorf("invalid Discord region %q", region)
	}
	lines := strings.Split(strings.TrimSuffix(strings.ReplaceAll(raw, "\r\n", "\n"), "\n"), "\n")
	if region == discordFinland && len(lines) != 2+discordHostCount {
		return nil, fmt.Errorf("expected two provenance lines and %d hostname rows, got %d lines", discordHostCount, len(lines))
	}
	if len(lines) < 3 {
		return nil, errors.New("expected two provenance lines and at least one hostname row")
	}
	if lines[0] != discordResolverLine {
		return nil, errors.New("invalid resolver provenance")
	}
	observed, ok := strings.CutPrefix(lines[1], discordObservedKey)
	when, err := time.Parse(time.RFC3339, observed)
	if !ok || err != nil || when.IsZero() || when.UTC().Format(time.RFC3339) != observed {
		return nil, errors.New("observation timestamp must be in UTC (RFC3339, whole seconds)")
	}
	s := &discordSnapshot{observedAt: when, rows: make([]discordRow, len(lines)-2)}
	for i, line := range lines[2:] {
		host, ips, ok := strings.Cut(line, " ")
		if region == discordFinland {
			want := discordHost(i)
			if !ok || host != want {
				return nil, fmt.Errorf("expected hostname %s at line %d", want, i+3)
			}
		} else {
			if !ok || !discordRegionalHost(region, host) {
				return nil, fmt.Errorf("invalid %s hostname at line %d: %q", region, i+3, host)
			}
			if i > 0 && s.rows[i-1].host >= host {
				return nil, fmt.Errorf("%s: hostnames must be unique and lexically sorted", host)
			}
		}
		row := &s.rows[i]
		row.host = host
		for ip := range strings.SplitSeq(ips, " ") {
			a, err := netip.ParseAddr(ip)
			if err != nil {
				return nil, fmt.Errorf("%s: invalid address %q", host, ip)
			}
			row.addrs = append(row.addrs, a)
		}
	}
	return s, nil
}

func (s *discordSnapshot) addresses() (map[netip.Addr]struct{}, error) {
	distinct := make(map[netip.Addr]struct{}, len(s.rows))
	for _, row := range s.rows {
		if len(row.addrs) == 0 {
			return nil, fmt.Errorf("%s: no A records", row.host)
		}
		for j, a := range row.addrs {
			if !publicDiscordIPv4(a) {
				return nil, fmt.Errorf("%s: non-public IPv4 address %s", row.host, a)
			}
			if j > 0 && !row.addrs[j-1].Less(a) {
				return nil, fmt.Errorf("%s: addresses must be unique and numerically sorted", row.host)
			}
			distinct[a] = struct{}{}
		}
	}
	// Reject collapse even if every hostname still has an A record.
	if len(distinct)*10 < len(s.rows)*9 {
		return nil, fmt.Errorf("only %d distinct addresses for %d hostnames (need at least 90%%)", len(distinct), len(s.rows))
	}
	return distinct, nil
}

func (s *discordSnapshot) marshal() string {
	var b strings.Builder
	fmt.Fprintln(&b, discordResolverLine)
	fmt.Fprintln(&b, discordObservedKey+s.observedAt.Format(time.RFC3339))
	for _, row := range s.rows {
		b.WriteString(row.host)
		for _, a := range row.addrs {
			b.WriteByte(' ')
			b.WriteString(a.String())
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func loadDiscordPrefixes(root string) ([]string, string, error) {
	sources, err := discordSnapshotSources(root)
	if err != nil {
		return nil, "", err
	}
	var distinct map[netip.Addr]struct{}
	var note strings.Builder
	note.WriteString("## Discord media IPv4\n\nThe `discord` preset includes one exact `/32` per distinct public IPv4 address in the committed snapshots. These cover only the listed hostnames, not all Discord media endpoints or regions. No aliases or provider subnets are included.\n\n")
	fmt.Fprintf(&note, "Addresses were observed via [Google Public DNS](%s). Finland retains the range reported in [KeenProxy #87](https://github.com/ordo-systems/keen-proxy/issues/87). The other snapshots use candidate names from [Maks-gaming/discord-servers](https://github.com/Maks-gaming/discord-servers/blob/%s/data/voice-domain-list.txt), not its IP lists. The MIT notice is in `LICENSES/discord-servers.txt`.\n\n", discordResolver, discordHostnameRevision)
	for _, source := range sources {
		s, err := loadDiscordSnapshot(filepath.Join(root, source.path), source.region)
		if err != nil {
			return nil, "", err
		}
		addrs, err := s.addresses()
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", source.path, err)
		}
		if distinct == nil {
			distinct = addrs
		} else {
			maps.Copy(distinct, addrs)
		}
		fmt.Fprintf(&note, "- `%s`: %d hostnames, observed at `%s`.\n", source.path, len(s.rows), s.observedAt.Format(time.RFC3339))
	}
	prefixes := make([]string, 0, len(distinct))
	for a := range distinct {
		prefixes = append(prefixes, netip.PrefixFrom(a, 32).String())
	}
	slices.Sort(prefixes)
	return prefixes, note.String(), nil
}

func includeDiscordPrefixes(legacy []preset, managed map[string]preset, prefixes []string) error {
	for _, p := range legacy {
		if p.ID != "discord" {
			continue
		}
		additions := managed[p.ID]
		if len(p.Prefixes) != 0 || len(additions.Prefixes) != 0 {
			return errors.New("Discord prefixes must come only from the DNS snapshot")
		}
		additions.Prefixes = prefixes
		managed[p.ID] = additions
		return nil
	}
	return errors.New("Discord compatibility preset is missing")
}

func refreshDiscordSnapshots(ctx context.Context, root string, lookup func(context.Context, string) ([]netip.Addr, error), diagnostics io.Writer) error {
	sources, err := discordSnapshotSources(root)
	if err != nil {
		return err
	}
	succeeded := false
	for _, source := range sources {
		if err := refreshDiscordSnapshot(ctx, filepath.Join(root, source.path), source.region, lookup); err != nil {
			fmt.Fprintf(diagnostics, "presets: warning: Discord media region %q: %v; snapshot unchanged\n", source.region, err)
			continue
		}
		succeeded = true
	}
	if !succeeded {
		return errors.New("no Discord media snapshot could be refreshed")
	}
	return nil
}

func refreshDiscordSnapshot(ctx context.Context, path, region string, lookup func(context.Context, string) ([]netip.Addr, error)) error {
	old, err := loadDiscordSnapshot(path, region)
	if err != nil {
		return err
	}
	oldAddresses, err := old.addresses()
	if err != nil {
		return fmt.Errorf("current Discord media snapshot: %w", err)
	}
	next := &discordSnapshot{rows: make([]discordRow, len(old.rows))}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	var wg sync.WaitGroup
	sem := make(chan struct{}, 12)
collect:
	for i, row := range old.rows {
		select {
		case <-ctx.Done():
			break collect
		case sem <- struct{}{}:
		}
		wg.Go(func() {
			defer func() { <-sem }()
			if ctx.Err() != nil {
				return
			}
			addrs, err := lookup(ctx, row.host)
			if err != nil {
				cancel(fmt.Errorf("%s: %w", row.host, err))
				return
			}
			slices.SortFunc(addrs, netip.Addr.Compare)
			next.rows[i] = discordRow{host: row.host, addrs: slices.Compact(addrs)}
		})
	}
	wg.Wait()
	if err := context.Cause(ctx); err != nil {
		return fmt.Errorf("Discord DNS: %w", err)
	}
	nextAddresses, err := next.addresses()
	if err != nil {
		return fmt.Errorf("Discord DNS: %w", err)
	}
	if len(nextAddresses)*10 < len(oldAddresses)*9 {
		return fmt.Errorf("Discord DNS addresses dropped from %d to %d (more than 10%%)", len(oldAddresses), len(nextAddresses))
	}
	for i, row := range next.rows {
		if !slices.Equal(row.addrs, old.rows[i].addrs) {
			next.observedAt = time.Now().UTC().Truncate(time.Second)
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
