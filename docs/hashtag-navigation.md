# Hashtag navigation (UI Milestone 80)

Hashtags are a **derived, local** navigation surface. Users never type a tag: the
client normalizes genre/tag names that already exist in curated catalog metadata
and indexes them for artists, albums and tracks. Clicking a chip opens the tag
page, which lists every locally indexed entity sharing that tag.

Everything in this document is implemented in Go under `go/internal/library`
(`hashtag.go`, `hashtag_derive.go`) and `go/internal/app`
(`library_hashtags.go`). There is no core, proto or C-ABI change.

## 1. Sources and precedence

| Priority | `source` | Origin | Notes |
| --- | --- | --- | --- |
| 100 | `curated` | Reserved for a future Core genre patch | A non-empty curated list replaces derived tags; an empty list hides them. Not written in M80. |
| 60 | `local_meta` | `metadata_json.genre` / `genres` on `liked_songs`, `playlist_tracks`, `play_history` | Wins over MusicBrainz for the same normalized tag. |
| 40 | `musicbrainz_genre` | `metadata_cache` key `mb:artist:<mbid>`, `genres[]` | Sorted by `count` desc, then name. |
| 20 | `musicbrainz_tag` | The same payload, `tags[]` | Used only when `genres[]` is empty (mirrors `extractGenres`). |

Deliberately **not** sources: local file tags (not exposed across the ABI),
playlist membership, play history and listening behavior.

Entity projections:

* `artist:<mbid>` — the artist's own genre/tag payload.
* `track:<track_key>` — the track's `local_meta` genres plus its artist's tags.
* `album:<release_group_mbid>` — the album artist's tags, the tags of its local
  tracks, and any cached release-group tags.

A re-derivation with readable source data replaces the links **for the sources it
could read**. If a source is unavailable (for example an expired cache entry), its
previously indexed links are preserved, so tags never disappear because a cache
was evicted. A `curated` link is never removed by derived-source refreshes.

## 2. Normalization

```
raw → reject Cc/Cf (control/bidi) → trim → strip leading '#'
    → NFKC → Unicode case fold → NFD → drop combining marks → NFC
    → keep only letters and digits
    = tag_key
```

* `Jazz Fusion`, `jazz-fusion`, `#JazzFusion` and `JAZZ_FUSION` all become
  `jazzfusion`.
* `Café` → `cafe`, `R&B` → `rb`, `AC/DC` → `acdc`.
* `tag_key` must be 2–48 runes; otherwise the command returns `invalid_tag`.
* The display label keeps the original spelling, is NFKC-normalized, has
  control/format characters removed, collapses whitespace and is capped at 64
  runes. The canonical label favors mixed case starting uppercase and word
  separators (`Jazz Fusion` over `JAZZ_FUSION` or `jazzfusion`), with the
  binary-smallest spelling as the tie-break.
* Up to 12 tags are indexed per entity and at most 6 chips are shown at once.

There are no built-in aliases or stemming. A synonym map would have to be an
explicit, reviewed override table, never a hidden heuristic.

## 3. Commands

All commands are client-local JSON commands routed by `go/internal/app/router.go`.

### `library.hashtags.status`

```json
{}
```

Returns `schema_version`, `built`, `building`, `stale`, `entities`, `links`,
`tags`, `dirty`, `last_full_build_unix` and `last_error`.

### `library.hashtags.rebuild`

```json
{ "limit": 200, "reset": false }
```

Advances the index by at most `limit` (1–1000, default 200) entities. It drains
the dirty queue first, then resumes the resumable full pass. `reset: true` clears
the derived tables before rebuilding. Returns `processed`, `remaining`, `done`,
`entities`, `links`, `tags`, `derived`, `unchanged`, `links_removed`,
`invalid_tags` and `last_full_build_unix`. Emits `hashtags.indexed` when work was
done.

### `library.hashtags.list`

```json
{ "q": "jazz", "limit": 40, "offset": 0, "sort": "count" }
```

`q` is normalized and matched as a parameterized key prefix (never `LIKE`).
`limit` is 1–100, `offset` 0–5000, `sort` is `count` or `alpha`. Each row is
`{key, label, artist_count, album_count, track_count, total_count, known}`.

### `library.hashtags.page`

```json
{ "tag": "Jazz-Fusion", "limit": 50, "offset": 0,
  "kinds": ["artist", "album", "track"] }
```

Returns `tag`, `artists`, `albums`, `tracks`, `truncated`, `indexing`, `limit`
and `offset`. A well-formed but unknown tag returns `known: false` with empty
groups; a malformed tag returns `code: "invalid_tag"`. `limit` is 1–100 (default
50) and `offset` is 0–5000. Rows are ordered by title, then id, for stable
pagination.

### `library.hashtags.forEntities`

```json
{ "limit": 6,
  "entities": [
    { "kind": "artist", "id": "<mbid>" },
    { "kind": "album", "id": "<release-group-mbid>", "artist_mbid": "<mbid>" },
    { "kind": "track", "id": "<track_key>", "artist_mbid": "<mbid>",
      "title": "…", "artist_name": "…", "album_mbid": "…" }
  ] }
```

At most 32 entities per request. Missing or stale entities are indexed on demand
(idempotent). The optional context fields are used only to name/display an entity
that has not been seen yet; tag values always come from the sources above. The
answer is `{entities: [{kind, id, refreshed, hashtags: [{key, label,
total_count}]}]}`.

## 4. Storage and maintenance

Migration `029_hashtag_navigation.sql` adds:

* `hashtags` — normalized key, canonical label and its display rank.
* `hashtag_entity_refs` — one navigable row per artist/album/track, including the
  ids needed to open the entity and the `source_hash` of its derivation inputs.
* `hashtag_links` — `(tag_key, entity_kind, entity_id)` with the winning source,
  source rank and weight. The primary key serves the tag page and the tag list.
* `hashtag_dirty` — entity queue written by the local library write paths
  (like/unlike, playlist add, play history, saved album, followed artist).
* `hashtag_index_state` — resumable rebuild cursor, fingerprint and last error.

`library.hashtags.page` drains up to 50 dirty entities before reading, so a
just-liked track shows its tags without a full rebuild. The app drives a bounded
rebuild loop from `Main.qml` (status → batches of 200) after startup and after
`library.updated`, up to 40 batches per session. New entities are indexed on
demand when a page requests their chips.

## 5. Safety and privacy

* Every query is parameterized. `tag_key` is validated to letters/digits before
  it is used, and the list filter is a prefix range, not `LIKE` interpolation.
* Labels are rendered as plain text, never rich text or HTML.
* The index is local-only and never leaves the device. Diagnostics and logs carry
  counts, not tag labels.
* Tag values are public catalog metadata; the only user-specific data is which
  entities were opened, which the existing metadata cache already records.
