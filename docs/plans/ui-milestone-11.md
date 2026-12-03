# UI Milestone 11 — Locked Implementation Plan

**Status:** LOCKED specification for the executor session. No decisions remain open inside the
scope defined here; §12 lists the only questions that require the human architect before or
during execution.
**Revision:** 1.1 — adversarially reviewed against the pinned core and the `a9e6e6c` tree; the
factual corrections are listed in Appendix A so the executor can see what changed and why.

**Pinned core contract:** `peerpolis` @ `13e4928167b39a8b8f58ce0b51c807bd95b85804`
(`feat(m12): global shared folders with per-group overrides and storage path RPCs`).
**Client base:** `peerpolis-music` @ `a9e6e6caa42b4be8fb1b0ce257a879b97b057979` (57 mirrored RPCs).

**Scope of this milestone:** UI Milestone 11 of `peerpolis-music/SPEC.md` §8 —
Debrid-to-swarm transport, proactive next-track prefetch, optional full-album auto-cache,
Global Shared Folders and daemon storage settings.

**Non-negotiable execution rules (inherited, restated because the executor must not lose them):**

1. All logic lands in `go/internal/...`. C++ stays a transport adapter; QML holds no business
   logic and no JSON parsing.
2. Only `go/capi/bridge.go` may `import "C"`. This milestone adds **zero** new C exports and
   does not touch that file.
3. Zero duplicate BitTorrent engines: no libtorrent, no `anacrolix/torrent` in this repository.
   All swarm work goes through `peerpolisd` gRPC plus loopback HTTP Range URLs.
4. Public reciprocity: every Debrid/external stream goes through `peerpolisd`'s `publicClient`
   with reciprocal seeding. No leech-only or "download only" control exists anywhere in the
   client.
5. No tracker domains, scraping endpoints or catalog links in source or defaults. Debrid
   provider API endpoints are neutral infrastructure, user-configured, and overridable.
6. Outbound HTTP uses `User-Agent: PeerPolisMusic/<version> (+https://github.com/peerpolis/peerpolis-music)`.
   Tests are hermetic (`httptest.NewServer`, mock gRPC); never live providers, MusicBrainz,
   LRCLIB or trackers.
7. Debrid tokens, `https_url` signed links and `http_headers` never reach logs, Debug Mode,
   crash dumps, telemetry, candidate JSON or SQLite.
8. `../peerpolis` is read-only. Proto changes arrive only through `./scripts/sync-proto.sh ../peerpolis`
   followed by `make proto`.

---

## 1. Gates and scope

### G1 — Proto sync (blocking, step 0 of execution)

The mirror is missing exactly 30 type declarations and 9 RPCs relative to the pin. Counts are
verified: `grep -c '^  rpc '` is 57 before and 66 after; `grep -cE '^(message|enum) '` is 126
before and 156 after. `core.proto` is byte-identical already.

**Sequence (single sync, in this order):**

1. Preflight, fail closed:
   ```bash
   cd peerpolis-music
   test "$(git -C ../peerpolis rev-parse HEAD)" = "13e4928167b39a8b8f58ce0b51c807bd95b85804"
   test -z "$(git -C ../peerpolis status --porcelain)"
   ```
   If either fails: **stop**. Do not sync, do not re-pin, report to the human.
2. Extend `scripts/sync-proto.sh` so it writes the provenance file after copying (the script is
   client-owned and safe to edit; `../peerpolis` is not touched). The file must be
   **deterministic** — no timestamps, no host names — so re-running the script produces a
   clean `git diff`. Exact content, newline-terminated:
   ```text
   # Pinned core contract for UI Milestone 11. Do not re-sync without an explicit human re-pin.
   core_repo=../peerpolis
   core_commit=<git -C "$CORE_REPO" rev-parse HEAD>
   core_commit_subject=<git -C "$CORE_REPO" show -s --format=%s HEAD>
   api_proto_sha256=<sha256sum "$DST_DIR/api.proto" | awk '{print $1}'>
   core_proto_sha256=<sha256sum "$DST_DIR/core.proto" | awk '{print $1}'>
   rpc_count=<grep -c '^  rpc ' "$DST_DIR/api.proto">
   ```
   `sha256sum` is absent on stock macOS; the script uses a portable helper
   (`sha256sum … 2>/dev/null || shasum -a 256 …`) so the provenance file is identical on Linux
   and macOS.
3. `./scripts/sync-proto.sh ../peerpolis`
4. `make proto` (toolchain verified on this host: `libprotoc 36.1`, `protoc-gen-go`,
   `protoc-gen-go-grpc` all present in `PATH`). `pkg/protocol/v1/*` is tracked in Git, so the
   regenerated stubs are part of the commit.
5. Run the acceptance check below, then continue with P1 implementation. The sync, generated
   stubs and `.synced-from` all land in the **P1 commit** — never a separate commit.

**`proto/peerpolis/v1/.synced-from` is part of the P1 commit.** It is the audit trail that ties
generated stubs to the core commit; `.gitignore` must not exclude it. It is written by the
script, never by hand.

**Second sync inside the milestone is forbidden** unless the human re-pins in writing (new
SHA, regenerated `.synced-from`, full re-run of §1.G1 checks). The executor must not "fix" a
contract mismatch, a generator error or a failing test by syncing again — that silently changes
30 message shapes and the nine RPCs this plan is built on. Stop and report instead.

**Acceptance check (run verbatim; exits non-zero on any failure):**

```bash
set -euo pipefail
cd peerpolis-music
core_head="$(git -C ../peerpolis rev-parse HEAD)"
test "$core_head" = "13e4928167b39a8b8f58ce0b51c807bd95b85804"
grep -qx "core_commit=${core_head}" proto/peerpolis/v1/.synced-from
cmp proto/peerpolis/v1/api.proto  ../peerpolis/proto/peerpolis/v1/api.proto
cmp proto/peerpolis/v1/core.proto ../peerpolis/proto/peerpolis/v1/core.proto
test "$(grep -c '^  rpc ' proto/peerpolis/v1/api.proto)" -eq 66
test "$(grep -cE '^(message|enum) ' proto/peerpolis/v1/api.proto)" \
   -eq "$(grep -cE '^(message|enum) ' ../peerpolis/proto/peerpolis/v1/api.proto)"
for rpc in OpenDebridPublicStream GetTransferStatus WatchTransfers \
           AddGlobalShareMount ListGlobalShareMounts RemoveGlobalShareMount \
           SetGroupShareOverride GetStorageConfig SetStorageConfig; do
  grep -q "rpc ${rpc}(" proto/peerpolis/v1/api.proto
  grep -q "${rpc}(ctx context.Context" pkg/protocol/v1/api_grpc.pb.go
done
grep -q "type StoragePathInfo struct"          pkg/protocol/v1/api.pb.go
grep -q "type GlobalShareGroupState struct"    pkg/protocol/v1/api.pb.go
grep -q "type TransferStatusEvent struct"      pkg/protocol/v1/api.pb.go
CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
git -C ../peerpolis diff --quiet
git -C ../peerpolis status --porcelain | (! grep .)
```

Generated gRPC client methods use the unexported receiver `*daemonServiceClient`
(e.g. `func (c *daemonServiceClient) OpenDebridPublicStream(ctx context.Context, ...)`,
`func (c *daemonServiceClient) WatchTransfers(...) (grpc.ServerStreamingClient[TransferStatusEvent], error)`).
Executors must not assume exported generated names.

### G2 — Phasing

One milestone, **two reviewable phases and exactly two commits**, in this order:

| Phase | Commit subject | Contents |
| --- | --- | --- |
| **P1** | `feat(ui-m11): debrid-to-swarm transport, proactive prefetch and album auto-cache` | §1.G1 proto sync + `.synced-from` + generated stubs; capability probe infrastructure; C-ABI `code` field; migration `007`; Debrid provider registry + providers adapters; Tier 4 Debrid enrichment; prefetch manager; album auto-cache; C++ prefetch state machine; `AddonsView` Debrid card; `SourcesPanel` delivery chip; playback prefetch/auto-cache settings. |
| **P2** | `feat(ui-m11): global shared folders and daemon storage settings` | `globalShares.*` and `storage.*` commands; `ShareMountInfo` provenance in `shares.list`; derived-mount removal routing; `GroupsView` global-folders section with tri-state group overrides; `SettingsView` daemon storage card with validate/apply/reset/restart/remote-guard; P2 tests. |

**Why this order.** P1 is the milestone's highest technical risk (resolver ordering, provider
fan-out, prefetch lifecycle, secret handling). Landing it first fails fast while the M12
contract is fresh and untouched. P2 is daemon-owned state with no client persistence; it is
independent of P1 and can be reviewed in isolation. The two phases touch disjoint Go packages
and disjoint QML views except `SettingsView.qml` and `router.go`, which are edited sequentially
by design (never in parallel).

**Exact seam between the phases.**

- Shared files: `proto/peerpolis/v1/*` + `.synced-from`, `pkg/protocol/v1/*`,
  `go/internal/daemon/capabilities.go`, `go/internal/daemon/client.go` (probe hook only),
  `go/internal/app/router.go` (dispatch/wiring; sequential edits, one phase at a time),
  `go/internal/app/router.go`'s `Envelope.Code`, `ui/cpp/core_bridge.{h,cpp}` (capability
  properties), `ui/qml/views/SettingsView.qml`, `ui/tests/CMakeLists.txt`.
- **Shared C-ABI additions: none.** `go/capi/bridge.go` is not modified; `ABIVersion` is
  unchanged. Both phases only add `case` labels and handlers in `go/internal/app/router.go`.
  This is deliberate: the C-ABI surface stays a versioned JSON command bus, so adding
  commands is backward compatible for older UIs.
- **Migrations: one, in P1 (`007`).** P2 persists nothing on the client: global share and
  storage state are daemon-owned and re-read on every view open. There is no `008`.

**If P2 slips, P1 must remain shippable.** Concretely, P1 must not: change `shares.list`'s
payload, touch `app/social.go`, modify `GroupsView.qml`, rename or remove any existing setting,
change `daemon.status` fields (only additive `capabilities`), or change the meaning of
`external_supports_live_open` other than making it accurate.

### G3 — Capability detection (runtime, not version strings)

`internal/version.Version` is `0.10.0-dev` across core M11 and M12, so no semver comparison is
valid. The client probes features, caches per connection epoch, and degrades explicitly.

**Mechanism.**

- New `go/internal/daemon/capabilities.go`:
  ```go
  type Feature string
  const (
      FeatureExternalStreams Feature = "external_streams"
      FeatureTransfers       Feature = "transfers"
      FeatureDebrid          Feature = "debrid"
      FeatureGlobalShares    Feature = "global_shares"
      FeatureStorageConfig   Feature = "storage_config"
  )
  type Capabilities struct {
      Probed        bool            `json:"probed"`
      DaemonVersion string          `json:"daemon_version,omitempty"`
      ProbedAtUnixMS int64          `json:"probed_at_unix_ms,omitempty"`
      Features      map[Feature]bool `json:"features"`
  }
  func (c Capabilities) Supports(f Feature) bool
  func FeatureDisabledMessage(f Feature) string
  var ErrFeatureUnsupported = errors.New("daemon feature unsupported")
  ```
- Probe once per connection epoch, synchronously inside `Client.setConnectedStatus` **after it
  releases `c.mu`** (the function unlocks at `client.go:839`) and **before** the
  `daemon.status` event is emitted, with a 3 s total budget. The probe must not run while
  `c.mu` is held: every probe RPC calls back into `Client` methods that take `RLock`. One
  minimal request per feature; the result is `false` only for `codes.Unimplemented`. Any other
  status code proves the RPC exists. `Unavailable`/`DeadlineExceeded` leave that feature
  unprobed (`false` for the session, re-probed on the next connect).
- On disconnect, the emitted `daemon.status` must carry `capabilities.probed=false` with every
  feature `false` and empty messages, so a view never keeps showing a stale "supported" state.

  | Feature | Probe request | Exists if response is |
  | --- | --- | --- |
  | `external_streams` | `InspectExternalTorrent{}` (empty) | `InvalidArgument` |
  | `transfers` | `GetTransferStatus{}` (empty filters) | `OK` |
  | `debrid` | `OpenDebridPublicStream{}` (empty) | `InvalidArgument` / `FailedPrecondition` |
  | `global_shares` | `ListGlobalShareMounts{}` | `OK` |
  | `storage_config` | `GetStorageConfig{}` | `OK` |

  These are non-destructive: `OpenDebridPublicStream` validates `https_url` (required) before
  creating a transfer, and a transfer id is derived from `info_hash` + `file_index`, so an
  empty request cannot open a swarm. Executor must keep a regression test for this.
- `Client.SupportsExternalStreams() bool` stops being a constant and becomes
  `return c.caps.Supports(FeatureExternalStreams)` (cache read; `false` when not connected or
  unprobed). The method stays on `resolvers.ExternalTorrentBridge` so the resolver seam does
  not change. Probe state is reset in `setDisconnectedStatus` and on `Reconnect`.
- New `Client.Capabilities() daemon.Capabilities` snapshot.
- `daemon.status` payload (and `DaemonStatus`) gains an additive `capabilities` object plus
  `capability_messages` so QML never has to compose copy:
  ```json
  "capabilities": {"probed": true, "daemon_version": "0.10.0-dev", "probed_at_unix_ms": 0,
                   "features": {"external_streams": true, "transfers": true, "debrid": true,
                                "global_shares": true, "storage_config": true}},
  "capability_messages": {"external_streams": "", "transfers": "", "debrid": "",
                          "global_shares": "", "storage_config": ""}
  ```
  Messages are empty strings when supported, otherwise the canonical copy from
  `FeatureDisabledMessage` (single source of truth for Go errors and QML banners).
- `ui/cpp/core_bridge` gains `Q_PROPERTY(QVariantMap daemonCapabilities ...)` and
  `Q_PROPERTY(QVariantMap daemonCapabilityMessages ...)`, parsed in
  `applyDaemonStatusObject` (no JSON parsing in QML).
- Router handlers for a disabled area return the envelope code `unsupported_daemon` with
  `FeatureDisabledMessage` as the message. `daemon.ErrFeatureUnsupported` wraps the feature.
- `addons.list.external_supports_live_open` becomes
  `daemonClient.IsConnected() && daemonClient.SupportsExternalStreams()` (already its shape,
  now meaningful).

**Disabled-state copy (canonical, lives in Go).**

| Feature | Copy |
| --- | --- |
| `external_streams` | `External torrent streaming is unavailable: this peerpolisd build does not expose the external stream RPCs. Upgrade peerpolisd to enable Tier 4 playback.` |
| `debrid` | `Debrid handoff is unavailable: this peerpolisd build does not expose the Debrid stream RPCs. Providers can still be configured, but they will be ignored until peerpolisd is upgraded.` |
| `transfers` | `Live transfer progress is unavailable from this peerpolisd build. Prefetch still works; readiness and byte counters are not reported.` |
| `global_shares` | `Global shared folders require peerpolisd with Milestone 12. This daemon is older; per-group share mounts still work.` |
| `storage_config` | `Daemon storage settings require peerpolisd with Milestone 12. Paths cannot be changed from this client on this daemon.` |

Where the flags live: `daemon.Client` cache → `DaemonStatus.Capabilities` → `daemon.status`
payload → `CoreBridge.daemonCapabilities` → QML bindings. No view calls a probe RPC itself.

### In scope — P1

- Proto sync (G1) and stubs; `.synced-from`.
- Capability probe (G3), `Envelope.Code`, `daemon.status` capabilities.
- Debrid provider configuration (Real-Debrid, TorBox, AllDebrid, generic compatible adapter):
  storage, CRUD, priority, enable/disable, Live Test. No payload download during tests/Live Test.
- Tier 4 Debrid enrichment: instant-availability check, exact-file resolution, handoff via
  `OpenDebridPublicStream`, reciprocal seeding (daemon-owned), fallback to swarm.
- Proactive prefetch of the next queue track ≈20 s before EOF, independent of gapless and
  crossfade, across both backends (`libmpv` and `QtMultimedia`), gated by network policy,
  cancellable, with TTL and duplicate suppression.
- Optional album auto-cache (default off, Wi-Fi-only default, lowest priority, resumable).
- Provider/transfer telemetry state exposed to C++/QML as data only (M12 renders more of it).
- Settings: prefetch toggles, album auto-cache toggle, Debrid preference, provider fields.

### Deferred (explicitly not in P1 or P2)

| Deferred item | Owner | Reason |
| --- | --- | --- |
| Buffering text/popover, per-track download badges, "now playing" indicators, context menus, tooltips | UI M12 | §8 of `SPEC.md`; M11 must not render M12's surface. |
| Local Offline Music Directory picker (`paths.OfflineDir` override) | UI M12 (offline surface) | Moving the pin root invalidates every `offline_pins.local_path`; needs a re-pin/move strategy that M12's offline download work owns. Daemon pool/cache pickers ship in P2. |
| OS keyring / Android Keystore for Debrid tokens | post-M11 | Needs CGo or a JNI bridge and breaks the pure-Go property; D4 chooses an abstraction whose default is settings. |
| Cancel/abort a running Debrid transfer (client-initiated) | post-M11 | No core RPC exists to abort a transfer; only idle TTL reaps it. Never invent the RPC. |
| Per-track album-cache progress UI | UI M12 | M11 exposes `cache.album.status`; M12 renders progress. |
| Party-queue prefetch | excluded | See D5: party is host-authoritative. |

### Excluded (out of scope, never in this milestone)

- Any new BitTorrent engine, tracker list, scraping endpoint, catalog link or provider
  scraping of copyrighted content.
- Any control that disables uploading/seeding for external or Debrid streams.
- Any gRPC RPC or field not present at the pin. If a capability is missing, the executor writes
  a core-side diff proposal and stops (see §3 note).
- Modifying `../peerpolis` (including its working tree for tests).
- A second proto sync.

---

## 2. Decisions

Each decision is final for the executor. "Rejected" names the alternative that was considered
and why it loses.

### D1 — Debrid placement in resolution

**Chosen:** Debrid is a **delivery enrichment of Tier 4**, not a new tier. For the top external
candidates (after the existing relevance gate and dedup), the resolver asks enabled providers
whether the torrent is instantly cached. A cache hit turns the same candidate into a
`delivery = "debrid"` candidate whose handoff uses `OpenDebridPublicStream`; a cache miss leaves
it as `delivery = "swarm"`. Ranking: Tiers 1–3 always beat Tier 4 when
`prefer_peerpolis_groups` is true (unchanged comparator), and **inside Tier 4** a
debrid-delivered candidate sorts before a swarm-delivered candidate only at the same
`RelevanceTier`; after that the existing `Score`, seeders, provider priority, size order applies.

- Bound: enrich at most the **top 4** external candidates; at most 2 providers total; availability
  is **batched into one request per provider when the provider API supports multiple hashes**,
  otherwise the adapter checks only the highest-relevance candidate. 1.5 s per provider, **2.5 s
  aggregate**, run concurrently across providers. Exceeding the budget simply yields swarm
  delivery. Per-candidate sequential checks would add 4+ s to every external `stream.resolve`.
- Enrichment **never mints a provider file link**. It only asks whether the torrent is cached and
  returns `debrid_status` on the candidate. Link minting happens lazily, once, at open/prefetch
  time for the selected candidate (D2), so four candidates do not cost four link calls.
- Enrichment is skipped entirely when the `debrid` capability is false or no enabled provider
  exists; the candidate list is then byte-for-byte the swarm list and no provider is contacted.
- Provider priority (`priority_order ASC, provider_id ASC`) decides which provider mints the
  link. First cached provider wins; if minting fails there, the resolver tries the next provider
  that reported a cache hit (at most 2 attempts) before downgrading to swarm.
- `prefer_peerpolis_groups` semantics are untouched. `ExternalFallbackMode` (`auto`/`ask`) is
  untouched: `ask` still stops before querying Tier 4 at all.
- New settings: `playback.prefer_debrid_over_swarm` (default `true`). When `false`, debrid
  candidates keep Tier 4 but the comparator does not promote them over swarm candidates.
- New resolver setters (preferences struct is not overloaded):
  ```go
  func (r *StreamResolver) SetDebridRegistry(reg DebridProviderRegistry)
  func (r *StreamResolver) SetDebridPreferences(enabled, preferDebridOverSwarm bool)
  ```
- Cache hits are cached per `(provider_id, info_hash, file_index)` in memory (10 min) and in
  SQLite `debrid_availability` (30 min) to keep provider request volume low.

