# KeenProxy presets

Source recipes and versioned routing data for [KeenProxy](https://github.com/ordo-systems/keen-proxy). The release asset `presets.json` is the complete catalog; consumers do not merge it with another file.

Edit `tools/presets/compatibility.json`, `tools/presets/recipe.yaml`, or the seed files in `tools/presets/data/`. Domain entries are suffix rules: never add a shared CDN or public registration zone to represent one host. `only` limits a source part to exact entries, `exclude` removes exact entries, and `exclude_subtrees` removes an entire suffix tree. Filter names must be canonical lowercase DNS names.

```sh
go test ./...
go run ./tools/presets -dns
go run ./tools/presets -offline -check
```

The optional DNS check uses two public resolvers; it accepts `NODATA` for names used as wildcard suffixes. Generated output goes to `dist/`. Source archive and license hashes are checked before use. A preserved input snapshot is reviewed with recipe changes; see [third-party notices](THIRD_PARTY_NOTICES.md).

GitHub Actions builds on PRs and `main` without writing to branches. After a successful build of the current tip of `main`, the same workflow run creates the next stable tag and publishes `presets.json`, `PRESET_SOURCES.md`, the source lock, the notices archive and `SHA256SUMS`. Superseded `main` runs do not publish. A push of a reviewed `vX.Y.Z` tag also publishes.

The publisher verifies hashes and does not overwrite an existing release. If publication fails after tagging, rerun the failed job while the commit is still the tip of `main` to reuse the tag. If there is already a draft or an incomplete published release, review and recover it manually using the verified artifact; the workflow will not modify it. Consumers should pin the tag and checksum, not fetch `latest` at runtime.

Generator code and project-authored seed files use GPL-3.0-only. The preserved upstream data retains its own [licenses](LICENSES/).

The normal build and release do not depend on live DNS. Run the `Catalog` workflow manually to request a separate live DNS audit.

## Telegram addresses

The `telegram` preset matches domains and direct connections to the nine IPv4 and five IPv6 networks in [Telegram's CIDR list](https://core.telegram.org/resources/cidr.txt), checked on 2026-12-14. This covers data centers and CDN endpoints within those networks. Other hosting, proxy and CDN ranges stay out of the preset because they may carry unrelated traffic. IPv6 rules only apply where the client traffic reaches the routing engine.

The [recipe](tools/presets/recipe.yaml) pins the raw [CIDR snapshot](tools/presets/data/telegram.cidr) by SHA-256. It supplements the existing domain rules without changing their order. Builds and clients never fetch the list. To review a refresh:

```sh
mkdir -p dist
curl -fsSL https://core.telegram.org/resources/cidr.txt -o dist/telegram.cidr
diff -u tools/presets/data/telegram.cidr dist/telegram.cidr
shasum -a 256 dist/telegram.cidr
```

Check additions and removals against the official list. Keep the published prefix lengths. Update the snapshot, recipe date and digest together, adjust the reviewed counts and run the tests, offline build and `-offline -check` with the pinned archives cached.

## Discord media addresses

The `discord` preset keeps its domain rules and adds one IPv4 `/32` per distinct address in the committed DNS snapshots. The [Finland snapshot](tools/presets/data/discord-media.snapshot.txt) retains `finland14000.discord.gg` through `finland14147.discord.gg`, the range reported in [KeenProxy #87](https://github.com/ordo-systems/keen-proxy/issues/87). The [other snapshots](tools/presets/data/discord-media) add Santiago (27 hosts), South Korea (133), Tel Aviv (15), US South (36), and Stage Scale (6, a media category rather than a region).

The additional candidate hostnames came from the [published domain list in Maks-gaming/discord-servers](https://github.com/Maks-gaming/discord-servers/blob/54ccc5b89a31b5e38514e4b6ac3414fa08a37024/data/voice-domain-list.txt). We queried those names independently via [Google Public DNS](https://developers.google.com/speed/public-dns/docs/doh/json), not the upstream IP or CIDR lists. The published US East candidate returned a CNAME; the [archived Warsaw and Singapore candidates](https://github.com/GhostRooter0953/discord-voice-ips/tree/398463da6b01f18277b7d066dcc793a807ea65e2/regions) returned no `A` records. None of those results is included.

These are only the directly verified IPv4 addresses for the listed names, not full coverage of Discord voice or video. [Discord has moved much of its voice and video traffic to Cloudflare's edge](https://discord.com/blog/how-we-moved-discord-voice-to-the-edge); shared edge ranges, CNAME targets, and whole provider subnets are out of scope. Each snapshot records the resolver, UTC observation time, and exact hostname-to-address mapping. Builds and releases use the committed files, not live Discord DNS.

To propose a refresh from the repository root:

```sh
go run ./tools/presets -refresh-discord
git diff -- tools/presets/data/discord-media.snapshot.txt ':(glob)tools/presets/data/discord-media/*.txt'
```

The refresh queries only the hostnames already present in the snapshots, with at most 12 concurrent requests and five seconds per request. Within each snapshot, every hostname must return direct, non-truncated public IPv4 answers. A snapshot must contain at least 90% as many distinct addresses as hostnames, and refresh rejects a drop of more than 10% from that snapshot's previous address count. On a regional failure, the old file stays intact and the command warns on stderr while continuing with the other regions. If every region fails, the command exits nonzero. If a mapping is unchanged, its timestamp stays intact.

To change the scope, review the exact hostname list and corresponding direct DNS observations together. Each `tools/presets/data/discord-media/<region>.txt` file declares its own scope with lexically sorted `<region><digits>.discord.gg` names and unique, numerically sorted addresses per name. The refresh does not discover new hostnames.

The **Refresh Discord media snapshot** workflow runs daily at 04:17 UTC and on manual dispatch from `main`. It publishes a reviewable diff of successful changes, even if another region failed; regional failures appear in the run summary. Without credentials, maintainers can apply that diff on a branch based on the commit in the job summary and open a PR themselves.

To enable PR creation, install a GitHub App scoped to this repository with Contents and Pull requests write permissions. Restrict the `discord-media-updates` Actions environment to `main` and store the App private key there as `DISCORD_MEDIA_APP_PRIVATE_KEY`. Then set the repository Actions variable `DISCORD_MEDIA_APP_CLIENT_ID`.

The App opens one proposal at a time on a new `chore/update-discord-media/…` branch. It does not rewrite branches, merge changes, or publish releases. Before merging, compare the proposal with the latest refresh diff and any regional warnings. Close a stale proposal and dispatch the workflow again to propose a replacement. Publish the catalog through the normal tagged release process.

## Roblox

The `roblox` preset covers the website and API hosts under `roblox.com`, assets under `rbxcdn.com` and direct connections to `128.116.0.0/17`. The prefix covers Roblox's production network, not just game sessions. Routing UDP game traffic requires UDP interception and an outbound that supports UDP.

The [recipe](tools/presets/recipe.yaml) selects two suffixes from the pinned MIT [v2fly Roblox file](https://github.com/v2fly/domain-list-community/blob/98c43cad27fa8f02043858763709fe4a95432ffb/data/roblox). The `after` field places this new preset immediately after `warthunder`. Review the `v2fly` Roblox entry in the preserved snapshot when updating the source. Keep shared hosting zones out of the selection.

To reproduce the [network snapshot](tools/presets/data/roblox.cidr), extract the address fact from ARIN and check that [RIPEstat](https://stat.ripe.net/data/prefix-overview/data.json?resource=128.116.0.0%2F17) shows the same prefix announced by Roblox production AS22697. Do not import every route announced by the AS.

```sh
mkdir -p dist
curl -fsSL https://rdap.arin.net/registry/ip/128.116.0.0 |
  jq -er 'select(.name=="RC-376" and (.cidr0_cidrs|length)==1) | .cidr0_cidrs[0] | "\(.v4prefix)/\(.length)"' > dist/roblox.cidr
diff -u tools/presets/data/roblox.cidr dist/roblox.cidr
shasum -a 256 dist/roblox.cidr
```

After review, update the snapshot, check date and digest together. Run the offline build and `-offline -check` with the pinned archives cached.
