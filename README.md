# KeenProxy presets

Source recipes and versioned routing data for [KeenProxy](https://github.com/ordo-systems/keen-proxy). The release asset `presets.json` is the complete catalog; consumers do not merge it with another file.

Edit `tools/presets/compatibility.json`, `tools/presets/recipe.yaml`, or the seed files in `tools/presets/data/`. Domain entries are suffix rules: never add a shared CDN or public registration zone to represent one host. `only` limits a source part to exact entries, `exclude` removes exact entries, and `exclude_subtrees` removes an entire suffix tree. Filter names must be canonical lowercase DNS names.

```sh
go test ./...
go run ./tools/presets -dns
go run ./tools/presets -offline -check
```

The optional DNS check uses two public resolvers; it accepts `NODATA` for names used as wildcard suffixes. Generated output goes to `dist/`. Source archive and license hashes are checked before use. A preserved input snapshot is reviewed with recipe changes; see [third-party notices](THIRD_PARTY_NOTICES.md).

GitHub Actions builds on PRs and `main` without writing to branches. Push a reviewed `vX.Y.Z` tag to publish `presets.json`, `PRESET_SOURCES.md`, the source lock, the notices archive and `SHA256SUMS`. The publisher verifies hashes and does not overwrite an existing release. Consumers should pin the tag and checksum, not fetch `latest` at runtime.

Generator code and project-authored seed files use GPL-3.0-only. The preserved upstream data retains its own [licenses](LICENSES/).

The normal build and release do not depend on live DNS. Run the `Catalog` workflow manually to request a separate live DNS audit.

## Discord media addresses

The `discord` preset keeps its domain rules and adds one IPv4 `/32` per distinct address in the [pinned DNS snapshot](tools/presets/data/discord-media.snapshot.txt). It covers only the direct `A` answers observed for `finland14000.discord.gg` through `finland14147.discord.gg`, the range reported in [KeenProxy #87](https://github.com/ordo-systems/keen-proxy/issues/87). This is not a list of all Discord media endpoints or regions, and no cloud-provider subnet is included. Each snapshot records the [public resolver](https://developers.google.com/speed/public-dns/docs/doh/json), UTC collection time, and the exact host-to-address mapping. Catalog builds use the committed file, not live Discord DNS.

To propose a refresh from the repository root:

```sh
go run ./tools/presets -refresh-discord
git diff -- tools/presets/data/discord-media.snapshot.txt
```

The refresh queries only the declared hostnames, with at most 12 concurrent requests and five seconds per request. All hostnames must return direct, non-truncated public IPv4 answers. It rejects a set with fewer distinct IPv4 addresses than 90% of the hostname count or a drop of more than 10% from the last snapshot. On failure the last snapshot stays intact; if the mapping is unchanged the original timestamp stays intact too. If Discord changes the naming range, review the new scope and matching snapshot together rather than searching for new names automatically.

The **Refresh Discord media snapshot** workflow runs daily at 04:17 UTC and on manual dispatch from `main`. It publishes a reviewable diff when the snapshot changes. Without credentials, maintainers can apply that diff on a branch based on the commit in the job summary and open a PR themselves.

To enable PR creation, install a GitHub App scoped to this repository with Contents and Pull requests write permissions. Restrict the `discord-media-updates` Actions environment to `main` and store the App private key there as `DISCORD_MEDIA_APP_PRIVATE_KEY`. Then set the repository Actions variable `DISCORD_MEDIA_APP_CLIENT_ID`.

The App opens one proposal at a time on a new `chore/update-discord-media/…` branch. It does not rewrite branches, merge changes, or publish releases. Before merging, compare the proposal with the latest successful refresh. Close a stale proposal and dispatch the workflow again to propose a replacement. Publish the catalog through the normal tagged release process.