**Rejected:** (a) a separate Tier 4.5 *after* the swarm — the user waits for a swarm that has no
metadata/seeds before trying an instantly cached source, and the daemon ends up opening and
abandoning a public swarm; (b) a new Tier 5 — ripples into `TierExternal` comparisons
(`c.Tier < TierExternal` in `openSingleCandidate`, the offline pin adapter's `c.Tier <=
TierPublicGroup` check, and every QML tier badge), and would let Debrid outrank PeerPolis groups;
(c) a silent per-candidate upgrade with no ranking change — instant-cache candidates stay
behind high-seeder swarm candidates, which is exactly the delay M11 exists to remove.

### D2 — Exact-file resolution

**Chosen:** `TrackMatcher` over the canonical file list from `InspectExternalTorrent`. Provider
file lists are used only as (a) availability evidence and (b) a cross-check of path suffix and
size; they never supply `file_index`.

Order of operations for a Debrid-eligible candidate:

1. Resolve the hashes: the **canonical hash** for client-side keys/open (D3) and the **v1
   40-char hash** for provider queries when the candidate has one. A v2-only candidate is marked
   `debrid_status:"unchecked"` and makes **no** provider call: v2 indexing is provider-specific
   and unverified, so guessing would fabricate a miss.
2. **Availability first** (cheap, cached, batched): ask the providers whether the torrent is
   instantly cached. A miss downgrades the candidate to swarm delivery immediately; no
   `InspectExternalTorrent` is spent on it. This is what keeps the enrichment pass affordable.
3. On a cache hit, `InspectExternalTorrent` (existing path, 20 s `timeout_ms`, 25 s RPC deadline,
   10 min in-process cache; peerpolisd also caches 10 min) and
   `matcher.MatchDetailed(files, track, effectiveQuality, 5)`. Accept only a match with
   `Score >= MinTrackMatchScore` (40) and `TitleScore >= MinTrackTitleScore` (18).
4. If the provider exposes per-file data, require the matched file's `size_bytes` to equal the
   inspected size and the path suffix to match; on mismatch treat as a **miss** (defensive
   against provider index drift).
5. **Link minting is lazy** and happens only when this candidate is actually opened (play or
   prefetch), never during enrichment. The adapter maps the canonical matched file to the
   provider's own file entry by **exact size + normalized path suffix**; if zero or multiple
   provider entries match, the handoff is refused (`provider_no_cache`) and the candidate stays
   swarm-delivered. If the provider only exposes a torrent-level link, that provider is skipped:
   the client never streams a whole multi-file torrent to reach one track.
6. The provider's file selection (when the API requires selecting files before minting a link)
   selects **only the matched file**, never the whole album/torrent.

Miss behavior:

- **Instant-availability miss:** downgrade the same candidate to swarm delivery; no user prompt.
  `ask` mode is about asking before Tier 4 at all, not per provider.
- **Provider reports the torrent cached but the matched file incomplete/unknown:** treated as a
  miss (same downgrade). Partial-torrent caching never produces a Debrid handoff.
- **Inspect miss (no metadata: no peers, dead trackers, timeout):** **no Debrid handoff.**
  Continue with the normal public-swarm attempt. Rationale: a guessed or provider-supplied
  `file_index` mislabels the reciprocal seeding mapping, and seeding the wrong byte range
  violates the public-reciprocity invariant more seriously than a slower start.

**Provider capability rule.** A provider adapter declares `SupportsInstantCheck` and
`SupportsPerFileLink`. Availability checks that require adding the magnet to the provider account
are **not** "instant checks" and are not performed during resolution or Live Test; only an
explicit user play handoff may add the torrent on the provider side. Adapters that cannot produce
a per-file link are configured but contribute no Debrid candidates.

**Rejected:** provider-reported file lists as the source of `file_index` (RD/TorBox/AllDebrid
indexes are not the torrent's canonical file order); provider-specific filename heuristics
(duplicates the existing `TrackMatcher`, which is already unit-tested and shared with Tier 4);
minting links for every cached candidate during enrichment (provider call amplification).

### D3 — Handoff field ownership

**Chosen:** split by provenance, with a hard secret boundary.

| Field | Owner | Rule |
| --- | --- | --- |
| `info_hash` | candidate / magnet, then confirmed by the daemon | lowercase hex, 40 or 64 chars; required. Prefer the hash returned by `InspectExternalTorrentResponse.info_hash` (the daemon's canonical `requestedHash`), then `candidate.InfoHash`, then `InfoHashV2Hex`, then magnet `btih`. One canonical hash per torrent for enrichment, prefetch and open. |
| `magnet_uri` | candidate, else synthesized | Reuse `buildHybridMagnetURI(v1, v2, …)` from `http_addon.go:514`; for a hybrid torrent it emits `xt=urn:btih:<v1>` **and** `xt=urn:btmh:1220<v2>`, plus one `&tr=` per tracker. A v2-only candidate never reaches handoff (D2), so `btih:<v2>` can never be synthesized. Never add trackers that are not already on the candidate. |
| `trackers` | candidate | Passed through verbatim, de-duplicated, sorted, capped at 32. Never augmented from provider responses. |
| `file_index` | `InspectExternalTorrent` + `TrackMatcher` | canonical; required (0 is valid). |
| `file_path` | `InspectExternalTorrent` matched path | display/seeding label; never used to select bytes. |
| `size_bytes` | inspect file size | must equal provider-reported size when both are known; mismatch aborts the handoff (`ErrDebridSizeMismatch` equivalent client-side error). |
| `https_url` | provider link | in-memory only. Struct tag `json:"-"`; never logged, never persisted, never crosses the C-ABI. Client-side pre-validation mirrors the daemon: `https` only (loopback `http` for tests), absolute, no userinfo/CRLF. |
| `mime_type` | inferred from matched path (reuse existing codec/mime helpers), else provider | empty allowed; daemon infers from `file_path`. |
| `http_headers` | provider-required headers only | validated names/values, no CRLF; `User-Agent` set to the client UA; forbidden hop-by-hop names are dropped by the daemon anyway (`host`, `connection`, `content-length`, `transfer-encoding`, `range`, `accept-encoding`). Never include the provider API token or an `Authorization` header to the CDN unless the provider's direct link explicitly requires it (none of the three providers do for unrestricted links). |

**Magnet-only fallback.** If `info_hash` is absent but the magnet carries `xt=urn:btih:` (v1) or
`xt=urn:btmh:1220` (v2), parse the corresponding hash and use it (the magnet is still passed).
If neither exists, the candidate is not Debrid-eligible; it stays swarm-only. If `info_hash`
exists but no magnet, synthesize as above.

**Hash and transfer-id discipline (correctness, not style).** `peerpolisd` dedupes Debrid
streams and names transfers by its own `parsedExternalTorrent.requestedHash`, which is the **v2
hash when the magnet carries one, otherwise v1** (`external_public.go:801-803`). The client
therefore must (a) keep one canonical hash per torrent across enrichment, the link registry,
prefetch and open — mixing a client-computed v1 key with the daemon's v2 dedupe would open the
same file twice; (b) take `transfer_id` **only** from `OpenDebridPublicStreamResponse.transfer_id`
and from `TransferStatus.transfer_id`, never construct `debrid:<hash>:<index>` itself; and
(c) when the daemon returns an `info_hash` different from the one sent, replace the cached
canonical hash with the returned one. The canonical hash is for client keys and the daemon
handoff; the **v1 hash** is a separate value used only for provider queries, never as a dedupe
key.

**Secrets guarantee.** `https_url`, `http_headers` and provider error bodies never appear in:
`TransferStatus` (daemon sanitizes `error_message`; client re-runs `debuglog.SanitizeText`
before emitting), provider error strings returned across the ABI, Debug Mode command/trace
records, SQLite, candidate JSON. `debuglog.SanitizeURL` is extended for signed-URL parameters
(`X-Amz-Signature`, `X-Amz-Credential`, `X-Amz-Security-Token`, `Policy`, `Signature`,
`Key-Pair-Id`, `token`, `apikey`) and a new `SanitizeProviderURL` collapses a provider link to
`https://<host>/[REDACTED]` when it is recognized as a Debrid link. Trace records store only
`provider_id`, `info_hash`, `file_index`, `cache_hit`, `latency_ms`.

**`*url.Error` trap.** `net/http` errors embed the full request URL, including provider tokens in
the path or query. Adapters must never wrap `*url.Error` into a surfaced error with `%w`/`%v`;
they map transport failures to a category and log only `provider_id`, host and status code. A
test feeds a 403 whose request URL contains a token and asserts no payload, error or debug record
contains it.

**Link lifetime.** Minted links live in an in-memory registry keyed by `candidate_id`
(`debridLinkRegistry`, TTL 5 min, single-flight). `stream.openCandidate` and `stream.prefetch`
look the link up by `candidate_id`; never by a URL from the client. If the link expired **before**
an open, the resolver re-mints it (the torrent is still cached, one cheap call); if that fails,
the candidate downgrades to swarm for that open.

**Failure is not reopenable (important).** `peerpolisd` dedupes Debrid streams by
`requestedHash|file_index` and returns an **existing failed stream** on any later
`OpenDebridPublicStream` for the same pair; there is no abort RPC. Re-minting and reopening the
same Debrid candidate therefore cannot recover a stream that entered `TRANSFER_STATE_ERROR`
(typically an expired signed URL mid-playback). Recovery is: evict the warm/prefetch entry, then
open the next candidate for the same track, **preferring a different info hash** (the
`OpenBestCandidate` fallback queue), so the daemon does not have to reuse the failed Debrid-owned
torrent; a same-hash swarm open may attach to that torrent and is not guaranteed to recover. If
there is no alternative, surface a retry that re-resolves;
the daemon drops the failed stream only on cache TTL/GC (default up to 30 min). The plan must
never promise "reopen the Debrid stream".

**Torrent conflict and upstream failure.** `OpenDebridPublicStream` fails with
`codes.AlreadyExists` when the same info hash is already active on `publicClient` — via a group
share, a previous external public stream, or another Debrid stream
(`ErrDebridTorrentConflict`, `debrid_ingest.go:1264-1267`). It fails with `codes.Unavailable` for
`ErrDebridUpstream` (provider-side failure). Both are **delivery downgrades, not command errors**:
the resolver falls back to the existing swarm candidate for that track (the daemon already has
it), and the candidate's `delivery` becomes `swarm`. The same applies to `OpenBestCandidate`
fallbacks used by prefetch and album cache.

**Rejected:** passing `https_url` through C++/QML (leaks into Debug Mode response summaries and
screenshots, and signed links are credentials); persisting links (expiry makes them useless and
they are secrets); provider-index as `file_index` (D2).

### D4 — Token storage

**Chosen:** an abstraction whose default is the existing plaintext settings store.
`config.SecretStore` interface (`Get(scope, id) (string, bool)`, `Set(scope, id, value) error`,
`Delete(scope, id) error`), with `FileSecretStore` implemented as a **view over the existing
`SettingsStore`** — every write goes through `SettingsStore.Update` (same mutex, same atomic
temp-file + rename, mode `0600`). It is **not** a second writer of `settings.json`: two writers
would race and lose the other's fields. Debrid tokens live in
`Settings.Debrid.Providers[].Token` through this store. `NoopSecretStore` for tests.

Rules:

- On load, `SettingsStore` re-applies `0600` to an existing `settings.json` if its mode is wider;
  today's `Update` only chmods the new temp file, so a legacy file can remain world-readable.
- `settings.get` and the `settings.updated` event never echo Debrid tokens. They return
  `token_set: true` and `token_hint` (last 4 characters, empty if the token is shorter than 8).
  The bridge projection is produced by `config.SettingsBridgePayload(settings)` (marshal →
  map → replace `debrid.providers[].token`), used by both call sites. Other providers keep
  today's behavior (their API keys are still echoed); changing them is out of scope for M11 and
  is an acknowledged inconsistency, not a claim that those keys are safe. Masking every provider
  key is a follow-up alongside M12.
- `debrid.providers.save` with `token: ""` keeps the existing token; a non-empty token replaces
  it. `debrid.providers.remove` deletes it.
- `settings.update` applies the same rule: an empty token, or the literal mask (`••••`), keeps
  the stored token. This makes a full-settings round-trip from any view incapable of erasing a
  Debrid credential.
- `settings.update` **ignores any `debrid` section entirely**. Provider CRUD happens only through
  `debrid.providers.*`, so a stale or hostile full-settings payload cannot overwrite the provider
  list, priorities or tokens. `settings.get` still returns the masked projection for display.
- Changing a provider's token or `base_url`, and removing a provider, deletes its
  `debrid_availability` rows and its entries in the Debrid link registry: availability results
  belong to one account and must never leak across accounts.
- **Single atomic mutator.** `debrid.providers.save/remove/toggle/reorder` and `settings.update`
  now write the same file concurrently. A `Get()` → modify → `Update()` sequence outside the
  lock can lose a provider token or an unrelated setting. Add
  `SettingsStore.Mutate(func(*Settings) error) (Settings, error)` that runs the mutation under
  the store's existing mutex and reuses the same atomic write; both handlers must use it. The
  provider-list merge/validation happens inside the closure.
- `RedactedForLog` covers every Debrid token; `debuglog` patterns gain `debrid_token`,
  `api_token`, `x-amz-signature`, `x-amz-credential`, `x-amz-security-token`, `key-pair-id`.
  `IsSensitiveCommand` includes `debrid.providers.save`, `debrid.providers.remove`,
  `debrid.test` (payload summarized/redacted).
- Export/backup: no settings export exists today; the bridge payload is the only serialization
  that UI or Debug Mode can see, and it is masked. If a later settings backup is added it must
  go through `SecretStore`, never the raw struct.

**Rejected:** OS keyring (Linux needs secret-service/dbus libraries or a new pure-Go dependency;
Android needs a JNI/Keystore bridge; both fight the `CGO_ENABLED=0` core and Android parity for
little gain while the threat model is "same-user local disk"); a keyring-default hybrid (two
code paths, two failure modes, no testable contract on CI-less hosts).

### D5 — Prefetch ownership

The full audit is §4. Summary of the decision:

**Chosen:** extend the existing gapless preload state machine in
`ui/cpp/audio_controller.{h,cpp}`; do not add a second one. It becomes a general **prefetch**
state machine:

- Trigger at `lead = max(20_000 ms, crossfadeLeadMs)` before EOF (≈20 s), and at 50 % of
  duration for tracks shorter than 40 s; **independent** of `gapless_enabled`, `crossfade_sec`
  and backend capability.
- Defaults: `playback.prefetch_enabled=true`, `playback.prefetch_tier4=true` (the point of the
  feature); a user can turn either off without affecting normal playback.
- One in-flight prefetch, one token (`m_preloadToken`), same invalidation protocol.
- Always delegate the decision to Go: `stream.prefetch {request_token, track, next_track,
  queue_kind, position_ms, duration_ms, gapless_handoff}`. Go decides whether
  the queue qualifies, applies `NetworkPolicy`, dedupes, warms, and reports readiness.
- **The command is asynchronous.** A synchronous handler would block a C-ABI worker for the
  resolve + inspect (up to 25 s) + open path and would usually reply after the track has already
  ended. `stream.prefetch` validates and registers the request, returns immediately with
  `accepted:true, warm_state:"opening"`, and the work continues in a Go goroutine owned by the
  prefetch registry (cancellable, see below). Readiness and the opened candidate are delivered
  through the `prefetch.updated` event (§5.1). Every `accepted:true` must eventually produce
  either a `ready`/`resolved` or `error`/`expired` event; C++ also applies a 30 s client-side
  timeout that returns the machine to `Idle` if no event arrives. The goroutine's context is
  bounded to 45 s so a stalled inspect/open cannot leak a worker forever.
- Go-side resolution: `Resolve` with `IncludeExternal = playback.prefetch_tier4`; Tier 1–3
  candidates already carry `stream_url`, Tier 4 candidates are opened through
  `OpenBestCandidate` (Debrid or swarm) so a real loopback URL and transfer exist. A next track
  with the same track key as the current one (repeat-one) is rejected with reason `same_track`.
- `gapless_handoff = true` only when `m_gaplessEnabled && supportsGapless() && crossfadeSec <= 0`;
  in that case the `prefetch.updated` event with `warm_state:"ready"` carries the opened
  candidate (loopback `stream_url`) and C++ calls the existing
  `applyPreloadedStream(token, candidate)` → `backend->setNextSource(...)` after checking the
  token. Otherwise C++ only records the readiness state; playback still goes through the normal
  `stream.resolve` path, which Go answers from the warm registry.
- The event is delivered through a new `CoreBridge::prefetchUpdated(QString payloadJson)` signal
  emitted from `handleCoreEvent` (queued to the GUI thread, same as every other push event) and
  connected in `AudioController::attachCoreBridge` (`audio_controller.cpp:201`). QML does not
  parse the payload.
- Cancellation: the helper becomes `invalidatePreload(bool preserveWarmEntry = false)`. It
  always bumps the token and clears local state; it sends
  `stream.prefetch.cancel {request_token}` (fire and forget) only when a prefetch was in flight
  **and** `preserveWarmEntry == false`. The current one-argument call sites cannot know the
  incoming track, so the two activation paths (`activateTrack` and `advanceNext`) must compute
  `preserveWarmEntry = tracksMatch(incomingTrack, m_preloadedTrack)` **before** calling it and
  pass the flag. `onBackendGaplessTransitioned` already commits without calling
  `invalidatePreload` and keeps the entry. Result: seek, stop, queue mutation, backend change,
  gapless toggle and skip cancel the stale prefetch; starting the prefetched track itself leaves
  its warm entry alive for the ensuing `stream.resolve`.
- Qualifying queues (`queue_kind`): `context` (album, playlist, search result list, artist list —
  any `playTrackList`), `radio`, `manual` (user queue non-empty). **Excluded:** `party`
  (host-authoritative sequence; local prefetch would open a swarm the host may never play and
  fight drift correction — the existing `m_partyModeActive` guard stays).
- `NetworkPolicy`: offline → Go rejects (`policy_offline`); metered → resolve-only (Tier 1–3),
  no external swarm and no Debrid link minting (`policy_metered`) unless
  `network.prefetch_on_metered` is true (default `false`); charging-only prefetch is not added
  (not in scope).
- TTL: registry entry expires 10 minutes after open, or immediately on
  `TRANSFER_EVENT_KIND_ENDED`; playing the entry refreshes it once. The daemon independently
  reaps idle Debrid streams after `stream_cache_ttl_seconds` (default 1800 s).
  Warmed-but-never-played links are dropped by TTL and never persisted.

**Explicit non-duplication justification.** The existing machine already owns: position sampling,
one-shot token guard, queue peek (`peekNextTrack` with shuffle/repeat), token cancellation from
every mutation, gapless handoff (`setNextSource`), and the ready→transition commit
(`onBackendGaplessTransitioned`). It cannot, as written: run when gapless/crossfade are off, see
external/Debrid candidates (its resolve call omits `include_external`), or express readiness for
non-gapless backends. The extension adds exactly those three capabilities; no new object, no new
token space, no new signal names.

**Rejected:** a separate `PrefetchController` object in C++ (duplicates queue peeking and
invalidation points, which is the single most bug-prone part of the existing code); prefetch
entirely in Go driven by a play-position timer RPC (would require a new streaming RPC and makes
position accuracy worse).

### D6 — Prefetch state model

**Chosen:**

- **In-memory only** (per process): prefetch registry (`request_token → {track_key,
  candidate_id, transfer_id, opened_at, expires_at, warm_state, ready_bytes, total_bytes}`),
  Debrid link registry, transfer telemetry snapshot, capability cache, in-flight single-flight
  maps. Prefetch is worthless across restarts and must never be persisted (it would become a
  stale swarm list).
- **SQLite `007`**: `debrid_availability` (provider cache hygiene) and
  `album_cache_jobs` + `album_cache_tracks` (durable, resumable album auto-cache). Provider
  configuration and tokens stay in `settings.json` (D4), not SQLite.
- **Avoiding a double open on Play:** four rules. (1) `stream.resolve` consults the prefetch
  registry; when a live entry (`opening`/`warming`/`ready`/`resolved`) matches the requested
  `track_key`, that candidate is **pinned as `best`** (not merely annotated), so playback cannot
  rank a different stream and leave the warm one running. Pinning is applied **after** the
  offline short-circuit and is skipped in offline mode, so it can never bypass the policy.
  (2) Go single-flights opens by `hash|file_index`, so a racing play joins the
  in-flight prefetch open. (3) `peerpolisd` itself dedupes `info_hash|file_index` and returns the
  existing stream. (4) A warm entry whose transfer reached `ERROR` is evicted and never pinned;
  the request falls back to normal ranking and swarm recovery (D3).
- **Readiness:** `WatchTransfers` is the primary source (D11); `GetTransferStatus` is used on
  watcher start, after daemon reconnect, and when a transfer id is missing from the snapshot.
  Ready means `state ∈ {STREAMING, COMPLETED, SEEDING}` **or**
  `buffer_ready_bytes >= min(2 MiB, total_bytes)`. `peerpolisd` **does** register telemetry for
  group streams and external public streams (`PEERPOLIS_GROUP` at `streamer.go:348`,
  `EXTERNAL_TORRENT` at `external_public.go:572`), so the watcher subscribes to all kinds; a
  group track that has not been read yet still reports `warm_state = "resolved"` because no
  transfer exists until the stream is opened.
- `transfer_id` comes only from the daemon (`OpenDebridPublicStreamResponse.transfer_id`,
  `TransferStatus.transfer_id`); the client never constructs one. The client's own dedupe key is
  `canonicalHash|file_index` where `canonicalHash` is the daemon-confirmed hash (D3).
- **Restart:** registries empty; `debrid_availability` cache reused (still valid), album jobs
  resume from `queued`/`running` (running → queued on load); `WatchTransfers` re-established and
  `GetTransferStatus` reconciles. A stale `transfer_id` is dropped, not trusted.
- **Daemon reconnect:** reset capabilities, cancel and restart the watcher with backoff, drop
  transfer entries whose ids are absent from the resync snapshot, and mark open prefetches
  `warm_state = "lost"`.

**Rejected:** persisting prefetch (stale links/swarms across restarts, privacy surface);
persisting transfer telemetry (the daemon owns it, retention is 10 minutes);
keying dedupe on `candidate_id` alone (candidate ids are regenerated per resolve, so they do not
identify the torrent/file pair).

### D7 — Album auto-cache semantics

**Chosen:** a distinct, low-priority internal cache queue; **not** `offline.pin`.

- Setting `playback.album_auto_cache` (default `false`) and `network.wifi_only_album_cache`
  (default `true`). Metered → deferred with `deferred_metered`; offline → deferred with
  `offline`.
- Trigger: Go-side, from the existing `library.history.record` handler after a successful
  `RecordPlay`, when `AlbumAutoCache` is on and the track has a non-empty `album_mbid`. The auto
  path **requires the MBID** because it is the only reliable way to fetch the canonical
  tracklist; a local-tag-only album is skipped silently rather than creating a guaranteed error
  job. No new C++ logic. `cache.album` also exists as an explicit idempotent enqueue for tests,
  M12, and callers that supply their own `tracks[]`. The handler only writes the job row; the
  **worker** fetches the tracklist from `MetadataAggregator` (the `catalog.album` path) by
  `album_mbid`, bounded at 10 s, so the `MusicCoreCall` for `history.record` never waits on the
  network. If the tracklist cannot be fetched, the job is recorded as `error` with a sanitized
  message and nothing is guessed.
- Ordering/priority: one worker; the album queue drains **after** any pending
  `offline.pin`/`offline.unpin` job and yields between tracks if a pin job appears. Concurrency 1.
- Transport: for each track, resolve through `StreamResolver` (Tiers 1–3 and, when enabled,
  Debrid); a Tier 4 candidate is opened through `OpenBestCandidate` so a loopback `stream_url`
  exists; then "warm" by reading that URL to EOF in Go with a bounded reader
  (context-cancellable, 30 s idle timeout, abort on network-policy change). Local `file://`
  candidates and already-pinned tracks are skipped. This uses only existing RPCs; no new daemon
  API. `library` never imports `resolvers`: the manager takes a
  `library.AlbumWarmSource{ ResolveWarmURL(ctx, OfflineTrackSpec) (string, error) }` interface
  (same pattern as `OfflineSourceResolver`), implemented by an adapter in `go/internal/app`.
  It also takes `WithNetworkPolicy(func() config.NetworkPolicyDecision)` (same pattern as
  `Tier0SyncManager`), re-checked before every track and every 1 MiB chunk, so an offline/metered
  transition aborts immediately rather than after the album. The warm reader is throttled to
  ~1.5 MiB/s so it cannot starve user playback or provider quotas.
- Reuse of `offline_pins`: **no**. `offline_pins.scope_type` has a `CHECK` constraint over
  `('track','album','playlist','liked')` and rewriting an applied migration is forbidden.
  More importantly, auto-cache shares must not appear as user downloads or be deletable through
  "Remove Offline" in M12.
- Interaction with `USER_PIN` leases: the client never creates, mutates or counts leases, and
  never calls `SetGroupPoolCap`/`UpdateGroupPoolCap` from this feature. User pins are files in
  `paths.OfflineDir` (outside the daemon's pool/cache roots), so daemon GC cannot evict them.
  Album auto-cache only grows the daemon's `stream_cache`, which daemon GC/TTL owns; if it is
  evicted, playback re-streams. Auto-cache must never be described as "offline".
- Already pinned/offline: `OfflinePinStore.FindPinnedTrack` → mark `skipped_pinned`, no network.
- TTL/eviction: completed jobs are deleted after 24 h; stale job rows expire after 7 days. No
  client-side file eviction because no client files are created.
- UI in M11: Settings toggle + a one-line `cache.album.status` summary (`Album cache: 2 running,
  5 queued`). No Library/Album progress surface (M12).

**Rejected:** reusing `offline.pin` with a synthetic scope (constraint rewrite + user-visible
conflation); a dedicated daemon RPC (none exists; would violate the pin); copying files into
`OfflineDir` (that is offline pinning, not cache).

### D8 — Global shares and storage UI

Mapped one-to-one onto the shipped M12 contract; the hard requirements are satisfied as follows.

**Commands (P2).** Each command is thin over one RPC and normalizes enums to stable strings.

| Command | Core RPC | Notes |
| --- | --- | --- |
| `globalShares.list` | `ListGlobalShareMounts` | RPC supports `group_id`/`global_share_id` filters, but the UI always calls it unfiltered because the daemon derives share counts from the returned states (§5.2) |
| `globalShares.preview` | `AddGlobalShareMount` with `preview_only=true` | persists nothing; response `persisted:false, preview:true` |
| `globalShares.add` | `AddGlobalShareMount` with `skip_materialization` | default `false` (synchronous) with a 60 s Go-side budget |
| `globalShares.remove` | `RemoveGlobalShareMount` | `keep_manifests` default `false` |
| `globalShares.setOverride` | `SetGroupShareOverride` | `action ∈ {ENABLE, DISABLE, CLEAR}` |
| `storage.get` | `GetStorageConfig` | adds `mutation_allowed`/`mutation_blocked_reason` |
| `storage.validate` | `SetStorageConfig` with `validate_only=true` | persists nothing |
| `storage.set` | `SetStorageConfig` | blocked on remote daemons |
| `storage.reset` | `SetStorageConfig` with `reset_pool_dir`/`reset_cache_dir` | targets `["pool","cache"]` |

**Tri-state per-group override.** UI is a segmented control with three states derived from
`overridden` + `enabled`: *Inherited* (`overridden == false`; sends `CLEAR`), *Forced on*
(`overridden && enabled`; `ENABLE`), *Forced off* (`overridden && !enabled`; `DISABLE`). A plain
checkbox is forbidden because an unchecked box cannot distinguish "inherit default" from "force
off". For `tier == SELF` the control renders locked at *Inherited* with the copy "Personal
(Tier 0) groups never receive global folders"; Go additionally rejects `ENABLE`/`DISABLE` for
SELF: it calls the existing `daemon.Client.GetGroup` first and returns
`tier_self_override_forbidden` without invoking `SetGroupShareOverride` (core also rejects it;
both layers keep the invariant, and `CLEAR` is always allowed).

**Two-step add.** `globalShares.preview` → a per-group outcome table (`state`, `exclusion_reason`,
`effective_visibility`, warnings) rendered as a review step; commits only after the user
confirms. Commit uses `skip_materialization=false` so the returned states are real; the Go call
has a 60 s budget. On timeout the handler re-lists the share with a fresh short context and
returns `timed_out: true` plus the recovered states (§5.2); the UI shows PENDING rows and polls.
The dialog copy warns that materializing indexes the folder in every eligible group and can take
a while.

**Preview is a plan, not a materialization.** In `preview_only` the daemon builds every group
state with `state = PENDING` (`global_shares.go:735-750`); only `exclusion_reason`, `enabled` and
`effective_visibility` are meaningful. The review table must therefore render **"Will be
included" / "Excluded — <reason>"** derived from `enabled` + `exclusion_reason`, labelled
"Planned (not persisted)", and must never show a PENDING spinner as if indexing had started.

**Public groups require an explicit local opt-in.** `control.DecideGlobalShareForGroup`
(`global_share_policy.go:77-80`) excludes `GROUP_TIER_PUBLIC` unless the user's **local override**
is `true`; no group-admin action or contract change is involved. The review and per-group UI must
say so and offer the concrete action: switch that group to *Forced on* (sends `ENABLE`). The
two-step flow must not imply that adding the folder will make it active in public groups.

**Per-group state rendering.** `GlobalShareMaterializationState` and
`GlobalShareExclusionReason` are mapped in Go to strings plus canonical copy (§8.7 table).
`TIER_SELF` is permanent ("Personal groups never receive global folders"); 
`TIER_PUBLIC_NOT_OPTED_IN` is the local opt-in path ("Public groups are off by default. Switch
this group to *Forced on* to share the folder here."), actionable from the same row;
`SHADOWED_BY_EXPLICIT_MOUNT` explains the manual mount at the same path ("An explicit mount for
this group already covers this path; remove it to let the global folder apply").
`PENDING` is never rendered as success: amber chip, spinner, "Indexing…", and the share's counts
show it in `pending_group_count`.

**Freshness.** Core M12 emits no event for global shares, so the client mandates refresh:
on `GroupsView` open, after every mutation, and a 20 s `Timer` while `GroupsView` is visible.
Go emits a local `globalShares.updated` event after mutations (useful to other views), but the
daemon remains the source of truth and is always re-read.

**`keep_manifests`.** Only in the advanced part of the removal confirmation, default `false`,
with the warning: "Keeping manifests leaves group catalog entries pointing at content this
client will stop seeding. Only do this if another member seeds it." `false` (default) triggers
`MANIFEST_REVOKE` per active group in the daemon; the response's `revoked_group_count` is shown.
Removal can also **abort**: the daemon revokes every manifest first and returns an error with
nothing changed if one revoke fails (`global_shares.go:910-919`). The UI needs that error state:
"Removal was cancelled because a group manifest could not be revoked. Nothing was removed.
Refresh and retry; if it persists, check the group's state." On success, reload the share list;
the response's `groups` rows are tombstones (empty names/manifests) and must not be rendered.

**Provenance.** `ShareMountInfo.origin` and `global_share_id` reach the client JSON via the
extended `ShareMountDTO`; derived mounts are labeled "From global folder “<title>”".
**A derived mount row never offers "Remove".** Removing a global share affects **every** group,
so the row offers two scoped actions instead: *Disable in this group* (`DISABLE` override, the
daemon's own recommendation at `grpc_server.go:1087-1091`) and *Manage global folder* (navigate
to that share in the Global Shared Folders section, where removal lives). `shares.remove` on a
GLOBAL-origin mount is rejected with code `derived_mount`; the guard is implemented before the
RPC (`ListShareMounts(group_id)`, all groups when empty) and the core's `FailedPrecondition`
covers the race if the mount changes between the list and the remove.
`shares.list` is called without `group_id` in the global-folder view to list every derived mount
(core returns all mounts when `group_id` is empty).

**Storage panel.** Separate pool and cache pickers (`QtQuick.Dialogs.FolderDialog`), each row
showing active vs configured path, `exists/writable/managed/foreign_store_uuid`, free/total/used,
`tracked_bytes` for the pool, and any per-path `error`. `validate_only` runs before any persist;
`reset_*` restores defaults; `restart_required` renders a persistent banner ("Configured paths
differ from the running daemon. Restart peerpolisd to apply."); `data_dir_read_only` renders the
data dir and manifests rows as read-only; `foreign_store_uuid` and `managed == false` refusals
are explained (foreign store: "This folder belongs to a different PeerPolis store (UUID …)";
unmanaged: "This folder is not managed by this store; GC will refuse to sweep it");
`detached_lease_bytes` and `warnings[]` are surfaced verbatim.

Two guards the plan previously missed:

1. **Paths are not moved.** `SetStorageConfig` only rewrites `config.toml`; existing pool files
   and leases stay in the old directory and become *detached* (the daemon's own warning lists
   the byte count). The Apply confirmation must say so **before** persisting: "This changes the
   configured location only. Existing files are not moved. After restart, data in the old folder
   is reported as detached leases and storage GC will not sweep it." Surfacing
   `detached_lease_bytes` only afterwards is too late.
2. **`reset_*` and an explicit path are mutually exclusive** in `SetStorageConfig` and are
   rejected by the daemon. The Go handler must reject a request carrying both (and an empty
   no-change request) with `invalid_argument` before the RPC, rather than relying on a
   provider-specific message.

**Remote-daemon hard guard:** if the connected daemon is not local (`unix://` or loopback host),
`storage.set`/`storage.reset` are disabled in the UI and rejected in Go with
`storage_remote_daemon`; `storage.validate` stays available because it is read-only (the daemon's
dry run creates nothing). The same guard blocks `globalShares.add` (paths are on the daemon host)
while keeping `list`, `preview` (read-only), `remove` and `setOverride` available. This is a
**heuristic**:
a daemon reached through an SSH/port-forward tunnel appears as `127.0.0.1` and will be treated as
local. The UI copy must therefore say "paths belong to the connected daemon" (not "this
computer"), and the client must not claim to verify the daemon's host.

**Rejected:** optimistic UI on mutations (PENDING would look like success); a boolean per-group
toggle (cannot express inheritance); routing derived-mount removal to `shares.remove` (would
delete only the derived row, leaving the global share to re-materialize); removing a global share
from a per-group derived-mount row (silently affects every group).

### D9 — Debrid provider configuration UX

**Chosen:** a dedicated "Debrid Providers" card in `AddonsView.qml`, inserted **after** the
"Local Subprocess Search Plugins" card (currently ends ≈ line 814) and **before** the "Live Test
Query" card (starts ≈ line 816). Providers are not part of the `addons.reorder` priority list
(that list is for external search providers); they have their own `priority_order`.

- Per provider: kind (`Real-Debrid`, `TorBox`, `AllDebrid`, `Generic compatible`), display name,
  token (password field), enabled switch, priority up/down, `Test` button, remove, and a fixed
  non-editable line "Reciprocal seeding is always on".
- Generic adapter: `base_url` required; for the three known kinds `base_url` is an advanced
  optional override (useful for self-hosted/proxy setups and tests).
- **Base-URL guard (SSRF/credential exfiltration).** On save and on every request the adapter
  requires `https` (plain `http` only for loopback hosts and only when
  `PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID=1` is set for tests) and rejects embedded userinfo,
  query strings, fragments and non-absolute URLs — the same policy the daemon applies to `https_url`
  (`debrid_ingest.go:1942-1979`). A `generic` provider pointed at an arbitrary host receives the
  user's token, so the card must show the exact host being contacted. Provider HTTP clients set
  `CheckRedirect` to reject a redirect to a different host (or more than 3 hops), so a provider
  cannot bounce the `Authorization` header through a third party.
- The same card shows the capability banner when `daemonCapabilities.debrid.supported == false`.
- Live Test (`debrid.test`): validates the account/token (account label, plan, expiry) and,
  when an `info_hash` is supplied, checks instant availability **without downloading payload**.
  Without a hash the button is "Test account"; with a Tier 4 candidate from the current Sources
  list it is "Test account + cache". Hermetic tests use `httptest` fixtures only.
- `account_label`, `plan` and `expires_at_unix` are **provider-optional**; an adapter that cannot
  report a field returns it empty rather than fabricating one (TorBox and AllDebrid do not expose
  the same account fields as Real-Debrid).
- Instant-cache-only: providers are only asked about torrents; no provider-side download/uncache
  endpoints are called, and nothing is added to a provider's account without an explicit user
  handoff during playback. Adapters that would have to add the magnet to the account to answer an
  availability query declare `SupportsInstantCheck=false` and are not queried during resolution
  or Live Test (D2).
- **Privacy disclosure in the card:** "Checking instant availability sends torrent info hashes to
  the provider." The UI must not imply the check is local.

**Secret masking rule for the UI.** The token is write-only: never rendered after save, never
returned in `debrid.providers.list`, never copied to the clipboard. The card shows
`Saved ••••<last4>` and a "Replace token" action; clearing the field keeps the current token.
Errors from providers are mapped to categories (`provider_auth`, `provider_rate_limited`,
`provider_unavailable`) and never echo response bodies.

**Rejected:** a separate Settings section (provider priority and enablement belong with the other
source providers; Settings already has 13 cards); reusing the addons priority list (different
lifecycle, different failure modes, and reordering would interleave Debrid with trackers).

### D10 — Phase/commit boundaries

| Area | P1 | P2 |
| --- | --- | --- |
| Proto/stubs/`.synced-from` | yes (commit 1) | none |
| Capability probe + status + C-ABI `code` | yes | consumed |
| `daemon.Client` new files | `debrid.go`, `transfers.go`, `capabilities.go` | `global_shares.go`, `storage_config.go` |
| `app/router.go` | wiring + cases | cases (sequential edit) |
| `app/social.go` | **untouched** | provenance DTO + `shares.remove` guard |
| `settings.json` schema | `debrid`, playback/network fields | none |
| SQLite | `007` | none |
| QML | `AddonsView`, `SourcesPanel`, `SettingsView` (playback/auto-cache) | `GroupsView`, `SettingsView` (storage), 2 new components |
| C++ | `audio_controller`, `core_bridge` capability props | none (command bus already generic) |

**What P1 must not break if P2 slips:** `shares.list`/`shares.add`/`shares.remove` payloads and
behavior; `GroupsView.qml`; any `settings.*` key semantics; `daemon.status` field meanings
(additive only); the C-ABI symbol set and `ABIVersion`.

### D11 — Telemetry and event strategy

**Chosen:** `WatchTransfers` (streaming) is the primary source for Debrid/prefetch readiness and
loading state; `GetTransferStatus` is the reconciler.

- One long-lived `WatchTransfers` stream owned by the Go core (`daemon.TransferWatcher`, emitting
  through the existing `ClientOptions.OnEvent` callback), started lazily with the first Debrid
  handoff, prefetch open, or album-cache warm. **It watches all source kinds** (empty
  `source_kinds`), because `peerpolisd` registers group streams (`PEERPOLIS_GROUP`,
  `streamer.go:348`) and external swarm streams (`EXTERNAL_TORRENT`, `external_public.go:572`)
  with the same tracker; filtering to `DEBRID_HYBRID` would hide readiness and progress for the
  non-Debrid Tier 4 prefetch path that M11 also ships. `min_interval_ms = 750`. The stream is
  bound to the router's root context, cancelled in `Router.Stop`, and restarted with 1 s→15 s
  backoff after a disconnect or stream error.
- On watcher start/reconnect: one `GetTransferStatus{}` (no filters) to seed the snapshot, then
  stream deltas. `TRANSFER_EVENT_KIND_SNAPSHOT` and `ENDED` are handled
  explicitly; a missing transfer id triggers a one-shot `GetTransferStatus{transfer_id}` before
  being reported as lost.
- `codes.Unimplemented` may surface on the first `Recv` of the watch stream (not only at open);
  the watcher maps it to `FeatureTransfers == false`, stops without retry loops, and leaves
  prefetch working with `warm_state = "resolved"`-only readiness.
- C-ABI event `debrid.transfer.updated`, payload = the `TransferStatus` projection (snake_case,
  no secrets) plus `event_kind`. Emitted on state change always, and at most once per second for
  pure progress. The client-side `TransferTelemetry` keeps the latest snapshot per transfer so
  M12 can render it without new plumbing.
- Prefetch readiness uses the same snapshot, keyed by `transfer_id` from `stream.prefetch`; the
  Debrid loading state in `SourcesPanel` uses the candidate's `delivery` plus the snapshot.
- `debrid.transfers` works before any event has been seen: if the watcher is not running it
  starts it and performs one `GetTransferStatus{}` synchronously so the response is never a
  misleading empty list.
- M12 consumption: `debrid.transfers` (snapshot list) + `debrid.transfer.updated` events +
  existing `CoreBridge.coreEvent` routing. M11 exports the data and exposes C++ properties
  (`prefetchActive`, `prefetchReadyBytes`, `prefetchTrackTitle`); M12 adds buffering text,
  popovers and badges without touching the Go contract.

**Rejected:** polling `GetTransferStatus` from QML (business logic in the UI and chatty);
per-playback `WatchTransfers` streams (multiplicity, leaks, no ordering across transfers).

---

## 3. Contract inventory

Everything below is copied verbatim from `../peerpolis/proto/peerpolis/v1/api.proto` at
`13e4928167b39a8b8f58ce0b51c807bd95b85804`. The client consumes exactly these messages. No RPC
or field outside this list may be used; if a required capability is missing, the executor writes
a **core-side diff proposal** as a separate note and stops — never a client-side invention.

### 3.1 Service declarations (9 RPCs consumed by this milestone)

```protobuf
  // Milestone 11: Debrid-to-swarm ingestion & live transfer telemetry
  rpc OpenDebridPublicStream(OpenDebridPublicStreamRequest) returns (OpenDebridPublicStreamResponse);
  rpc GetTransferStatus(GetTransferStatusRequest) returns (GetTransferStatusResponse);
  rpc WatchTransfers(WatchTransfersRequest) returns (stream TransferStatusEvent);

  // Milestone 12: Global shared folders & storage path configuration
  rpc AddGlobalShareMount(AddGlobalShareMountRequest) returns (AddGlobalShareMountResponse);
  rpc ListGlobalShareMounts(ListGlobalShareMountsRequest) returns (ListGlobalShareMountsResponse);
  rpc RemoveGlobalShareMount(RemoveGlobalShareMountRequest) returns (RemoveGlobalShareMountResponse);
  rpc SetGroupShareOverride(SetGroupShareOverrideRequest) returns (SetGroupShareOverrideResponse);
  rpc GetStorageConfig(GetStorageConfigRequest) returns (GetStorageConfigResponse);
  rpc SetStorageConfig(SetStorageConfigRequest) returns (SetStorageConfigResponse);
```

Already-consumed RPCs reused unchanged: `ListShares` / `AddShareMount` / `RemoveShareMount`,
`InspectExternalTorrent`, `OpenExternalPublicStream`.

### 3.2 Milestone 11 messages (verbatim)

```protobuf
enum TransferState {
  TRANSFER_STATE_UNSPECIFIED = 0;
  TRANSFER_STATE_BUFFERING = 1;
  TRANSFER_STATE_STREAMING = 2;
  TRANSFER_STATE_DOWNLOADING = 3;
  TRANSFER_STATE_SEEDING = 4;
  TRANSFER_STATE_COMPLETED = 5;
  TRANSFER_STATE_ERROR = 6;
}

enum TransferSourceKind {
  TRANSFER_SOURCE_KIND_UNSPECIFIED = 0;
  TRANSFER_SOURCE_KIND_PEERPOLIS_GROUP = 1;
  TRANSFER_SOURCE_KIND_EXTERNAL_TORRENT = 2;
  TRANSFER_SOURCE_KIND_DEBRID_HYBRID = 3;
}

message TransferStatus {
  string transfer_id = 1;
  string group_id = 2;
  string pieces_root = 3;          // Lowercase 64-char hex; empty when unknown
  string info_hash = 4;            // Canonical lowercase hex (40-char v1 or 64-char v2)
  int32 file_index = 5;
  string file_path = 6;
  TransferSourceKind source_kind = 7;
  TransferState state = 8;
  uint64 bytes_downloaded = 9;
  uint64 total_bytes = 10;
  uint64 buffer_ready_bytes = 11;
  uint64 download_bps = 12;
  uint64 upload_bps = 13;
  uint32 seeders = 14;
  uint32 peers = 15;
  string error_message = 16;       // Sanitized; never raw URLs, paths, query strings, or headers
  int64 updated_at_ms = 17;
}

message OpenDebridPublicStreamRequest {
  string info_hash = 1;
  string magnet_uri = 2;
  repeated string trackers = 3;
  int32 file_index = 4;
  string file_path = 5;
  uint64 size_bytes = 6;
  string https_url = 7;
  string mime_type = 8;
  map<string, string> http_headers = 9;
}

message OpenDebridPublicStreamResponse {
  string transfer_id = 1;
  string info_hash = 2;
  int32 file_index = 3;
  string file_path = 4;
  uint64 size_bytes = 5;
  string mime_type = 6;
  string stream_url = 7;
  SwarmStats swarm_stats = 8;
  TransferStatus transfer = 9;     // Initial snapshot (usually TRANSFER_STATE_BUFFERING)
}

message GetTransferStatusRequest {
  string transfer_id = 1;          // Optional filters; all empty returns active/recent transfers
  string info_hash = 2;
  string pieces_root = 3;
}

message GetTransferStatusResponse {
  repeated TransferStatus transfers = 1;
}

enum TransferEventKind {
  TRANSFER_EVENT_KIND_UNSPECIFIED = 0;
  TRANSFER_EVENT_KIND_SNAPSHOT = 1;
  TRANSFER_EVENT_KIND_PROGRESS = 2;
  TRANSFER_EVENT_KIND_STATE_CHANGED = 3;
  TRANSFER_EVENT_KIND_ENDED = 4;
}

message TransferStatusEvent {
  TransferEventKind kind = 1;
  TransferStatus status = 2;
  int64 timestamp_ms = 3;
}

message WatchTransfersRequest {
  string transfer_id = 1;          // Optional filters; empty watches all active/recent transfers
  string info_hash = 2;
  string pieces_root = 3;
  repeated TransferSourceKind source_kinds = 4;
  uint32 min_interval_ms = 5;      // 0 = server default 250ms; clamped to [50, 5000]
}
```

### 3.3 Milestone 12 messages (verbatim)

```protobuf
enum ShareMountOrigin {
  SHARE_MOUNT_ORIGIN_UNSPECIFIED = 0;
  SHARE_MOUNT_ORIGIN_EXPLICIT = 1;   // Registered for one group via AddShare/AddShareMount
  SHARE_MOUNT_ORIGIN_GLOBAL = 2;     // Materialized from a global_share_mounts row
}

enum GlobalShareMaterializationState {
  GLOBAL_SHARE_MATERIALIZATION_STATE_UNSPECIFIED = 0;
  GLOBAL_SHARE_MATERIALIZATION_STATE_PENDING = 1;    // Eligible, not yet indexed/seeded
  GLOBAL_SHARE_MATERIALIZATION_STATE_ACTIVE = 2;     // Derived mount + MANIFEST_PUBLISH live
  GLOBAL_SHARE_MATERIALIZATION_STATE_EXCLUDED = 3;   // Not eligible (tier/override/shadowed)
  GLOBAL_SHARE_MATERIALIZATION_STATE_ERROR = 4;      // Last attempt failed; auto-retried
}

enum GlobalShareExclusionReason {
  GLOBAL_SHARE_EXCLUSION_REASON_UNSPECIFIED = 0;
  GLOBAL_SHARE_EXCLUSION_REASON_NONE = 1;
  GLOBAL_SHARE_EXCLUSION_REASON_TIER_SELF = 2;
  GLOBAL_SHARE_EXCLUSION_REASON_TIER_PUBLIC_NOT_OPTED_IN = 3;
  GLOBAL_SHARE_EXCLUSION_REASON_DISABLED_BY_OVERRIDE = 4;
  GLOBAL_SHARE_EXCLUSION_REASON_SHADOWED_BY_EXPLICIT_MOUNT = 5;
  GLOBAL_SHARE_EXCLUSION_REASON_POLICY_VIOLATION = 6;
  GLOBAL_SHARE_EXCLUSION_REASON_NOT_A_MEMBER = 7;
  GLOBAL_SHARE_EXCLUSION_REASON_PROTECTED_PATH = 8;
}

// Deliberately an action enum: a bare bool defaulting to false would silently disable.
enum GroupShareOverrideAction {
  GROUP_SHARE_OVERRIDE_ACTION_UNSPECIFIED = 0;   // Rejected with InvalidArgument
  GROUP_SHARE_OVERRIDE_ACTION_ENABLE = 1;
  GROUP_SHARE_OVERRIDE_ACTION_DISABLE = 2;
  GROUP_SHARE_OVERRIDE_ACTION_CLEAR = 3;         // Delete override, return to default
}

message GlobalShareMountInfo {
  string global_share_id = 1;
  string local_path = 2;
  string title = 3;
  bool request_proactive_seed = 4;
  int64 created_at = 5;
  int64 updated_at = 6;
  int64 last_indexed_at = 7;
  uint32 active_group_count = 8;
  uint32 pending_group_count = 9;
  uint32 error_group_count = 10;
  uint32 excluded_group_count = 11;
}

message GlobalShareGroupState {
  string global_share_id = 1;
  string group_id = 2;
  string group_name = 3;
  GroupTier tier = 4;
  bool enabled = 5;                  // Effective desired state
  bool overridden = 6;               // group_share_overrides row exists
  GlobalShareExclusionReason exclusion_reason = 7;
  GlobalShareMaterializationState state = 8;
  SwarmVisibility effective_visibility = 9;
  string manifest_id = 10;
  string derived_mount_id = 11;
  string last_error = 12;            // Sanitized
  int64 materialized_at = 13;
  int64 updated_at = 14;
  string warning = 15;               // e.g. cross-group public-bridge collision
}

message AddGlobalShareMountRequest {
  string local_path = 1;
  string title = 2;
  bool request_proactive_seed = 3;
  bool preview_only = 4;             // Policy + planned visibility only; nothing persisted
  bool skip_materialization = 5;     // false = reconcile synchronously before returning
}
message AddGlobalShareMountResponse {
  GlobalShareMountInfo share = 1;
  repeated GlobalShareGroupState groups = 2;
  repeated string warnings = 3;
  bool persisted = 4;
}

message ListGlobalShareMountsRequest {
  string global_share_id = 1;        // Optional filter
  string group_id = 2;               // Optional: restrict group states to one group
}
message ListGlobalShareMountsResponse {
  repeated GlobalShareMountInfo shares = 1;
  repeated GlobalShareGroupState groups = 2;
}

message RemoveGlobalShareMountRequest {
  string global_share_id = 1;
  string local_path = 2;             // Alternative identifier
  bool keep_manifests = 3;           // false (default) = MANIFEST_REVOKE per active group
}
message RemoveGlobalShareMountResponse {
  GlobalShareMountInfo removed_share = 1;
  repeated GlobalShareGroupState groups = 2;
  uint32 revoked_group_count = 3;
}

message SetGroupShareOverrideRequest {
  string global_share_id = 1;
  string group_id = 2;
  GroupShareOverrideAction action = 3;
}
message SetGroupShareOverrideResponse {
  GlobalShareGroupState group = 1;
  bool manifest_revoked = 2;
  bool manifest_published = 3;
}

enum StoragePathKind {
  STORAGE_PATH_KIND_UNSPECIFIED = 0;
  STORAGE_PATH_KIND_DATA_DIR = 1;
  STORAGE_PATH_KIND_POOL_DIR = 2;
  STORAGE_PATH_KIND_CACHE_DIR = 3;
  STORAGE_PATH_KIND_MANIFESTS_DIR = 4;
}

message StoragePathInfo {
  StoragePathKind kind = 1;
  string path = 2;
  string default_path = 3;
  bool exists = 4;
  bool writable = 5;
  uint64 free_bytes = 6;
  uint64 total_bytes = 7;
  uint64 used_bytes = 8;             // total - free
  uint64 tracked_bytes = 9;          // Daemon-tracked bytes (pool leases for POOL_DIR)
  string error = 10;
  bool managed = 11;                 // Marker present and owned by this store
  string foreign_store_uuid = 12;    // Non-empty => directory belongs to another store
}

message GetStorageConfigRequest {}
message GetStorageConfigResponse {
  StoragePathInfo data = 1;
  StoragePathInfo pool = 2;
  StoragePathInfo cache = 3;
  StoragePathInfo manifests = 4;
  string config_path = 5;
  string active_pool_dir = 6;
  string active_cache_dir = 7;
  string configured_pool_dir = 8;
  string configured_cache_dir = 9;
  bool restart_required = 10;
  bool data_dir_read_only = 11;      // Always true: data_dir requires a relaunch
  repeated string warnings = 12;
  uint64 detached_lease_bytes = 13;
  string store_uuid = 14;
}

message SetStorageConfigRequest {
  string pool_dir = 1;               // Empty = unchanged (absolute path)
  string cache_dir = 2;
  bool reset_pool_dir = 3;           // Mutually exclusive with pool_dir
  bool reset_cache_dir = 4;
  bool create_if_missing = 5;        // false = target must already exist
  bool validate_only = 6;            // Validate + report, persist nothing
}
message SetStorageConfigResponse {
  GetStorageConfigResponse config = 1;
  bool persisted = 2;
  repeated string warnings = 3;
}
```

### 3.4 Existing messages consumed unchanged (verbatim)

```protobuf
message ShareMountInfo {
  string mount_id = 1;
  string local_path = 2;
  string group_id = 3;
  bool request_proactive_seed = 4;
  SwarmVisibility swarm_visibility = 5;
  string info_hash_v2_hex = 6;
  string info_hash_v1_hex = 7;
  int64 last_indexed_at = 8;
  ShareMountOrigin origin = 9;      // Milestone 12: EXPLICIT or GLOBAL (derived)
  string global_share_id = 10;      // Empty unless origin == GLOBAL
}

message ListSharesRequest {
  string group_id = 1;
}

message ListSharesResponse {
  repeated ShareMountInfo mounts = 1;
  repeated CatalogManifestSummary manifests = 2;
}

message RemoveShareMountRequest {
  string group_id = 1;
  string mount_id = 2;    // Either mount_id or local_path must be set
  string local_path = 3;
  bool revoke_manifest = 4;
}

message RemoveShareMountResponse {
  ShareMountInfo removed_mount = 1;
  bool manifest_revoked = 2;
  repeated string warnings = 3;     // Milestone 12: e.g. path is also a registered global share
}

message InspectExternalTorrentRequest {
  string magnet_uri = 1;
  string info_hash = 2;
  repeated string trackers = 3;
  uint32 timeout_ms = 4;
}

message ExternalTorrentFile {
  int32 file_index = 1;
  string path = 2;
  uint64 size_bytes = 3;
}

message InspectExternalTorrentResponse {
  string info_hash = 1;
  string torrent_name = 2;
  repeated ExternalTorrentFile files = 3;
}

message SwarmStats {
  uint32 seeders = 1;
  uint32 leechers = 2;
  uint32 peers = 3;
}

message OpenExternalPublicStreamRequest {
  string magnet_uri = 1;
  string info_hash = 2;
  repeated string trackers = 3;
  int32 file_index = 4;
}

message OpenExternalPublicStreamResponse {
  string info_hash = 1;
  int32 file_index = 2;
  string file_path = 3;
  uint64 size_bytes = 4;
  string mime_type = 5;
  string stream_url = 6;
  SwarmStats swarm_stats = 7;
}
```

Note on `GroupTier` / `SwarmVisibility`: consumed from `core.proto` (`GROUP_TIER_SELF|DYADIC|
PRIVATE|PUBLIC`, `SWARM_VISIBILITY_ISOLATED|HYBRID_RECIPROCAL|PUBLIC_OPEN`). The client maps
them to strings via the existing `daemon.Format*` helpers and adds `FormatGroupTier`.

### 3.5 New `daemon.Client` methods (Go signatures)

```go
// go/internal/daemon/debrid.go (P1)
func (c *Client) OpenDebridPublicStream(ctx context.Context, req *pbv1.OpenDebridPublicStreamRequest) (*pbv1.OpenDebridPublicStreamResponse, error)
func (c *Client) GetTransferStatus(ctx context.Context, req *pbv1.GetTransferStatusRequest) (*pbv1.GetTransferStatusResponse, error)
func (c *Client) WatchTransfers(ctx context.Context, req *pbv1.WatchTransfersRequest) (pbv1.DaemonService_WatchTransfersClient, error)
// ErrFeatureUnsupported is returned (wrapped) when the probe or the call reports codes.Unimplemented.

// go/internal/daemon/capabilities.go (P1)
func (c *Client) Capabilities() Capabilities
func (c *Client) SupportsFeature(ctx context.Context, f Feature) bool   // cache read; probes once if this session is unprobed
// SupportsExternalStreams() is a pure cache read (no I/O) because it is called from resolver hot paths.
func (c *Client) SupportsExternalStreams() bool                         // cache read; replaces the constant

// go/internal/daemon/global_shares.go (P2)
func (c *Client) AddGlobalShareMount(ctx context.Context, req *pbv1.AddGlobalShareMountRequest) (*pbv1.AddGlobalShareMountResponse, error)
func (c *Client) ListGlobalShareMounts(ctx context.Context, req *pbv1.ListGlobalShareMountsRequest) (*pbv1.ListGlobalShareMountsResponse, error)
func (c *Client) RemoveGlobalShareMount(ctx context.Context, req *pbv1.RemoveGlobalShareMountRequest) (*pbv1.RemoveGlobalShareMountResponse, error)
func (c *Client) SetGroupShareOverride(ctx context.Context, req *pbv1.SetGroupShareOverrideRequest) (*pbv1.SetGroupShareOverrideResponse, error)

// go/internal/daemon/storage_config.go (P2)
func (c *Client) GetStorageConfig(ctx context.Context) (*pbv1.GetStorageConfigResponse, error)
func (c *Client) SetStorageConfig(ctx context.Context, req *pbv1.SetStorageConfigRequest) (*pbv1.SetStorageConfigResponse, error)
```

Conventions (match existing files): no internal deadlines except where this plan says so;
validation errors returned unwrapped as `errors.New`; handler boundary wraps with
`fmt.Errorf("<command>: %w", err)`; `codes.Unimplemented` maps to `ErrFeatureUnsupported` with
the feature and the daemon version/address in the message (never a semver comparison).

---

## 4. Preload audit (D5 first deliverable)

Scope: `ui/cpp/audio_controller.{h,cpp}` at `a9e6e6c`, plus the two backend implementations.
This is the complete inventory of what the shipped gapless preload already provides. It is the
basis for extending it rather than replacing it (D5).

### 4.1 Component map

| Element | Location | Behavior |
| --- | --- | --- |
| `PreloadState {Idle, Resolving, Ready}` | `audio_controller.h:323-327` | Three-state machine; a single prefetch is in flight at a time. |
| `m_preloadState`, `m_preloadToken`, `m_preloadedTrack`, `m_preloadedCandidate`, `m_preloadedUrl`, `m_pendingPreload*ReqId` | `audio_controller.h:438-446` | All state for the machine; the token is a `quint64` guard against stale replies. |
| `nextTrackPreloadRequested(QVariantMap, quint64)` | `audio_controller.h:308` (emit `cpp:1596`) | Test/observability hook; emitted immediately before the resolve call. |
| Position hook | `cpp:152-157` | Every backend `positionChanged` calls `updateScrobbleProgress`, `maybeTriggerGaplessPreload(pos)`, `updateCrossfadeForPosition(pos)`. |
| `maybeTriggerGaplessPreload(qint64)` | `cpp:1551-1603` | The entire trigger policy (gates, threshold, token, resolve request). |
| `invalidatePreload()` | `cpp:1605-1617` | Token bump + state reset + clears the backend's next source. Called from ~20 sites. |
| `applyPreloadedStream(token, candidate)` | `cpp:1402-1423` | Validates token/state, stores candidate+URL, state `Ready`, and calls `backend->setNextSource(url)` **only** when `crossfadeSec <= 0 && gaplessEnabled && backend->supportsGapless()`. |
| `onBackendGaplessTransitioned(QUrl)` | `cpp:1619-1678` | Commit path: matches the transitioned URL, advances queue pointers, applies metadata, emits track/position changes, resets lyrics/history/scrobble. Only fires for backends that report gapless transitions. |
| Reply routing | `cpp:2382-2437` | `stream.resolve` reply → if `best` empty → `Idle`; if `stream_url` empty or `tier >= 4` → `stream.openCandidate` with up to 2 fallbacks; else `applyPreloadedStream`. `stream.openCandidate` reply → `applyPreloadedStream`. |
| Queue peek | `cpp:1531-1545` | `repeat one` → current track; manual queue head; else next in `m_playOrder`; else `repeat all` → first. |
| Backend capabilities | `mpv_backend.h:21-22` (`supportsGapless=true`, `supportsCrossfade=true`); `qt_multimedia_backend.h:16-17` (`supportsGapless=false`, `supportsCrossfade=true`) | |
| Settings source | `cpp:238-239` (`applyPlaybackSettingsMap`: `gapless_enabled`) and the crossfade property | Prefetch behavior changes with the user's gapless/crossfade settings. |

### 4.2 What it actually provides, per backend and setting

| Condition | Resolution warmed? | Bytes warmed? | Backend handoff? |
| --- | --- | --- | --- |
| `libmpv`, `gapless_enabled=true`, `crossfade=0` | Yes, Tiers 1–3 only | Only in so far as mpv starts reading the `next` URL; the client itself never fetches bytes | Yes (`setNextSource`) |
| `libmpv`, `crossfade>0` | Yes, Tiers 1–3 only | Same as above | No `setNextSource` (crossfade path drives `advanceNext`) |
| `QtMultimedia`, `crossfade=0` | **No** — the gate at `cpp:1558-1562` returns before anything happens | No | No |
| `QtMultimedia`, `crossfade>0` | Yes, Tiers 1–3 only | No | No (Qt backend has no next-source API) |
| Party mode active | **No** (`cpp:1552-1554`) | No | No |

Two further limits are structural, not settings-dependent:

1. The preload resolve request at `cpp:1599-1601` contains **only** `track`. It does not send
   `include_external`, so `StreamResolver.Resolve` never queries Tier 4 (see `resolver.go`
   step 11: `IncludeExternal == nil` + daemon connected + candidates present → no external
   query). Debrid/external candidates can therefore never be preloaded.
2. For Tiers 1–3 the daemon materializes a stream URL during `Resolve`
   (`daemon.BuildStreamURL`), so `best.stream_url` is already non-empty. The client never calls
   `OpenExternal*`/`OpenCandidate` for it, and no HTTP GET is issued. peerpolisd starts pulling
   bytes only when the URL is first read. **The shipped preload warms resolution and, on mpv,
   hands the URL to the player; it does not warm network bytes by itself.**

What it does provide, and which the extension must keep:

- Single-flight with a monotonic token; every stale reply is discarded by
  `token != m_preloadToken || state != Resolving` (`cpp:1403-1406`, `2385`, `2431`).
- Cancellation at every mutation point: `invalidatePreload()` is called from play/stop/seek,
  queue add/remove/reorder/clear/jump, track activation, backend change, gapless toggle, party
  mode changes, crossfade changes and source selection (`cpp:385, 536, 552-560, 577, 689, 760,
  782, 888, 974, 983, 992, 1003, 1012, 1022, 1039, 1052, 1082, 1106, 1377, 1471`).
- Queue semantics including shuffle order, manual queue and repeat modes.
- Backend-agnostic commit for gapless (`onBackendGaplessTransitioned`) with correct queue
  advancement and history/scrobble side effects.
- Failure tolerance: an empty resolve or open result returns the machine to `Idle` without
  touching playback.

### 4.3 Gaps against UI M11 requirements

| M11 requirement | Shipped state | Gap |
| --- | --- | --- |
| Trigger ≈20 s before EOF | 15 s (or crossfade+3 s) | Threshold constant and formula |
| Works with gapless/crossfade off | Requires one of them | Gate must be decoupled |
| Works on both backends | QtMultimedia + crossfade 0 never prefetches | Same decoupling; readiness must exist without `setNextSource` |
| Warms external/Debrid streams | Impossible (`include_external` absent) | New request path through Go |
| Network-aware (offline/metered) | No policy awareness in C++ | Delegate to Go (`NetworkPolicy` lives there) |
| Cancels on skip/queue/seek | Token invalidated locally; no Go cancellation | New `stream.prefetch.cancel` |
| TTL for warmed-but-unplayed | None | Go registry TTL + daemon idle reaper |
| Readiness telemetry | None | `TransferStatus` snapshot exposed |

### 4.4 Extension design (one state machine, three added capabilities)

The machine, token, signal and commit path stay. The delta is:

1. **Trigger** (`maybeTriggerPrefetch`, renaming `maybeTriggerGaplessPreload`):
   - Remove the `wantGapless || wantCrossfade` requirement.
   - `leadMs = max(20_000, crossfadeSec > 0 ? round(crossfadeSec*1000)+3000 : 0)`;
     `threshold = durMs > 40_000 ? durMs - leadMs : durMs / 2`.
   - Party mode stays excluded. `gapless_handoff` is computed exactly as the old `setNextSource`
     condition (gapless on + backend supports + no crossfade).
2. **Request**: replace the direct `stream.resolve` + `stream.openCandidate` chain with one
   `stream.prefetch` call (§5.1). Keep emitting `nextTrackPreloadRequested(track, token)` before
   the call so existing tests and observers keep working.
3. **Reply handling**: the command replies immediately with `accepted`/`warm_state`. Two paths
   then exist:
   - The immediate reply (keyed by `m_pendingPrefetchReqId` + token) stores the initial `warm`
     block and keeps the machine `Resolving`; a refusal (`accepted:false`) returns it to `Idle`.
   - `CoreBridge::prefetchUpdated(payloadJson)` → `AudioController::applyPrefetchUpdate(...)`
     checks `request_token == m_preloadToken && state == Resolving`. `warm_state:"ready"` with
     `gapless_handoff` → `applyPreloadedStream(token, candidate)` (unchanged commit semantics);
     otherwise the `warm` block updates the read-only properties and the machine becomes
     `Ready` without `setNextSource`; `error`/`expired`/`lost` → `Idle`.
   - If no update arrives within 30 s, the machine bumps `m_preloadToken` and returns to `Idle`
     (guard against a lost event or a dead daemon); the late event is then ignored by the token
     check.
4. **Cancellation**: `invalidatePreload(bool preserveWarmEntry = false)` additionally fires
   `stream.prefetch.cancel {request_token}` when the previous state was `Resolving`/`Ready` and
   the entry is not being consumed (D5). `activateTrack`/`advanceNext` compute
   `preserveWarmEntry = tracksMatch(incoming, m_preloadedTrack)` before clearing state.
5. **Queue kind**: add `m_queueKind` (`"context"|"radio"|"manual"`), set in
   `startContextTracks` (`"context"`), `startRadioQueue` (`"radio"`), and when a manual queue
   entry exists (`"manual"`); `party` is never reported because the machine is disabled there.
   No QML signature changes are required — `playTrackList` remains the only context entry point.

New read-only state (data only in M11; M12 renders it):

```cpp
Q_PROPERTY(bool prefetchActive READ prefetchActive NOTIFY prefetchChanged)
Q_PROPERTY(QString prefetchTrackTitle READ prefetchTrackTitle NOTIFY prefetchChanged)
Q_PROPERTY(qint64 prefetchReadyBytes READ prefetchReadyBytes NOTIFY prefetchChanged)
Q_PROPERTY(qint64 prefetchTotalBytes READ prefetchTotalBytes NOTIFY prefetchChanged)
Q_PROPERTY(bool prefetchReady READ prefetchReady NOTIFY prefetchChanged)
```

### 4.5 What must not change

- The `nextTrackPreloadRequested(QVariantMap, quint64)` signal signature and emission point.
- `applyPreloadedStream(quint64, QVariantMap)` and `onBackendGaplessTransitioned` semantics,
  including the queue-pointer advancement on a backend-initiated transition.
- `invalidatePreload()` as the single cancellation choke point (its new default argument keeps
  every existing one-argument call site compiling and cancelling).
- `setSimulatedPositionMs`/`setSimulatedDurationMs`/`advanceSimulatedPlaybackMs`: tests rely on
  them to drive the trigger deterministically.

---

## 5. C-ABI command surface

The ABI is unchanged structurally: `MusicCoreCall(method, req_json)` returns
`{"ok":true,"data":…}` or `{"ok":false,"error":"…","code":"…"}`. `go/capi/bridge.go` is not
modified. `Envelope` gains `Code string \`json:"code,omitempty"\`` and
`EncodeErrorCode(code string, err error) []byte`; `EncodeError` keeps emitting no `code`, so
existing commands and tests are unaffected. C++ ignores `code` (no signal signature change);
codes exist for deterministic tests, Debug Mode, and future UI branching.

Enum normalization rule (all new projections): strip the protobuf prefix and emit the bare
constant (`TRANSFER_STATE_BUFFERING → "BUFFERING"`, `GROUP_TIER_PRIVATE → "PRIVATE"`,
`GLOBAL_SHARE_EXCLUSION_REASON_TIER_SELF → "TIER_SELF"`, `STORAGE_PATH_KIND_POOL_DIR →
"POOL_DIR"`). Unknown values map to `"UNSPECIFIED"`.

### 5.1 P1 commands

| Command | Request | Response `data` | Codes |
| --- | --- | --- | --- |
| `debrid.providers.list` | `{}` | `{providers:[Provider], debrid_enabled, prefer_debrid_over_swarm, supported, message}` | — (always succeeds; `supported` mirrors the `debrid` capability) |
| `debrid.providers.save` | `{id?, kind, name?, token?, base_url?, enabled?, priority_order?}` | `{provider:Provider}` | `invalid_argument` |
| `debrid.providers.remove` | `{id}` | `{removed:bool}` | `not_found` |
| `debrid.providers.toggle` | `{id, enabled}` | `{provider:Provider}` | `not_found` |
| `debrid.providers.reorder` | `{ids:[string]}` | `{providers:[Provider]}` | `invalid_argument` |
| `debrid.test` | `{provider_id, info_hash?, magnet_uri?, file_index?}` | `{success, provider_id, account_label, plan, expires_at_unix, latency_ms, instant_cache:{checked,cached,file_index,size_bytes,message}, error_code?, message?}` | `invalid_argument` (no daemon dependency — the provider is called directly) |
| `debrid.transfers` | `{transfer_id?}` | `{transfers:[Status], watcher_active, source_kinds:["PEERPOLIS_GROUP","EXTERNAL_TORRENT","DEBRID_HYBRID"]}` | `unsupported_daemon` |
| `stream.prefetch` | `{request_token, track, next_track, queue_kind, position_ms, duration_ms, gapless_handoff}` | `{request_token, accepted, reason?, queue_kind, warm:Warm}` (immediate; the opened candidate arrives through `prefetch.updated`) | `invalid_argument`, `policy_offline`, `policy_metered` |
| `stream.prefetch.cancel` | `{request_token}` | `{canceled:bool, transfer_id?}` | — |
| `stream.prefetch.status` | `{request_token?}` | `{entries:[Warm]}` | — |
| `cache.album` | `{album_key?, album_mbid?, artist_name?, album_title?, mode:"auto"\|"manual", tracks?:[TrackSpec]}` | `{album_key, queued, skipped_pinned, already_queued, state}` | `invalid_argument`, `policy_offline`, `policy_metered` |
| `cache.album.status` | `{album_key?}` | `{items:[{album_key,state,total_tracks,completed_tracks,failed_tracks,bytes_done,bytes_total,last_error,updated_at_unix}]}` | — |
| `cache.album.cancel` | `{album_key}` | `{canceled:bool}` | `not_found` |

`stream.prefetch` refusal reasons (`accepted:false`, command still `ok:true`): `policy_offline`,
`policy_metered`, `queue_excluded` (party or unknown kind), `same_track` (repeat-one),
`duplicate` (an open/warm entry already exists for the same `track_key`), `disabled`
(`playback.prefetch_enabled=false`), `daemon_offline`, `no_candidate` (nothing resolved at any
available tier). There is **no `unsupported` refusal**: a missing `debrid`/`transfers`/
`external_streams` capability only removes those candidates or the readiness telemetry, so
prefetch of a Tier 1–3 track must keep working on an older daemon. A refusal never emits
`policy_*` envelope errors; those codes are reserved for explicit commands. `stream.resolve`
always succeeds normally even when prefetch is off.

`stream.prefetch.cancel` cancels the **client-side** goroutine (inspect/open in flight) and drops
the registry entry. It cannot abort a Debrid transfer the daemon has already created — there is
no core RPC for that — so a transfer that was opened before cancellation is left to the daemon's
idle cache TTL. This is why cancellation must arrive before the open whenever possible and why
the C++ token is bumped first. Prefetch contexts are derived from the router's root context, so
`Router.Stop` cancels any in-flight prefetch; the registry is cleared on stop.

Validation rules for the provider commands: `debrid.providers.reorder` requires `ids` to be a
permutation of the currently configured provider ids (Unknown/duplicate/missing → `invalid_argument`,
no partial write). `debrid.providers.save` without an `id` creates a stable id from
`<kind>-<base_url host or "default">-<n>`; a new provider gets `max(priority_order)+10`. A saved
`id` is immutable thereafter. `kind:"generic"` requires `base_url`; enabling a provider with no
stored token is `invalid_argument` (instead of failing on every request later). `debrid.test`
accepts a v1 40-char hash only; a v2-only hash returns
`provider_no_cache` with the message "A v1 info hash is required" rather than sending an
unverified hash form to a provider. `debrid.transfers` is the telemetry snapshot for **all** source
kinds (the `source_kind` field disambiguates); the `debrid.` prefix is historical and does not
mean "only Debrid transfers".

`Provider` JSON (never contains `token`):

```json
{"id":"rd-main","kind":"realdebrid","name":"Real-Debrid","base_url":"",
 "enabled":true,"priority_order":10,"token_set":true,"token_hint":"a1b2",
 "account_label":"","plan":"","last_test_at_unix":0,"last_test_ok":false,"last_error":""}
```

`Status` JSON (exact projection of `TransferStatus`, snake_case, no secrets):

```json
{"transfer_id":"<daemon-provided>","group_id":"","pieces_root":"","info_hash":"<hex>",
 "file_index":2,"file_path":"Artist/Album/03 - Track.flac","source_kind":"DEBRID_HYBRID",
 "state":"BUFFERING","bytes_downloaded":0,"total_bytes":0,"buffer_ready_bytes":0,
 "download_bps":0,"upload_bps":0,"seeders":0,"peers":0,"error_message":"","updated_at_ms":0}
```

`Warm` JSON:

```json
{"track_key":"mbid:...","candidate_id":"...","tier":4,"delivery":"debrid|swarm|peerpolis",
 "provider_id":"rd-main","provider_name":"Real-Debrid","transfer_id":"<daemon-provided>",
 "state":"BUFFERING","ready":false,"buffer_ready_bytes":0,"total_bytes":0,
 "opened_at_unix_ms":0,"expires_at_unix_ms":0,"warm_state":"opening|warming|resolved|ready|lost|expired"}
```

`candidate` in the `prefetch.updated` event is the standard `StreamCandidate` JSON (below) and its
`stream_url` is the loopback URL; `https_url` is never present because it is `json:"-"`.

`StreamCandidate` additions (P1): `delivery` (`"peerpolis"|"swarm"|"debrid"`),
`debrid_provider_id`, `debrid_provider_name`, `debrid_provider_kind`,
`debrid_status` (`"cached"|"not_cached"|"unchecked"`), `prefetched` (bool, set only on
`stream.resolve` responses answered from the warm registry). `debrid_status` is `"unchecked"`
when the enrichment budget did not reach that candidate, so the UI never claims a miss that was
not actually checked.

`stream.resolve` (existing command) gains two additive fields: every candidate may carry
`prefetched: true`, and the response may carry a top-level
`prefetch: Warm` object describing the warm entry for `best`. When a live warm entry matches the
requested track, the resolver **pins that candidate as `best`** so playback joins the open
stream instead of ranking a different one. Nothing is removed or renamed, so existing consumers
are unaffected.

`debrid.test` semantics: a provider rejecting the credentials is **not** a command failure.
The command returns `ok:true` with `success:false`, `error_code ∈ {provider_auth,
provider_rate_limited, provider_unavailable, provider_no_cache}`, and a sanitized `message`.
Envelope failures are reserved for invalid requests (including an unknown `provider_id`); the
command needs no daemon capability. `instant_cache` is present only when an `info_hash` was
supplied; no payload is downloaded. Provider HTTP calls use an 8 s deadline, the client
`User-Agent`, and no retries inside `debrid.test` (the user initiated it; a retry button is
cheaper than a hidden retry loop).

P1 events (via the existing event callback):

| Event type | Payload |
| --- | --- |
| `debrid.transfer.updated` | `{event_kind:"SNAPSHOT\|PROGRESS\|STATE_CHANGED\|ENDED", status:Status}` (state changes always; progress ≤ 1/s) |
| `debrid.providers.updated` | `{action:"save\|remove\|toggle\|reorder", provider_id}` |
| `prefetch.updated` | `{request_token, track_key, warm_state:"opening\|warming\|resolved\|ready\|error\|expired\|lost", ready, transfer_id, candidate?:Candidate}` (candidate only when `gapless_handoff` was requested and state is `ready`) |
| `cache.album.updated` | `{album_key, state, completed_tracks, total_tracks, last_error}` |

### 5.2 P2 commands

| Command | Request | Response `data` | Codes |
| --- | --- | --- | --- |
| `globalShares.list` | `{group_id?, global_share_id?}` | `{shares:[GlobalShare], groups:[GroupState], fetched_at_unix_ms, supported, message}` — **call with no filter**: the daemon computes `active/pending/error/excluded_group_count` from the returned states, so a `group_id` filter yields per-one-group counts. Filter client-side. | `unsupported_daemon` |
| `globalShares.preview` | `{local_path, title?, request_proactive_seed?}` | `{preview:true, persisted:false, share:GlobalShare, groups:[GroupState], warnings:[string]}` — every `state` is `PENDING`; only `enabled`/`exclusion_reason`/`effective_visibility` are a plan | `invalid_argument` (incl. protected/overlapping paths; the daemon message is surfaced), `policy_violation`, `unsupported_daemon` |
| `globalShares.add` | `{local_path, title?, request_proactive_seed?, skip_materialization?}` | `{persisted:true, timed_out:false, share:GlobalShare, groups:[GroupState], warnings:[string]}` | `invalid_argument` (incl. protected/overlapping paths), `storage_remote_daemon`, `unsupported_daemon` |
| `globalShares.remove` | `{global_share_id, keep_manifests?}` | `{removed_share:GlobalShare, groups:[GroupState], revoked_group_count}` | `not_found`, `remove_aborted` (a manifest revoke failed; nothing was removed), `unsupported_daemon` |
| `globalShares.setOverride` | `{global_share_id, group_id, action:"ENABLE"\|"DISABLE"\|"CLEAR"}` | `{group:GroupState, manifest_revoked, manifest_published}` | `invalid_argument`, `tier_self_override_forbidden`, `not_found`, `unsupported_daemon` |
| `storage.get` | `{}` | `StorageConfig` | `unsupported_daemon` |
| `storage.validate` | `{pool_dir?, cache_dir?, reset_pool_dir?, reset_cache_dir?, create_if_missing?}` | `{config:StorageConfig, persisted:false, warnings:[string], mutation_allowed, mutation_blocked_reason}` | `invalid_argument`, `storage_foreign_root`, `storage_path_not_empty`, `storage_path_overlap`, `storage_path_missing`, `unsupported_daemon` |
| `storage.set` | same as validate | `{config:StorageConfig, persisted:bool, warnings:[string]}` | same as validate plus `storage_remote_daemon` |
| `storage.reset` | `{targets:["pool"\|"cache"]}` | same as set | same as set |

`GlobalShare` JSON:

```json
{"global_share_id":"gsh_...","local_path":"/music/shared","title":"Shared Music",
 "request_proactive_seed":true,"created_at":0,"updated_at":0,"last_indexed_at":0,
 "active_group_count":2,"pending_group_count":1,"error_group_count":0,"excluded_group_count":1}
```

`GroupState` JSON:

```json
{"global_share_id":"gsh_...","group_id":"grp_...","group_name":"Friends","tier":"PRIVATE",
 "enabled":true,"overridden":false,"exclusion_reason":"NONE","state":"ACTIVE",
 "effective_visibility":"HYBRID_RECIPROCAL","manifest_id":"man_...","derived_mount_id":"mnt_...",
 "last_error":"","materialized_at":0,"updated_at":0,"warning":""}
```

`StorageConfig` JSON (adds three client-computed fields to the proto projection):

```json
{"data":PathInfo,"pool":PathInfo,"cache":PathInfo,"manifests":PathInfo,
 "config_path":"...","active_pool_dir":"...","active_cache_dir":"...",
 "configured_pool_dir":"...","configured_cache_dir":"...",
 "restart_required":false,"data_dir_read_only":true,"warnings":[],
 "detached_lease_bytes":0,"store_uuid":"...",
 "mutation_allowed":true,"mutation_blocked_reason":"","local_daemon":true}
```

`PathInfo`: `{kind:"POOL_DIR", path, default_path, exists, writable, free_bytes, total_bytes,
used_bytes, tracked_bytes, error, managed, foreign_store_uuid}`.

`mutation_allowed` is computed in Go: `local_daemon = addr is unix:// or host ∈ {127.0.0.1,
::1, localhost}` (embedded mode counts as local). Remote → `mutation_allowed:false`,
`mutation_blocked_reason:"remote_daemon"`.

`globalShares.add` timeout: 60 s Go-side context. The daemon persists the share before it
reconciles, so on `DeadlineExceeded` the handler starts a **fresh 5 s context**, calls
`ListGlobalShareMounts{global_share_id}` to recover the real states, and returns `ok:true` with
`timed_out:true` plus those states (or empty states if the follow-up also fails, in which case
the UI polls). UI then shows PENDING rows and polls.

P2 events: `globalShares.updated` `{action:"add\|remove\|override", global_share_id, group_id?}`
and `storage.updated` `{persisted, restart_required}`.

### 5.3 Error codes

| Code | Meaning / canonical message source |
| --- | --- |
| `unsupported_daemon` | Capability false. Message from `FeatureDisabledMessage(feature)`. |
| `not_connected` | `daemon.ErrNotConnected`. |
| `invalid_argument` | Request validation failed (missing path, bad enum, bad hash). |
| `not_found` | Daemon `codes.NotFound` (transfer/provider/global share). |
| `policy_offline` | Offline mode blocks the operation. |
| `policy_metered` | Metered network blocks prefetch/album cache. |
| `policy_violation` | Daemon `FailedPrecondition` for policy/contract issues. |
| `storage_remote_daemon` | Local-only operation while connected to a remote daemon. |
| `storage_foreign_root` | `foreign_store_uuid` non-empty or daemon `ErrStorageRootForeign`. |
| `storage_path_not_empty` | Daemon refuses a non-empty non-managed target. |
| `storage_path_overlap` | Pool/cache paths overlap (or overlap data dir). |
| `storage_path_missing` | Target does not exist and `create_if_missing=false`. |
| `derived_mount` | `shares.remove` was given a GLOBAL-origin mount; use a per-group override or remove the global share itself. |
| `remove_aborted` | Global-share removal aborted because a manifest revoke failed; nothing changed. |
| `tier_self_override_forbidden` | SELF group cannot be ENABLE/DISABLE'd. |
| `provider_auth` / `provider_rate_limited` / `provider_unavailable` / `provider_no_cache` | Debrid adapter outcomes; also used inside `debrid.test`. |
| `internal` | Anything unmapped; message sanitized. |

**Storage error mapping is best-effort by message.** gRPC carries only a status code and message;
`ErrStorageRootForeign`, `ErrStoragePathNotEmpty` and `ErrStoragePathOverlap` all arrive as
`FailedPrecondition`/`InvalidArgument`. The Go handler maps them by the stable substrings used by
the daemon ("different peerpolis store", "is not empty", "overlaps") and **always** surfaces the
daemon message verbatim. The code is for tests/branching; the message is the contract. A failed
mapping must not hide the message.

### 5.4 Redaction boundary (applied before serialization)

Three layers, all in Go:

1. **Type boundary.** `https_url`, `http_headers`, provider tokens and provider response bodies
   are `json:"-"` or absent from every DTO. A `StreamCandidate` never carries a provider link.
2. **Projection boundary.** `config.SettingsBridgePayload` masks Debrid tokens for `settings.get`
   and `settings.updated`. `globalShares.*`/`storage.*`/`debrid.*` responses pass through
   `redactBridgePayload` (no-op unless a forbidden key appears; strips `token`, `https_url`,
   `http_headers`, `authorization`, `cookie`, `set-cookie`, and any URL query/path secret on
   recognized provider hosts).
3. **Log boundary.** `debuglog.SanitizeText`/`SanitizeURL` are extended (§D3); traces record
   only `provider_id`, `info_hash`, `file_index`, `cache_hit`, `latency_ms`. `IsSensitiveCommand`
   covers `debrid.providers.save/remove`, `debrid.test`, `globalShares.preview/add/remove`,
   `storage.set/reset` (payload summaries truncated/redacted).

Guarantee: for any command in this document, the JSON returned by `MusicCoreCall` and the JSON
emitted through the event callback contain no Debrid token, no `https_url`, no `http_headers`
and no provider error body. Tests assert this by scanning captured payloads and Debug Mode
records for fixture secrets (§9).

---

## 6. File-by-file plan

One line per file. `(new)` create, `(edit)` modify. Files marked **WATCH** already carry more
responsibility than their name suggests; the plan contains them with explicit limits.

### 6.1 P1 — Go

| File | Action | Purpose |
| --- | --- | --- |
| `go/internal/daemon/capabilities.go` | new | `Feature`, `Capabilities`, per-feature probes, `ErrFeatureUnsupported`, `FeatureDisabledMessage`; no version comparison. |
| `go/internal/daemon/client.go` | edit | Synchronous probe in `setConnectedStatus`, reset on disconnect/reconnect, `SupportsExternalStreams()` becomes a cached read, `Capabilities()` snapshot. |
| `go/internal/daemon/types.go` | edit | `DaemonStatus.Capabilities` + `CapabilityMessages` only. WATCH: already hosts every daemon projection; two additive fields. |
| `go/internal/daemon/debrid.go` | new | `OpenDebridPublicStream`, `GetTransferStatus`, `WatchTransfers` wrappers; `codes.Unimplemented` → `ErrFeatureUnsupported`; transfer enum formatters (`FormatTransferState`, `FormatTransferEventKind`, `FormatTransferSourceKind`). |
| `go/internal/daemon/transfers.go` | new | `TransferWatcher` (single long-lived `WatchTransfers`, 750 ms interval, 1 s→15 s backoff, `GetTransferStatus` resync on start/reconnect, `ENDED` handling) and the in-memory `TransferTelemetry` snapshot consumed by `debrid.transfers`, prefetch readiness and (later) M12. |
| `go/internal/resolvers/types.go` | edit | Candidate delivery/provenance fields (`json:"-"` for secrets), `DebridProviderRegistry` interface, prefetch/warm types, provider test result types. |
| `go/internal/resolvers/debrid_providers.go` | new | Provider adapters (Real-Debrid, TorBox, AllDebrid, generic), normalized availability, per-provider token bucket, circuit breaker, injectable base URLs. |
| `go/internal/resolvers/debrid.go` | new | Enrichment pass over Tier 4 candidates, link minting/registry (TTL 5 min, single-flight), handoff request assembly and error mapping. |
| `go/internal/resolvers/prefetch.go` | new | `PrefetchManager`: registry, single-flight opens, TTL, cancel, readiness folding from transfer telemetry. |
| `go/internal/resolvers/resolver.go` | edit | Debrid enrichment + comparator step inside Tier 4, `SetDebridRegistry`/`SetDebridPreferences`, warm-registry hit in `Resolve`, Debrid path in `openSingleCandidate`. WATCH: 2060 lines, 4-tier orchestrator; the new code is factored into `debrid.go`/`prefetch.go`, only hooks land here. |
| `go/internal/library/debrid_store.go` | new | SQLite `debrid_availability` read/write + expiry sweep. |
| `go/internal/library/album_cache.go` | new | `AlbumCacheStore` + `AlbumCacheManager`, `AlbumWarmSource` interface, `WithNetworkPolicy`: durable queue, single worker, pin-priority yield, throttled warm-by-reading loop, cancel, status. |
| `go/internal/library/store.go` | edit | `CanonicalAlbumKey(albumMBID, artist, albumTitle)` next to `CanonicalTrackKey`. |
| `go/internal/library/migrations/007_debrid_prefetch_album_cache.sql` | new | `debrid_availability`, `album_cache_jobs`, `album_cache_tracks` (§7). |
| `go/internal/config/settings.go` | edit | `DebridSettings`/`DebridProviderSettings`, `playback.prefetch_enabled`, `prefetch_tier4`, `album_auto_cache`, `prefer_debrid_over_swarm`, `network.wifi_only_album_cache`, `network.prefetch_on_metered`; defaults; normalization; atomic `SettingsStore.Mutate`; `SettingsBridgePayload`; `RedactedForLog` coverage. WATCH: 356 lines and the only settings schema; additions are additive, no key renamed. |
| `go/internal/debuglog/redact.go` | edit | New secret keys, signed-URL parameter scrubbing, `SanitizeProviderURL`, sensitive-command list. |
| `go/internal/app/debrid.go` | new | Handlers `debrid.providers.*`, `debrid.test`, `debrid.transfers`; provider payload projection; the shared `redactBridgePayload` helper used by P1 and P2; no tokens. |
| `go/internal/app/prefetch.go` | new | Handlers `stream.prefetch`, `stream.prefetch.cancel`, `stream.prefetch.status`, `cache.album*`; policy checks, event emission, and the `AlbumWarmSource` adapter over `StreamResolver` (keeps `library` free of `resolvers` imports). |
| `go/internal/app/router.go` | edit | New `case` labels only; wiring of registry/prefetch/album manager/watcher; `Envelope.Code` + `EncodeErrorCode`; capability block in `daemon.status`; `settings.update` applies `SetDebridPreferences`/prefetch/album toggles to the live objects; `addons.list` live-open accuracy. WATCH: 2272 lines / 131 cases. Limit for this milestone: ≤ 180 added lines, handlers live in the new files. |
| `go/internal/app/discovery.go` | edit | `library.history.record` post-hook enqueues album auto-cache; policy decision injected into the manager. WATCH: already 600+ lines of M7 surfaces; hook is ~15 lines and delegates. |
| `go/capi/bridge.go` | untouched | No new exports; ABI version unchanged. |

### 6.2 P1 — C++ and QML

| File | Action | Purpose |
| --- | --- | --- |
| `ui/cpp/audio_controller.h` | edit | Prefetch properties, `m_queueKind`, `m_pendingPrefetchReqId`, `applyPrefetchUpdate`, `invalidatePreload(bool preserveWarmEntry=false)`, 30 s timeout, rename of the private trigger, `prefetchChanged` signal. |
| `ui/cpp/audio_controller.cpp` | edit | Trigger decoupled from gapless/crossfade at ≈20 s; async `stream.prefetch` reply + `prefetch.updated` handler; 30 s timeout; no-cancel-on-consume; `setNextSource` only on `gapless_handoff`. WATCH: 2568 lines; limit ≤ 170 added lines and no new state machine. |
| `ui/cpp/core_bridge.h` / `.cpp` | edit | `daemonCapabilities` / `daemonCapabilityMessages` parsed from `daemon.status`; new `prefetchUpdated(QString)` signal emitted from `handleCoreEvent`; no other signal signature changes. |
| `ui/qml/components/CapabilityNotice.qml` | new | One reusable disabled-state banner bound to `coreBridge.daemonCapabilities.<feature>` + message. |
| `ui/qml/views/AddonsView.qml` | edit | "Debrid Providers" card between the subprocess-plugins card and the Live Test card; provider rows, masked token, priority, Test. WATCH: 970 lines; new card ≤ 180 lines, reuses the file's existing `Connections`/`requestId` pattern. |
| `ui/qml/components/SourcesPanel.qml` | edit | Delivery chip (`Debrid • <provider>`), cache-miss state, capability notice when `debrid` unsupported. |
| `ui/qml/views/SettingsView.qml` | edit | Playback card gains prefetch toggles and album auto-cache; Debrid preference toggle. WATCH: 2632 lines; P1 additions ≤ 70 lines in existing cards; P2 adds a separate card. |
| `CMakeLists.txt` | edit | Register new QML files in `QML_FILES`. |
| `ui/tests/stub_core_bridge.h` | new | Header-only `QObject` implementing the subset of `CoreBridge` that M11 views call (`callAsyncParams`, `callCompleted`, `prefetchUpdated`, the two capability maps, `formatBytes`/`formatDurationMs`/`formatUnixTimestamp`/`toFileUrl`/`toLocalPath`/`openLocalPath`/`copyToClipboard`, `coreConnected`), so offscreen QML tests drive deterministic responses, capabilities and `prefetch.updated` events without a live Go core. |
| `ui/tests/CMakeLists.txt` | edit | Register `test_m11_ui` (links `peerpolis_music_ui`, `peerpolis_music_uiplugin`, `Qt6::Test`; `BUILD_RPATH` as today). |

### 6.3 P1 — tests

| File | Action | Purpose |
| --- | --- | --- |
| `go/internal/daemon/capabilities_test.go` | new | Probe matrix, caching, reset on reconnect, empty-request probe shape. |
| `go/internal/daemon/debrid_test.go` | new | Three wrappers, `Unimplemented` mapping, transfer projection. |
| `go/internal/daemon/transfers_test.go` | new | Watcher start/backoff/resync, `ENDED` eviction, missing-transfer one-shot lookup, snapshot isolation under `-race`. |
| `go/internal/resolvers/debrid_providers_test.go` | new | Four adapters against `httptest`, auth/429/malformed, no bodies in errors. |
| `go/internal/resolvers/debrid_test.go` | new | Enrichment, ranking, inspect/match, size mismatch, link registry TTL/re-mint. |
| `go/internal/resolvers/prefetch_test.go` | new | Acceptance/refusal matrix (`same_track`, `duplicate`, policy), cancel, TTL, warm-registry hit. |
| `go/internal/resolvers/resolver_test.go` | edit | Group preference vs Debrid promotion; `ask` mode untouched. |
| `go/internal/library/debrid_store_test.go` | new | Availability upsert/expiry; no secret columns. |
| `go/internal/library/album_cache_test.go` | new | Durable queue, resume, pin priority, pinned skip, cancel, no lease calls. |
| `go/internal/library/library_test.go` | edit | Upgrade from `006` to `007`; cascade. |
| `go/internal/config/config_test.go` | edit | Bridge payload masking, defaults, normalization, redaction. |
| `go/internal/debuglog/debuglog_test.go` | edit | Signed-URL/path-token scrubbing, sensitive commands. |
| `go/internal/app/debrid_test.go` | new | Command schemas, codes, events, secret scanning. |
| `go/internal/app/router_test.go` | edit | `daemon.status` capabilities, `addons.list` probe accuracy, envelope `code`. |
| `ui/tests/test_audio_controller.cpp` | edit | 20 s trigger, decoupled from gapless/crossfade, cancel, no-cancel-on-consume, stale-event ignore, 30 s timeout, queue kinds. |
| `ui/tests/test_bridge_smoke.cpp` | edit | New views load offscreen with default (unsupported) capabilities and zero QML warnings. |
| `ui/tests/test_m11_ui.cpp` | new | Offscreen QML for the P1 cards (Debrid, Sources chip, settings toggles). |

### 6.4 P2 — Go

| File | Action | Purpose |
| --- | --- | --- |
| `go/internal/daemon/global_shares.go` | new | Four M12 RPC wrappers + error mapping (`FailedPrecondition` → policy/protected path); `FormatGroupTier`, `FormatShareMountOrigin`, `FormatGlobalShareState`, `FormatGlobalShareExclusionReason`. |
| `go/internal/daemon/storage_config.go` | new | `GetStorageConfig`/`SetStorageConfig` wrappers + typed errors; `FormatStoragePathKind`. |
| `go/internal/app/global_shares.go` | new | Handlers, enum normalization, remote-daemon guard, 60 s add budget, local event emission. |
| `go/internal/app/storage_config.go` | new | Handlers, `local_daemon`/`mutation_allowed` computation, error-code mapping, warnings passthrough. |
| `go/internal/app/router.go` | edit | Case labels + wiring only (sequential after P1; never concurrent). |
| `go/internal/app/social.go` | edit | `ShareMountDTO.origin` + `global_share_id`, mapper update, `shares.remove` derived-mount guard. WATCH: 1859 lines; ≤ 40 added lines; global-share handlers go to the new file. |

### 6.5 P2 — QML and tests

| File | Action | Purpose |
| --- | --- | --- |
| `ui/qml/components/StoragePathCard.qml` | new | Reusable path row: active/configured, usage, managed/foreign, browse, validate, apply, reset. |
| `ui/qml/components/GlobalShareStateChip.qml` | new | State/exclusion chip with canonical copy and spinner for PENDING. |
| `ui/qml/views/GroupsView.qml` | edit | Global Shared Folders section in the master-detail right pane, add wizard (preview → commit), per-group tri-state, derived-mount provenance/removal routing, 20 s refresh timer. WATCH: 1914 lines; new blocks go into dedicated components where possible; limit ≈ 260 added lines. |
| `ui/qml/views/SettingsView.qml` | edit | "Daemon Storage (peerpolisd)" card using `StoragePathCard`, restart banner, warnings, detached leases, remote guard. |
| `CMakeLists.txt` | edit | Register the two new components. |
| `go/internal/daemon/global_shares_test.go` | new | Four wrappers + error mapping. |
| `go/internal/app/global_shares_test.go` | new | Preview, add/timeout, tri-state, SELF guard, keep_manifests. |
| `go/internal/app/storage_config_test.go` | new | Validate/set/reset, foreign root, remote guard, warnings. |
| `go/internal/app/router_social_test.go` | edit | `origin`/`global_share_id` in `shares.list`; derived-mount removal guard. |
| `ui/tests/test_m11_ui.cpp` | edit | P2 offscreen slots for `GroupsView`/`SettingsView` states. |

### 6.6 Responsibility watchlist

| File | Current | Risk | Containment in this plan |
| --- | --- | --- | --- |
| `go/internal/app/router.go` | 2272 lines, 131 cases | Dispatch table + wiring growing | Handlers in new files; only `case` lines + wiring here; ≤ 180 lines added. |
| `go/internal/app/social.go` | 1859 lines | Group/share payloads | P2 adds two DTO fields + one guard; global-share logic in a new file. |
| `ui/cpp/audio_controller.cpp` | 2568 lines | Playback + preload + EQ + party + radio | Extends the existing machine only; no new subsystem; ≤ 140 lines. |
| `ui/qml/views/GroupsView.qml` | 1914 lines | Groups + shares + pool + parties | P2 adds a section and components; no refactor. |
| `ui/qml/views/SettingsView.qml` | 2632 lines | 13 settings cards | P1 edits existing cards; P2 adds one card via a component. |

---

## 7. SQLite migrations

Exactly one migration in this milestone, `007`, added in P1. `001`–`006` are never edited.
The runner (`go/internal/library/db.go`) embeds `migrations/*.sql`, sorts filenames
lexicographically, and records each applied filename in `schema_migrations` inside the same
transaction. Dropping the file is sufficient; there is no registration list. The executor must
add a test that opens a database created at `006` and upgrades to `007` without data loss
(existing pattern: `TestOfflineMigrationAndPinUnpinSafety`).

```sql
-- 007_debrid_prefetch_album_cache.sql
-- UI Milestone 11: Debrid availability cache and durable album auto-cache queue.
-- Prefetch state is intentionally NOT persisted (ephemeral, TTL-bound, privacy surface).

CREATE TABLE IF NOT EXISTS debrid_availability (
    provider_id TEXT    NOT NULL,
    info_hash   TEXT    NOT NULL,
    file_index  INTEGER NOT NULL DEFAULT -1,
    available   INTEGER NOT NULL DEFAULT 0,
    size_bytes  INTEGER NOT NULL DEFAULT 0,
    checked_at  INTEGER NOT NULL DEFAULT 0,
    expires_at  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (provider_id, info_hash, file_index)
);

CREATE INDEX IF NOT EXISTS idx_debrid_availability_expires
    ON debrid_availability(expires_at);

CREATE TABLE IF NOT EXISTS album_cache_jobs (
    album_key        TEXT PRIMARY KEY,
    album_mbid       TEXT NOT NULL DEFAULT '',
    artist_name      TEXT NOT NULL DEFAULT '',
    album_title      TEXT NOT NULL DEFAULT '',
    state            TEXT NOT NULL DEFAULT 'queued'
                     CHECK (state IN ('queued', 'running', 'done', 'error', 'canceled')),
    total_tracks     INTEGER NOT NULL DEFAULT 0,
    completed_tracks INTEGER NOT NULL DEFAULT 0,
    failed_tracks    INTEGER NOT NULL DEFAULT 0,
    bytes_done       INTEGER NOT NULL DEFAULT 0,
    bytes_total      INTEGER NOT NULL DEFAULT 0,
    enqueued_at      INTEGER NOT NULL DEFAULT 0,
    updated_at       INTEGER NOT NULL DEFAULT 0,
    expires_at       INTEGER NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_album_cache_jobs_state
    ON album_cache_jobs(state, enqueued_at);

CREATE TABLE IF NOT EXISTS album_cache_tracks (
    album_key  TEXT NOT NULL REFERENCES album_cache_jobs(album_key) ON DELETE CASCADE,
    track_key  TEXT NOT NULL,
    title      TEXT NOT NULL DEFAULT '',
    artist     TEXT NOT NULL DEFAULT '',
    track_no   INTEGER NOT NULL DEFAULT 0,
    state      TEXT NOT NULL DEFAULT 'queued'
               CHECK (state IN ('queued', 'warming', 'warmed', 'skipped_pinned',
                                'error', 'canceled')),
    bytes_done  INTEGER NOT NULL DEFAULT 0,
    bytes_total INTEGER NOT NULL DEFAULT 0,
    last_error  TEXT NOT NULL DEFAULT '',
    updated_at  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (album_key, track_key)
);

CREATE INDEX IF NOT EXISTS idx_album_cache_tracks_state
    ON album_cache_tracks(state, album_key);

CREATE INDEX IF NOT EXISTS idx_album_cache_tracks_track_key
    ON album_cache_tracks(track_key, state);
```

Notes for the executor:

- `PRAGMA foreign_keys=ON` is already set by `library.Open`, so the cascade is live.
- On startup, `running` jobs are reset to `queued` (crash recovery) and `warming` tracks to
  `queued`.
- Expiry sweep: delete `album_cache_jobs` where `state='done'` and `updated_at < now-24h`, and
  any job where `expires_at > 0 AND expires_at < now`. Delete `debrid_availability` rows where
  `expires_at < now`.
- No table stores a provider token, `https_url`, `http_headers`, or any transfer id.
- P2 adds **no** migration. Global share and storage state belong to `peerpolisd` and are
  re-read on view open/poll.

---

## 8. QML/UX inventory

All views keep the existing patterns: `coreBridge.callAsyncParams("<command>", {...})`, a
`property string reqXxxId`, one `Connections { function onCallCompleted(requestId, method, ok,
data, error) }`, `property var` arrays + `Repeater`, `JsonListModel` only where a model is
reused. No JavaScript business logic beyond view state derivation. Every new interactive
control gets an `objectName` for offscreen tests.

### 8.1 C++ properties and signals (P1)

`CoreBridge` (parsed from the `daemon.status` payload, `applyDaemonStatusObject`):

```cpp
Q_PROPERTY(QVariantMap daemonCapabilities READ daemonCapabilities NOTIFY daemonStatusChanged)
Q_PROPERTY(QVariantMap daemonCapabilityMessages READ daemonCapabilityMessages NOTIFY daemonStatusChanged)
```

Shape: `daemonCapabilities = { external_streams: {supported, message}, transfers: {...},
debrid: {...}, global_shares: {...}, storage_config: {...}, probed: bool,
daemon_version: string }`. QML reads `coreBridge.daemonCapabilities.global_shares.supported`.
`CoreBridge` initializes **all five features** (and both maps) in its constructor with
`supported:false, message:""`, so a view bound before the first `daemon.status` never reads
`undefined` and the offscreen smoke test stays warning-free.
While `daemonCapabilities.probed` is false (before the first status, or while disconnected),
`CapabilityNotice` renders a neutral "Checking peerpolisd…" line instead of the upgrade copy, so
startup and offline states never falsely claim the daemon is too old.

`CoreBridge` also gains the push-event path used by the asynchronous prefetch:

```cpp
signals: void prefetchUpdated(const QString& payloadJson);
// emitted from handleCoreEvent when eventType == "prefetch.updated", after copying the
// payload into a QString and queuing to the GUI thread (the callback never retains C pointers).
```

`AudioController` connects to it and re-checks `request_token` before applying anything.

`AudioController` (data only; M12 renders the rest):

```cpp
Q_PROPERTY(bool prefetchActive READ prefetchActive NOTIFY prefetchChanged)
Q_PROPERTY(QString prefetchTrackTitle READ prefetchTrackTitle NOTIFY prefetchChanged)
Q_PROPERTY(qint64 prefetchReadyBytes READ prefetchReadyBytes NOTIFY prefetchChanged)
Q_PROPERTY(qint64 prefetchTotalBytes READ prefetchTotalBytes NOTIFY prefetchChanged)
Q_PROPERTY(bool prefetchReady READ prefetchReady NOTIFY prefetchChanged)
signals: void prefetchChanged();
```

### 8.2 `AddonsView.qml` — Debrid provider cards (P1)

Insertion point: sibling card inside the root `ColumnLayout`, between the subprocess-search
plugins card (ends ≈ line 814) and the "Live Test Query" card (starts ≈ line 816).

New properties:

```qml
property var debridProviders: []
property bool debridSupported: coreBridge.daemonCapabilities.debrid.supported
property string debridMessage: ""
property string debridFormKind: "realdebrid"     // realdebrid|torbox|alldebrid|generic
property string debridFormName: ""
property string debridFormToken: ""
property string debridFormBaseUrl: ""
property bool debridFormEnabled: true
property string debridEditId: ""
property var debridTestResults: ({})             // provider_id -> {success, plan, latency_ms, ...}
property bool debridTestRunning: false
property string reqDebridListId: ""
property string reqDebridSaveId: ""
property string reqDebridRemoveId: ""
property string reqDebridToggleId: ""
property string reqDebridReorderId: ""
property string reqDebridTestId: ""
```

New functions: `loadDebrid()`, `applyDebridSnapshot(data)`, `saveDebridProvider()`,
`beginEditDebrid(provider)`, `clearDebridForm()`, `removeDebridProvider(id)`,
`toggleDebridProvider(id, enabled)`, `moveDebridProvider(index, direction)`,
`testDebridProvider(id)`.

Card structure (top to bottom):

1. `CapabilityNotice { objectName: "debridCapabilityNotice"; visible: !debridSupported;
   message: coreBridge.daemonCapabilityMessages.debrid }`.
2. Inline add/edit form: kind `ComboBox` (`Real-Debrid`, `TorBox`, `AllDebrid`,
   `Generic compatible`), name `TextField`, token `TextField { objectName: "debridTokenField";
   echoMode: TextInput.Password; selectByMouse: false; inputMethodHints:
   Qt.ImhHiddenText | Qt.ImhNoAutoUppercase | Qt.ImhNoPredictiveText }`, base URL `TextField`
   (generic always, others advanced collapsed), enabled `Switch`, Save/Cancel.
3. `Repeater { model: debridProviders; delegate: provider row (objectName:
   "debridProviderRow_" + modelData.id) }` showing kind badge, name, `Saved ••••<token_hint>`
   (never the token), priority up/down buttons, enabled `Switch`, `Test` button, Remove.
4. Result line per provider from `debridTestResults[modelData.id]`: success →
   `"Account OK • <plan> • <latency_ms> ms"`; failure → copy from the error code table
   (auth/rate-limited/unavailable/no-cache).
5. Static labels: `"Reciprocal seeding is always on"`, `"Instant-cache only (no provider
   downloads)"`, and the privacy line `"Checking instant availability sends torrent info
   hashes to <provider host>."` The generic adapter form shows the host it will contact next to
   the token field.

Bindings: `Switch.checked: modelData.enabled; onToggled: toggleDebridProvider(modelData.id,
checked)`; priority buttons send `debrid.providers.reorder {ids:[…]}` with the full ordered id
list; Test sends `debrid.test {provider_id: modelData.id}` (account only) or
`{provider_id, info_hash: testableInfoHash()}` when a Tier 4 candidate with an `info_hash` is
present in `audioController.resolvedCandidates` (label becomes "Test + cache").
`testableInfoHash()` is a 4-line QML helper that scans that list — no parsing, no secret.

### 8.3 `SourcesPanel.qml` — delivery provenance (P1)

- New chip next to the existing codec/tier pills:
  `visible: modelData.delivery === "debrid"`, text
  `"Debrid • " + (modelData.debrid_provider_name || modelData.debrid_provider_id)`.
- Muted chip `"Not cached"` when `modelData.debrid_status === "not_cached"`.
- `CapabilityNotice` at the top of the external section when
  `!coreBridge.daemonCapabilities.external_streams.supported`.
- No change to click-to-play: `audioController.selectStreamCandidate(modelData, targetTrack)`
  stays the only action.

### 8.4 `SettingsView.qml` — playback prefetch and album cache (P1)

Inside the existing "Playback & Stream Resolution Preferences" card:

| Control | `objectName` | Bound property → settings key |
| --- | --- | --- |
| Prefetch next track | `prefetchToggle` | `playbackPrefetchEnabled` → `playback.prefetch_enabled` |
| Include external/Debrid in prefetch | `prefetchTier4Toggle` | `playbackPrefetchTier4` → `playback.prefetch_tier4` |
| Prefer Debrid over public swarm | `preferDebridToggle` | `playbackPreferDebrid` → `playback.prefer_debrid_over_swarm` |
| Auto-cache full album on track play | `albumAutoCacheToggle` | `playbackAlbumAutoCache` → `playback.album_auto_cache` |
| Wi-Fi only album cache | `wifiOnlyAlbumCacheToggle` | `networkWifiOnlyAlbumCache` → `network.wifi_only_album_cache` |
| Prefetch on metered networks | `prefetchOnMeteredToggle` | `networkPrefetchOnMetered` → `network.prefetch_on_metered` |

One line under the auto-cache toggle: `albumCacheSummary` ("Album cache: 2 running, 5 queued"),
refreshed from `cache.album.status` when the settings card is first shown, after the toggle is
saved, and when a `cache.album.updated` event arrives (only the event type is inspected; the view
re-queries `cache.album.status`, so no JSON is parsed in QML).
Descriptive copy: "Album caching fills peerpolisd's stream cache for the rest of the album at
the lowest priority. It is not an offline download and can be evicted by the daemon."

### 8.5 `GroupsView.qml` — Global Shared Folders (P2)

New properties:

```qml
property var globalShares: []
property var globalShareGroups: []
property string selectedGlobalShareId: ""
property string globalSharesMessage: ""
property bool globalSharesSupported: coreBridge.daemonCapabilities.global_shares.supported
property bool globalShareBusy: false
property bool globalSharePreviewMode: false
property var globalSharePreviewResult: ({})
property string globalShareFormPath: ""
property string globalShareFormTitle: ""
property bool globalShareFormProactiveSeed: true
property bool globalShareFormKeepManifests: false
property string removeGlobalShareId: ""
property string reqGlobalSharesListId: ""
property string reqGlobalSharePreviewId: ""
property string reqGlobalShareAddId: ""
property string reqGlobalShareRemoveId: ""
property string reqGlobalShareOverrideId: ""
```

New functions: `loadGlobalShares()` (always unfiltered — the daemon's share counts are computed
from the returned states, so a filtered call would under-count), `openGlobalShareDialog()`,
`previewGlobalShare()`, `commitGlobalShare()`, `removeGlobalShare(id, keepManifests)`,
`setShareOverride(globalShareId, groupId, action)`, `globalShareTitle(globalShareId)`.

Layout:

- Right-pane section "Global Shared Folders" (`objectName: "globalSharesSection"`) above the
  existing ShareMounts card:
  - `Repeater { model: globalShares }` rows: title, path, proactive-seed badge, counts
    (`active/pending/error/excluded`), "Add folder" button opening the two-step dialog.
  - `Timer { interval: 20000; repeat: true; running: groupsView.visible && !globalShareBusy;
    onTriggered: loadGlobalShares() }`.
  - `CapabilityNotice { visible: !globalSharesSupported; message:
    coreBridge.daemonCapabilityMessages.global_shares }`.
- Two-step dialog:
  - Step 1 `globalSharePreviewMode = false`: path (`FolderDialog`), title, proactive-seed
    checkbox, "Preview" → `globalShares.preview`. On a remote daemon the native folder picker is
    hidden but a typed daemon-side path and Preview stay available; "Add folder" is disabled
    with the remote notice.
  - Step 2 `globalSharePreviewMode = true`: outcome table
    (`objectName: "globalSharePreviewTable"`) of group name, tier, and **"Will be included" /
    "Excluded — <reason>"** derived from `enabled` + `exclusion_reason`, explicitly labelled
    "Planned (not persisted)". It must not render `state` (always `PENDING` in a preview).
    "Add folder" → `globalShares.add {skip_materialization:false}`; busy text
    "Indexing {n} groups…". After the commit, any public group that is still off shows a
    "Force on in this group" action (sends `ENABLE`), because public groups require an explicit
    local opt-in.
- Per-group section inside the existing group detail pane:
  `Repeater { model: globalShareGroups.filter(g => g.group_id === selectedGroupId) }` with
  share title, `GlobalShareStateChip`, and the tri-state control
  (`objectName: "groupOverrideTriState"`):
  ```qml
  model: ["Inherited", "Forced on", "Forced off"]
  enabled: modelData.tier !== "SELF" && !globalShareBusy
  onActivated: setShareOverride(modelData.global_share_id, modelData.group_id,
                                index === 0 ? "CLEAR" : index === 1 ? "ENABLE" : "DISABLE")
  ```
  `currentIndex` must **not** be a one-way binding: a user selection sets the property and
  breaks the binding, so after the next 20 s poll the control would show a stale value. Assign it
  in a `syncOverrideIndex()` helper called from `Component.onCompleted`, `onModelDataChanged`
  (the delegate's `modelData` changed) and after every `globalShares.list` refresh.
  For `tier === "SELF"` render a lock icon and the copy "Personal (Tier 0) groups never receive
  global folders".
- ShareMounts card provenance: `mount.origin === "GLOBAL"` rows get a "Global folder" badge and
  the title from `globalShareTitle(mount.global_share_id)`. They offer **"Disable in this group"**
  (`DISABLE` override) and **"Manage global folder"** (navigate to the share's row above), not
  "Remove": removing a global share affects every group. Only the global-share row itself has
  the removal button.
- Removal confirmation: warning text, advanced checkbox "Keep group catalog manifests"
  (`globalShareFormKeepManifests`, default false), "Remove" →
  `globalShares.remove {global_share_id, keep_manifests}`; success message includes
  `revoked_group_count`; `remove_aborted` renders "Nothing was removed: a group manifest could
  not be revoked. Refresh and retry."

`GlobalShareStateChip.qml` properties: `state`, `exclusionReason`, `lastError`, `warning`,
`pendingCount`. Rendering rules in §8.7.

### 8.6 `SettingsView.qml` — Daemon storage (P2)

New card "Daemon Storage (peerpolisd)" placed after the "Offline Mode & Network Profiles" card.

```qml
property var storageConfig: ({})
property bool storageBusy: false
property bool storageRestartRequired: false
property bool storageMutationAllowed: true
property string storageBlockedReason: ""
property string storagePoolInput: ""
property string storageCacheInput: ""
property var storageValidateResult: ({})
property string reqStorageGetId: ""
property string reqStorageValidateId: ""
property string reqStorageSetId: ""
property string reqStorageResetId: ""
```

Content:

- `CapabilityNotice { objectName: "storageCapabilityNotice"; visible:
  !coreBridge.daemonCapabilities.storage_config.supported;
  message: coreBridge.daemonCapabilityMessages.storage_config }`.
- Restart banner `objectName: "storageRestartBanner"`, visible `storageRestartRequired`:
  "Configured paths differ from the running daemon. Restart peerpolisd to apply."
- Two `StoragePathCard` instances (`objectName: "storagePoolRow"`, `"storageCacheRow"`) with
  `kind: "POOL_DIR"|"CACHE_DIR"`, `info: storageConfig.pool|cache`, configured/active paths,
  usage, managed/foreign badges, `Browse` (native `FolderDialog`; this view must add
  `import QtQuick.Dialogs`; on platforms where the dialog is unavailable the typed path is the
  fallback and must never block the flow), `Validate` (`objectName: "storageValidateButton"`), `Apply`,
  `Reset to default`.
- Read-only rows for `data` and `manifests` (`data_dir_read_only: true`), with the copy "The
  data directory (database, identity, manifests) can only be changed when starting peerpolisd."
- Footer: warnings `Repeater`, `detached_lease_bytes` (via `coreBridge.formatBytes`), store UUID,
  config path, `data_dir_read_only` explanation.
- Remote guard `objectName: "storageRemoteNotice"`, visible `!storageMutationAllowed`:
  "Storage paths belong to the connected daemon. Path changes are disabled for this daemon."
  Browse/Apply/Reset disabled; Validate and a typed path remain available (read-only). The copy
  deliberately does not claim "this computer" (a tunneled
  daemon looks local).
- **Pre-apply confirmation** (`objectName: "storageApplyConfirm"`), mandatory before
  `storage.set`: "This changes the configured location only. Existing pool/cache files are not
  moved. After restart, data in the old folder is reported as detached leases and storage GC
  will not sweep it." The same warning appears in the footer whenever
  `detached_lease_bytes > 0`.
- Buttons call `storage.validate` before `storage.set` (Validate is also available standalone).
  The Apply flow: validate → show the confirmation (with any `warnings[]`) → set. Reset uses
  `storage.reset {targets:[…]}` and shares the same confirmation. The Go handler rejects
  `reset_*` combined with an explicit path with `invalid_argument`; a no-op `set` is allowed
  (the UI simply disables Apply when nothing changed).
- `storage.get` runs when the card is first shown, after Apply/Reset, and via a small `Refresh`
  button (the daemon emits no storage event).

### 8.7 Copy tables (canonical UI strings)

Materialization state (chip + body):

| State | Chip | Body copy |
| --- | --- | --- |
| `PENDING` | amber "Indexing…" + spinner | "The daemon is indexing this folder for the group. This is not success yet; it refreshes automatically." |
| `ACTIVE` | green "Active" | "Indexed and published. Group members can find and seed this folder." |
| `EXCLUDED` | gray "Excluded" | reason copy from the table below |
| `ERROR` | red "Error" | `last_error` + "The daemon retries automatically. Toggle the override or re-add the folder if it persists." |
| `UNSPECIFIED` | gray "Unknown" | "Unknown state from peerpolisd. Refresh; if it persists, check the daemon version." |

Exclusion reasons (8 + unspecified):

| Reason | Copy |
| --- | --- |
| `NONE` | "No exclusion." (only shown with an active state) |
| `TIER_SELF` | "Personal (Tier 0) groups never receive global folders. This is permanent." |
| `TIER_PUBLIC_NOT_OPTED_IN` | "Public groups are off by default. Switch this group to Forced on to share the folder here." (the action is the local override, not a group-admin or contract change) |
| `DISABLED_BY_OVERRIDE` | "Disabled for this group by your override. Choose Inherited to return to the default." |
| `SHADOWED_BY_EXPLICIT_MOUNT` | "An explicit share mount already covers this path in this group. Remove that mount to let the global folder apply." |
| `POLICY_VIOLATION` | "The group contract does not allow this folder's visibility. Check the group's swarm visibility and public bridge setting." |
| `NOT_A_MEMBER` | "You are not (or no longer) a member of this group." |
| `PROTECTED_PATH` | "This path is protected by the daemon (for example the data or configuration directory) and cannot be shared." |
| `UNSPECIFIED` | "Unknown exclusion reason from peerpolisd. Refresh; if it persists, check the daemon version." |

Override actions: `Inherited` (default; sends `CLEAR`), `Forced on` (`ENABLE`), `Forced off`
(`DISABLE`). Tooltips: "Use the daemon default for this group", "Share this folder in this group
even if the default excludes it", "Never share this folder in this group".

### 8.8 Disabled states per view

| View | Feature off | Rendering |
| --- | --- | --- |
| `AddonsView` | `debrid` | Card visible, `CapabilityNotice` with canonical copy. Save/Test stay enabled — provider account calls do not need peerpolisd; the notice states that handoff will be ignored until the daemon is upgraded. |
| `SourcesPanel` | `external_streams` | Notice above external candidates; Tier 4 rows hidden as today via `external_supports_live_open`. |
| `GroupsView` | `global_shares` | Section replaced by `CapabilityNotice`; per-group override controls hidden; explicit ShareMounts still work. |
| `SettingsView` | `storage_config` | Storage card replaced by `CapabilityNotice`; no path controls. |

### 8.9 `objectName` inventory (for offscreen tests)

`debridProvidersCard`, `debridCapabilityNotice`, `debridTokenField`,
`debridProviderRow_<id>`, `debridTestButton`, `debridBaseUrlField`, `debridPrivacyNotice`,
`sourcesDeliveryChip`,
`prefetchToggle`, `prefetchTier4Toggle`, `prefetchOnMeteredToggle`, `preferDebridToggle`,
`albumAutoCacheToggle`, `wifiOnlyAlbumCacheToggle`, `globalSharesSection`,
`globalSharePreviewTable`, `globalShareForceOnButton`, `groupOverrideTriState`,
`globalSharePendingChip`, `storageCard`, `storagePoolRow`, `storageCacheRow`,
`storageValidateButton`, `storageApplyConfirm`, `storageRestartBanner`, `storageRemoteNotice`.

---

## 9. Test matrix

Every test is local and deterministic: `CGO_ENABLED=0 go test` (plus `-race`), `QT_QPA_PLATFORM=offscreen`.
No live provider, tracker, MusicBrainz, LRCLIB or network call. Mock gRPC servers use real
listeners on `127.0.0.1:0` or unix sockets in `t.TempDir()` (existing harness); `httptest.NewServer`
plays every provider.

### 9.1 Go

| File | Scenario | Regression it catches |
| --- | --- | --- |
| `daemon/capabilities_test.go` | mock returns `Unimplemented` for `GetStorageConfig` → `SupportsFeature` false; `OpenDebridPublicStream` probe carries an empty request (no `https_url`, no `info_hash`), so the daemon's own validation rejects it before a transfer can exist; `InvalidArgument` → supported; flags cached; reset on reconnect. | Version-string sniffing, a probe that could open a swarm, stale capability after daemon restart. |
| `daemon/debrid_test.go` | `WatchTransfers` wrapper forwards events; `Unimplemented` → `ErrFeatureUnsupported`; transfer status projection drops unknown fields. | Silent fallback, leaked proto fields. |
| `daemon/transfers_test.go` | watcher starts once, survives a stream error with backoff, re-syncs via `GetTransferStatus{}`, evicts on `ENDED`, resolves a missing id once, and the snapshot copy is race-free. | Duplicate watchers, stale readiness, lost transfers after reconnect. |
| `resolvers/debrid_providers_test.go` | `httptest` RD/TorBox/AllDebrid/generic: batched availability (one call for N hashes), v1-hash-only queries (v2-only → no provider call), per-file link mapping by exact size + path suffix (0/2 matches → `provider_no_cache`), 401 → `provider_auth`, 429 → `provider_rate_limited` + backoff, malformed JSON → `provider_unavailable`, `*url.Error` never leaks the request URL, `https`-only/base-URL validation, `SupportsInstantCheck=false` never queried. | Provider HTML/JSON/URL leaking into errors, per-candidate call storms, wrong file link, account-mutating cache checks, SSRF. |
| `resolvers/debrid_test.go` | cache hit promotes the same candidate to `delivery=debrid` before swarm at equal relevance; miss keeps swarm **and spends no inspect RPC**; cached-but-inspect-fails → no debrid; size mismatch → miss; **`AlreadyExists` (torrent conflict) and `Unavailable` (upstream) downgrade to swarm without failing the resolve**; link registry TTL; re-mint only **before** an open; 2.5 s enrichment budget with concurrency; two providers → first by priority; one canonical hash across enrichment/open. | Wrong provider choice, guessed `file_index`, inspecting uncached torrents, duplicate streams from v1/v2 key mismatch, hard failure when the same torrent is already active, latency regression. |
| `resolvers/prefetch_test.go` | accepted for `context`/`radio`/`manual`; defensively rejected for `queue_kind="party"` (C++ never sends it), `same_track` (repeat-one), `duplicate`; offline/metered policy; **a daemon without `transfers`/`debrid`/`external_streams` still prefetches a Tier 1–3 track (readiness `resolved`)**; duplicate suppression by `hash\|file_index`; cancel removes the entry; TTL expiry; **`stream.resolve` pins the warm candidate as `best`**, and evicts (does not pin) a warm entry whose transfer is `ERROR`. | Double swarm, prefetch ignoring network policy, repeat-one self-prefetch, capability regression disabling prefetch, stale/failed warm entries ranking over a working one. |
| `resolvers/resolver_test.go` (edit) | `prefer_peerpolis_groups=true` still ranks Tiers 1–3 first with a debrid candidate present; `prefer_peerpolis_groups=false` interleaves by score; `external_fallback_mode=ask` never queries providers. | Debrid outranking groups, ask-mode regression. |
| `library/debrid_store_test.go` | availability upsert/expiry; no token column; sweep deletes expired rows. | Secrets in SQLite, unbounded cache. |
| `library/album_cache_test.go` | enqueue idempotent; queue resumes after reopen; a pending pin yields first; pinned tracks marked `skipped_pinned`; cancel aborts; metered defers; no lease/pool command is ever issued. | Album cache competing with user pins, client creating leases. |
| `library/library_test.go` (edit) | DB at `006` upgrades to `007`; `foreign_keys` cascade deletes tracks; no `001`–`006` rewrite. | Migration drift, orphan rows. |
| `config/config_test.go` (edit) | `SettingsBridgePayload` masks tokens (`token_set`, `token_hint`, no `token`); defaults; normalization of prefetch/album keys; `RedactedForLog` covers debrid; concurrent `Mutate` + save under `-race` never loses a provider or toggle; legacy `0644` settings file is tightened to `0600` on load. | Token echo, default regressions, lost updates between provider CRUD and settings save. |
| `debuglog/debuglog_test.go` (edit) | `SanitizeSignedURL` removes `X-Amz-Signature`/`Policy`/`Key-Pair-Id`; path-token provider URL collapsed; `debrid.providers.save` payload absent from records. | Signed URL/token in Debug Mode. |
| `app/debrid_test.go` | command schemas and codes; `debrid.test` provider failure returns `success:false` with code, not an envelope error; capability-off daemon → `unsupported_daemon`; emitted events contain no secrets. | ABI shape drift, secret leakage through events. |
| `app/router_test.go` (edit) | `daemon.status` includes `capabilities` + messages; `addons.list.external_supports_live_open` follows the probe; `Envelope` has `code` only when set. | Stale hardcoded capability, envelope regression. |
| `daemon/global_shares_test.go` | four wrappers; `FailedPrecondition` → policy violation, `NotFound` mapping, `InvalidArgument` message passthrough. | Error mapping drift. |
| `app/global_shares_test.go` | preview returns `persisted:false` and never calls add; preview states are all `PENDING` and the handler does not turn them into `ACTIVE`; a public group comes back `enabled:false` / `TIER_PUBLIC_NOT_OPTED_IN` until `ENABLE` is sent; add uses `skip_materialization=false` and a 60 s budget; timeout re-lists with a fresh 5 s context; `setOverride` sends the exact action enum; SELF + ENABLE → `tier_self_override_forbidden` after `GetGroup` only; `remove` with both `keep_manifests` values; a revoke failure → `remove_aborted` with nothing changed; `shares.remove` on a GLOBAL mount → `derived_mount`. | Preview shown as materialization, public opt-in misdocumented, SELF override reaching the RPC, derived mount removal, removal abort reported as success. |
| `app/storage_config_test.go` | validate does not persist **and does not create directories** (the daemon's dry run is side-effect free); reset+path → `invalid_argument` without an RPC; a no-op set is accepted; set maps foreign/not-empty/overlap by message and surfaces the daemon message; remote daemon → `storage_remote_daemon` and no RPC; `restart_required`/`detached_lease_bytes`/`warnings` passthrough. | Mutating a remote daemon, foreign root accepted, silent warnings, validation creating folders, arbitrary rejection of harmless requests. |
| `app/router_social_test.go` (edit) | `shares.list` includes `origin`/`global_share_id` for explicit and derived mounts; empty `group_id` returns all groups; `shares.remove` guard rejects a GLOBAL mount before the RPC. | Provenance lost in the hand-written DTO; derived removal reaching the daemon. |

### 9.2 C++ / Qt Test

| File | Scenario | Regression it catches |
| --- | --- | --- |
| `ui/tests/test_audio_controller.cpp` (edit) | With `QtMultimedia` backend and `gapless=false`, `crossfade=0`: setting simulated position to `duration-20s` emits `nextTrackPreloadRequested(token)` and sends `stream.prefetch`; before threshold nothing is sent. | Prefetch still coupled to gapless/crossfade. |
| same | `partyMode=true` → no request. | Prefetch during party. |
| same | Request token invalidated by `next()`/`seekRelativeMs`/`clearManualQueue()` → `stream.prefetch.cancel` sent once, later reply ignored (state stays Idle). **No cancel is sent when the prefetched track itself becomes current** (it must stay warm). | Stale prefetch opening a swarm after skip; evicting the warm entry the player is about to use. |
| same | `gapless_handoff=true` with a `prefetch.updated` `ready` event carrying a candidate → `setNextSource` called once; `handoff=false` → never called; an event with a stale token is ignored; no event within 30 s → `Idle`. | Readiness path breaking gapless; stuck `Resolving` after a lost event. |
| same | Queue kind: `startRadioQueue` → `"radio"`, manual queue → `"manual"`, `playTrackList` → `"context"`. | Wrong qualifying queue. |

### 9.3 Offscreen QML

| File | Scenario | Regression it catches |
| --- | --- | --- |
| `ui/tests/test_m11_ui.cpp` (new) | Load `AddonsView` with a stubbed `coreBridge` reply: token field is empty, row shows `Saved ••••a1b2`, Test result renders; zero QML warnings. | Token echo, QML errors. |
| same | `SourcesPanel` renders the Debrid chip for `delivery=debrid` and the "Not cached" chip. | Provenance not visible. |
| same | `SettingsView`: prefetch/auto-cache toggles persist the exact keys; album cache summary renders. | Settings key drift. |
| same | `GroupsView`: tri-state shows Inherited/Forced on/Forced off; SELF locked; PENDING renders spinner text, never "Active". | Tri-state collapse to boolean, PENDING shown as success. |
| same | `SettingsView` storage: validate-only result, restart banner, pre-apply "data is not moved" confirmation, remote notice disables controls. | Remote daemon mutation, silent restart requirement, users believing data moved. |
| same | `GroupsView`: preview rows say "Will be included"/"Excluded — reason", never PENDING as progress; a public group shows the "Force on in this group" action; a derived mount offers "Disable in this group"/"Manage global folder" and no Remove. | Preview mistaken for materialization, public opt-in confusion, accidental global removal. |
| same | Unsupported daemon (`capabilities.*.supported=false`): all four notices render and controls disable. | Feature silently missing. |

### 9.4 Negative tests (one per invariant, mandatory)

| Invariant | Test |
| --- | --- |
| No secret in logs, events or candidate JSON | `app/debrid_test.go::TestDebridCommandsNeverLeakProviderSecrets`: fixture token + `https://provider.example/d/<token>/file.flac` in a provider response; capture every `MusicCoreCall` payload, every emitted event and the debug manager's records; assert none contains the token or the path token, and that the candidate JSON has no `https_url`. |
| No leech-only path | `app/debrid_test.go::TestDebridOpenRequestHasNoSeedingToggle`: marshal the exact `OpenDebridPublicStreamRequest` built by the handoff and compare its key set to the nine proto fields; assert no key matches `(?i)(no_upload\|leech\|seed)`; assert `DebridSettings`/`PlaybackSettings` JSON has no upload/seed toggle. `ui/tests/test_m11_ui.cpp::debridCardHasNoSeedingToggle` whitebox-scans the Debrid card's children for any control bound to a seeding setting. |
| SELF exclusion never overridable | `app/global_shares_test.go::TestSelfGroupOverrideRejectedBothLayers`: mock counts calls; `ENABLE`/`DISABLE` on a SELF group returns `tier_self_override_forbidden` after `GetGroup` only, and **`SetGroupShareOverride` is never called**; `CLEAR` reaches the daemon. |
| Foreign storage root refused | `app/storage_config_test.go::TestForeignStoreRootRefused`: mock returns `FailedPrecondition`/`foreign_store_uuid`; response code `storage_foreign_root`; `persisted` never true; no second RPC. |
| `keep_manifests=false` revokes | `app/global_shares_test.go::TestRemoveRevokesByDefault`: mock asserts `keep_manifests=false` on the wire; response surfaces `revoked_group_count`; with `true`, no revoke path is exercised and the UI warning flag is set. |
| Failed Debrid stream is not "reopened" | `resolvers/debrid_test.go::TestFailedDebridFallsBackToSwarm`: a warm entry whose last status is `ERROR` is evicted; the next open does **not** issue a second `OpenDebridPublicStream` for the same `hash\|file_index` (the daemon would return the failed stream); it selects a swarm candidate instead. |
| Provider URL never reaches an error | `resolvers/debrid_providers_test.go::TestProviderTransportErrorRedactsURL`: `httptest` returns 403 for a URL whose path contains the token; every returned error, event and debug record must not contain the token or the path. |
| Public group is not enabled without an explicit override | `app/global_shares_test.go::TestPublicGroupRequiresEnable`: preview/add return the group `enabled:false`, `TIER_PUBLIC_NOT_OPTED_IN`; after `ENABLE`, the same group reports enabled and the policy visibility. |
| Derived mount cannot be removed via `shares.remove` | `app/global_shares_test.go::TestDerivedMountRemovalRejected`: a GLOBAL-origin mount produces `derived_mount` and **zero** `RemoveShareMount` calls; an explicit mount still succeeds. |
| Storage validation is side-effect free | `app/storage_config_test.go::TestValidateOnlyCreatesNothing`: validate with `create_if_missing=true` on a non-existent path returns OK/warning but the directory does not exist afterwards. |

### 9.5 Acceptance command sequence (no CI; run locally)

```bash
cd peerpolis-music
make proto
CGO_ENABLED=0 go build ./pkg/... ./go/internal/...
CGO_ENABLED=0 go test -count=1 ./go/internal/...
go test -race -count=1 ./go/internal/...
gofmt -s -w ./go
go vet ./pkg/... ./go/...
make core-lib
cmake -B build/ui -G Ninja -DCMAKE_BUILD_TYPE=Debug -DBUILD_TESTING=ON
cmake --build build/ui
QT_QPA_PLATFORM=offscreen ctest --test-dir build/ui --output-on-failure
```

`make proto` is run once in step 0; re-running it later is allowed only while the mirror and
`.synced-from` remain byte-identical to the pin (the acceptance check in §1.G1 covers this).

---

## 10. Parallelism preview

Maximum 8 concurrent workers. A worker owns its files exclusively; shared files are listed with
the single owner and the phase in which they are edited. No worker commits; the integrator runs
the full §9.5 sequence and makes the two commits.

### 10.1 Barrier graph

```text
B0 proto sync + stubs + .synced-from                  (W0, blocks everything)
 └─ B1 daemon.Client + capability API compiles        (W1)
     ├─ W2 resolvers (debrid, providers, prefetch)
     ├─ W3 library/config/redaction (migration 007)
     └─ W4 app handlers (needs W2/W3 types; produces B2)
         B2 `go test ./go/internal/app` green on the locked contract
          ├─ W5 C++ audio_controller + core_bridge capability props
          ├─ W6 QML P1 views + stub bridge + offscreen test
          └─ B3 full §9.5 green  →  commit P1
              ├─ W7 Go P2 (daemon + app; produces the P2 cases)
              ├─ W8 QML P2 (starts on the locked §5.2 schemas; integrates after W7)
              └─ B4 full §9.5 green  →  commit P2
```

### 10.2 Workers and ownership

| Worker | Owns | May not touch | Starts after |
| --- | --- | --- | --- |
| **W0** sync | `scripts/sync-proto.sh`, `proto/peerpolis/v1/*`, `.synced-from`, `pkg/protocol/v1/*` | any Go/QML source | — |
| **W1** daemon | `go/internal/daemon/capabilities.go`, `debrid.go`, `transfers.go`, `client.go`, `types.go` + their tests | `resolvers/`, `app/` | B0 |
| **W2** resolvers | `go/internal/resolvers/types.go`, `debrid_providers.go`, `debrid.go`, `prefetch.go`, `resolver.go` + tests | `app/router.go`, `daemon/` | B1 |
| **W3** library/config | `go/internal/library/{debrid_store,album_cache,store}.go`, `migrations/007_*`, `config/settings.go`, `debuglog/redact.go` + tests | `app/`, `resolvers/` | B1 |
| **W4** app | `go/internal/app/{debrid,prefetch}.go`, `router.go`, `discovery.go` + tests | all QML/C++, `social.go` | B1 (merges at B2) |
| **W5** C++ | `ui/cpp/audio_controller.{h,cpp}`, `core_bridge.{h,cpp}`, `ui/tests/test_audio_controller.cpp` | QML, Go | B2 |
| **W6** QML P1 | `ui/qml/{views/AddonsView,components/SourcesPanel,views/SettingsView,components/CapabilityNotice}.qml`, `ui/tests/test_m11_ui.cpp`, `ui/tests/stub_core_bridge.h`, `CMakeLists.txt` | Go, C++ | B2 |
| **W7** Go P2 | `go/internal/daemon/{global_shares,storage_config}.go`, `go/internal/app/{global_shares,storage_config}.go`, `router.go` (P2 cases), `social.go` | QML, P1 Go files (except the P2 case block in `router.go`) | P1 commit |
| **W8** QML P2 | `ui/qml/{components/StoragePathCard,components/GlobalShareStateChip,views/GroupsView,views/SettingsView}.qml`, `test_m11_ui.cpp` (P2 slots), `CMakeLists.txt` | Go, P1 QML sections (append only) | P1 commit (integrates after W7) |

### 10.3 Conflict rules

- `go/internal/app/router.go`: W4 owns it in P1, W7 owns it in P2. Never both. Each adds only
  `case` labels plus one wiring block; handler bodies live in the phase's new files.
- `ui/qml/views/SettingsView.qml`: W6 edits existing cards in P1; W8 appends the storage card in
  P2. Sequential phases, so no concurrent edit.
- `CMakeLists.txt` and `ui/tests/CMakeLists.txt`: W6 owns both in P1; W8 appends two `QML_FILES`
  entries in P2.
- `ui/tests/test_m11_ui.cpp`: W6 creates it in P1; W8 appends P2 slots only.
- `go/internal/app/social.go`: untouched in P1; W7 owns it in P2.
- Any worker that needs a shared type added to a file it does not own sends the integrator a
  patch request instead of editing.

### 10.4 Recommended execution order for a single-agent executor

W0 → W1 → W3 (config/migration first, so `settings` keys exist for W4) → W2 → W4 → B2 (Go full
check) → W5 → W6 → B3 (UI check) → commit P1 → W7 → W8 → B4 → commit P2.

---

## 11. Risk register

| # | Risk | Likelihood / impact | Mitigation | Rollback |
| --- | --- | --- | --- | --- |
| R1 | Prefetch duplicates or fights the existing gapless preload (two token spaces, double opens, skipped-track swirl) | High / High | One machine, one token, one `invalidatePreload()` choke point; trigger/threshold changes only; C++ tests for trigger/cancel/handoff; Go single-flight + daemon `hash\|file_index` dedupe. | Revert the `audio_controller` delta; set `playback.prefetch_enabled=false` as the shipped default in a follow-up commit (no protocol impact). |
| R2 | Provider rate limits, 429 storms or account ban from instant-availability checks | Medium / High | Per-provider token bucket (1 req/s, burst 2), **one batched availability call per provider when supported (otherwise only the top candidate)**, 6 s negative cache, 30 min availability cache, 2.5 s concurrent budget, circuit breaker after 3 consecutive failures, link minting only on the selected candidate, manual Live Test only. | Disable a provider (`debrid.providers.toggle`) or globally (`debrid.enabled=false`); the resolver simply keeps swarm delivery. |
| R3 | Debrid token or signed URL leaks through Debug Mode, events or SQLite | Medium / Critical | `json:"-"` on secrets; `SettingsBridgePayload` masking; `redactBridgePayload`; signed-URL/path-token sanitizers; no `*url.Error` in surfaced errors; sensitive-command list; §9.4 scanning tests capture commands, events, errors and debug records. | Ship the redaction patch alone (it is independent of the feature); rotate the provider token; no URL is ever persisted, so no data cleanup is required. |
| R4 | Signed `https_url` expires mid-playback (provider TTL shorter than a long track) | Medium / Medium | The client never holds the **provider URL** after the open call (only the loopback `stream_url`); peerpolisd streams it server-side. A Debrid stream that reaches `ERROR` **cannot be reopened** (daemon dedupe returns the failed stream; no abort RPC), so recovery is: evict the warm entry → try the next candidate for the track, **preferring a different info hash** → if none, surface "Retry later / restart peerpolisd". Re-minting is only valid *before* the first open; a same-hash swarm open may attach to the failed Debrid-owned torrent. | Playback falls back to another candidate; if none, the user gets an explicit retry instead of a silent dead stream; the failed Debrid stream is reaped by the daemon's cache TTL. |
| R5 | Stale prefetch opens swarms for tracks the user skipped | Medium / Medium | Cancel command on every `invalidatePreload`; 1-track lookahead only; registry TTL; daemon idle reap (30 min); party excluded; metered restricted to Tiers 1–3; debug counter of canceled vs played prefetches. | Set `playback.prefetch_enabled=false`; the daemon reaps orphaned streams. |
| R6 | Mirror jump churn on generated stubs and accidental C-ABI drift | Medium / High | Single pinned sync, `.synced-from` with hashes, acceptance script; **zero** new C exports; `ABIVersion` untouched; generated diff isolated in the P1 commit for review. | Revert the P1 commit; the pin remains authoritative and no other code depends on the stubs until P1 lands. |
| R7 | P2 assumes a daemon at core M12 but the user runs an older `peerpolisd` | High / Medium | Capability probe + per-view disabled copy + `unsupported_daemon` codes; all P2 Go tests include an `Unimplemented` mock; P1 ships without P2. | P2 sections render as notices; nothing crashes; explicit upgrade prompt. |
| R8 | Synchronous `AddGlobalShareMount` blocks a C-ABI worker and looks like a hang | Medium / Medium | 60 s Go budget → `timed_out:true` + PENDING rows + 20 s polling; UI busy state; C++ worker pool is not the GUI thread. | Flip the default to `skip_materialization=true` (open question Q2) without protocol changes. |

---

## 12. Open questions for the human architect

Each is a binary choice with a recommended default. **If the human does not answer before the
executor reaches the item, the executor proceeds with the recommended default**; this keeps the
plan decision-complete while leaving genuine product choices visible.

| # | Question | Option A (recommended) | Option B | Why it matters |
| --- | --- | --- | --- | --- |
| Q1 | How should album auto-cache deliver "instant subsequent tracks"? | **A: warm the daemon's stream cache by reading the resolved loopback stream (no client files).** Not offline, daemon GC may evict it. | B: copy full files into the client's offline directory (true offline, becomes a download feature). | A is cache semantics and stays inside M11; B is offline-download semantics and belongs to M12's surface. B also duplicates `offline.pin`. |
| Q2 | Default for the global-share commit step? | **A: synchronous materialization (`skip_materialization=false`) with a 60 s budget and PENDING fallback.** | B: always `skip_materialization=true`; the user waits for the next poll/reconcile. | A gives truthful per-group outcomes on the review screen (the D8 requirement); B is faster but shows PENDING for an unknown time. |
| Q3 | Include the client's local Offline Music Directory picker in P2? | **A: defer to M12.** | B: include now, with a documented re-pin/move path for existing offline pins. | Moving `paths.OfflineDir` invalidates `offline_pins.local_path`; doing it without M12's offline migration work risks orphaning user files. |
| Q4 | Debrid Tier-4 enrichment default? | **A: on when at least one provider is enabled (`prefer_debrid_over_swarm=true`).** | B: opt-in per session; default `false`. | A delivers the milestone's latency goal; B is gentler on provider quotas. Either way the per-provider rate limiter and budget apply. |
| Q5 | Token storage for this milestone? | **A: settings-file storage (0600) + masked bridge payload + redaction (ship now).** | B: block M11 on an OS keyring/Keystore abstraction. | A preserves `CGO_ENABLED=0`, Android parity and the existing settings/export path; B adds a platform dependency and a second store for marginal gain on a same-user threat model. |

---

## Appendix A — Adversarial review corrections (round 1)

These are the places where revision 1.0 was wrong or unsafe when checked against the pinned core
and the client tree. Every one is now fixed in the body; this table exists so the executor does
not "restore" a superseded instruction.

| Severity | Original claim | Finding (code evidence) | Fix location |
| --- | --- | --- | --- |
| Critical | A derived share mount's Remove routes to `globalShares.remove` | Removing a global share affects **every** group; the core already rejects `RemoveShareMount` on derived mounts and tells the client to use a per-group override (`grpc_server.go:1087-1091`). | D8, §8.5 |
| Critical | `TIER_PUBLIC_NOT_OPTED_IN` means "a group admin must enable it in the contract" | The policy requires the **local per-group override** (`ENABLE`) for public groups (`global_share_policy.go:77-80`); no admin or contract change exists. | D8, §8.7 |
| Critical | A failed Debrid stream can be re-minted and reopened | The daemon dedupes by `requestedHash\|file_index` and returns the **failed** stream; there is no abort RPC (`debrid_ingest.go:258-302, 1049-1073`). Recovery is swarm fallback. | D3, D6, R4 |
| Critical | The transfer watcher filters to `DEBRID_HYBRID` (external "later") | Group streams (`streamer.go:348`) and external swarm streams (`external_public.go:572`) are registered too; the filter would hide M11's own external readiness. | D11, §5.1 |
| Critical | `stream.prefetch` is a synchronous command | Resolve+inspect+open can take 25 s and reply after the track ended; readiness must be an event. | D5, §4.4, §5.1, §8.1 |
| High | "One canonical hash" and a client-computed `debrid:<hash>:<index>` transfer id | The daemon's `requestedHash` is v2 when present, v1 otherwise (`external_public.go:801-803`); a client v1 key would double-open, and transfer ids come only from responses. | D3, D6 |
| High | Link minting happens during exact-file resolution | Enrichment would mint one link per cached candidate; minting must be lazy on the selected candidate and map provider file → link by size+path. | D1, D2 |
| High | 4 s enrichment budget with per-candidate checks | Adds 4+ s to every external play and multiplies provider calls; batch per provider, top-4 candidates, 2.5 s concurrent ceiling. | D1, R2 |
| High | `stream.resolve` merely annotates warm candidates | Without pinning, playback can rank a different stream and leave the warm swarm running. | D6 |
| High | Preview group table shows the `state` chip | Preview always sets `state=PENDING`; only `enabled`/`exclusion_reason` are a plan. | D8, §8.5 |
| High | Provider transport errors can be wrapped normally | `*url.Error` embeds the signed URL/token; adapters must sanitize and tests assert it. | D3, §9.4 |
| High | Changing daemon storage paths is a simple setting | Paths are not moved; old leases become detached and GC will not sweep them. Warning must precede apply. | D8, §8.6 |
| High | Provider CRUD and `settings.update` can each read-modify-write settings | Two writers lose updates; a single `SettingsStore.Mutate` under the existing lock is required. | D4 |
| High | The capability probe runs inside `setConnectedStatus` | That function holds `c.mu` until `client.go:839`; probing there deadlocks on RLock-taking methods. | G3 |
| High | A Debrid open always succeeds or reports a command error | The daemon returns `AlreadyExists` when the same hash is already active on `publicClient` (`debrid_ingest.go:1264-1267`) and `Unavailable` for upstream failures; both must downgrade to swarm. | D3, §9.1 |
| Medium | Prefetch refuses with `unsupported` when capabilities are missing | A missing Debrid/external capability must not disable prefetch of Tier 1–3 tracks on older daemons. | D5, §5.1 |
| Medium | Provider availability cache is lifetime-of-settings | Changing token/base_url or removing a provider must invalidate cached availability for that account. | D4 |
| Medium | Generic provider base URL is just a text field | It receives the token; require https/loopback-test, reject userinfo, and bound redirects. | D9 |
| Medium | `storage.validate` is blocked on remote daemons | Validation is read-only and the daemon's dry run creates nothing (`config_ops.go:322-326`); only set/reset must be blocked. Same for global-share preview. | D8, §5.2, §8.5, §8.6 |
| Medium | Removal success is the only outcome | The daemon revokes first and aborts with nothing changed on failure (`global_shares.go:910-919`). | D8, §8.5, §5.3 |
| Medium | `globalShares.list` may be called with a group filter | Share counts are derived from the returned states, so a filtered call under-counts. | D8, §5.2, §8.5 |
| Medium | A no-op `storage.set` is rejected | Harmless and the UI disables Apply; only reset+path is invalid. | D8, §8.6, §9.1 |
| Medium | `.synced-from` uses `sha256sum` | Absent on stock macOS; the script needs the `shasum -a 256` fallback. | G1 |
| Medium | Provider ids/priority are unspecified | Id collisions and unstable order; explicit id/priority rules added. | D9, §5.1 |
| Medium | Album auto-cache triggers on any album key | The worker needs `album_mbid` to fetch the tracklist; local-tag-only albums would always error. | D7 |
| Medium | Prefetch work has no bound | A stalled inspect/open could leak the goroutine; bounded to 45 s and router-root cancellation. | D5, §5.1 |
| Low | Storage `data_dir` read-only has no explanation | Added the "only changeable at peerpolisd start" copy. | §8.6 |
| Low | Token field is a plain password field | Added `selectByMouse:false` and input-method hints so the write-only rule is harder to bypass. | §8.2 |

---

## Appendix B — Definition of done (for the integrator)

P1 and P2 are each done only when all of the following hold:

1. The §1.G1 acceptance block still passes (mirror == pin, 66 RPCs, one `.synced-from`).
2. §9.5 passes locally with no skips and no `-race` findings.
3. `git status` shows no build artifacts, no `.db*`, no secrets.
4. Every new command in §5 has at least one Go test that asserts its envelope and its redaction.
5. Every new QML control in §8.9 is found by `test_m11_ui.cpp` under `QT_QPA_PLATFORM=offscreen`
   with zero QML warnings.
6. The two commits are exactly as specified in §1.G2; no third commit, no amended history, no
   `git push`.
7. This plan document (`docs/plans/ui-milestone-11.md`) is included in the P1 commit so the
   implemented contract and the locked spec travel together.

---
