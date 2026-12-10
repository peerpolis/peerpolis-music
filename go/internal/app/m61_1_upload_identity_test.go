package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 61.1: upload rows resolve catalog identity from client-local data.
// The tests below never touch the daemon or a live store: the projection and the
// identity application are pure, and the loader/cache are exercised with fakes.

func m61_1Hash(n int) string {
	return fmt.Sprintf("%064x", n)
}

func m61_1Swarm(hash string) *pbv1.SwarmBottleneckSummary {
	return &pbv1.SwarmBottleneckSummary{
		GroupId:          "grp-m61-1",
		InfoHashV2Hex:    hash,
		SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL,
		ClientPlane:      "private",
		ActivePeers:      2,
		ConnectedSeeders: 1,
		UploadRateBps:    2048,
		TotalBytes:       100,
		CompletedBytes:   50,
		Bottleneck:       "healthy",
	}
}

func TestM61_1UploadRowResolvesAlbumIdentity(t *testing.T) {
	hash := m61_1Hash(1)
	rows := buildUploadRows([]*pbv1.SwarmBottleneckSummary{m61_1Swarm(hash)})
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	rawTitle, _ := rows[0]["title"].(string)

	index := buildUploadIdentityIndex([]uploadIdentityCandidate{{
		Hash: hash, Title: "Discovery", Artist: "Daft Punk", AlbumTitle: "Discovery",
		AlbumMBID: "rg-discovery", Source: uploadIdentitySourceCloudJob, UpdatedAt: 100,
	}}, time.Unix(1000, 0))

	out := applyUploadIdentities(rows, index, true)
	row := out[0]
	checks := map[string]any{
		"title": "Discovery", "subtitle": "Daft Punk", "album_title": "Discovery",
		"album_mbid": "rg-discovery", "artist_name": "Daft Punk",
		"identity_source":     uploadIdentitySourceCloudJob,
		"identity_confidence": uploadIdentityConfidenceHigh,
		"identity_label":      uploadIdentityCloudJobLabel,
		"can_open_album":      true,
	}
	for key, want := range checks {
		if got := row[key]; got != want {
			t.Fatalf("%s = %v, want %v", key, got, want)
		}
	}
	if row["direction"] != "up" || row["download_id"] != "swarm:"+hash {
		t.Fatalf("row identity fields changed: direction=%v download_id=%v", row["direction"], row["download_id"])
	}
	if rawTitle != shortInfoHash(hash) {
		t.Fatalf("applyUploadIdentities mutated its input title: %q", rawTitle)
	}

	// Catalog availability is an explicit input; without it the identity stays but
	// the album page is not offered.
	noCatalog := applyUploadIdentities(rows, index, false)
	if noCatalog[0]["title"] != "Discovery" || noCatalog[0]["can_open_album"] != false {
		t.Fatalf("catalog gate = %v/%v", noCatalog[0]["title"], noCatalog[0]["can_open_album"])
	}
}

func TestM61_1UploadRowFallsBackToHash(t *testing.T) {
	hash := m61_1Hash(2)
	rows := buildUploadRows([]*pbv1.SwarmBottleneckSummary{m61_1Swarm(hash)})
	index := buildUploadIdentityIndex(nil, time.Unix(1000, 0))
	row := applyUploadIdentities(rows, index, true)[0]

	if row["title"] != uploadIdentityUnknownTitle {
		t.Fatalf("fallback title = %v, want %q", row["title"], uploadIdentityUnknownTitle)
	}
	if row["subtitle"] != shortInfoHash(hash) {
		t.Fatalf("fallback subtitle = %v, want %q", row["subtitle"], shortInfoHash(hash))
	}
	for key, want := range map[string]any{
		"album_title": "", "album_mbid": "", "artist_name": "",
		"identity_source": uploadIdentitySourceNone, "identity_confidence": uploadIdentityConfidenceNone,
		"identity_label": uploadIdentityUnknownLabel, "can_open_album": false,
	} {
		if row[key] != want {
			t.Fatalf("%s = %v, want %v", key, row[key], want)
		}
	}
}

func TestM61_1UploadIdentityIndexIsBounded(t *testing.T) {
	now := time.Unix(1000, 0)
	candidates := make([]uploadIdentityCandidate, 0, maxUploadIdentityCandidates+1)
	for i := 1; i <= maxUploadIdentityCandidates+1; i++ {
		candidates = append(candidates, uploadIdentityCandidate{
			Hash: m61_1Hash(i), Title: fmt.Sprintf("Album %d", i),
			Source: uploadIdentitySourceSession, UpdatedAt: int64(i),
		})
	}
	index := buildUploadIdentityIndex(candidates, now)
	if len(index.byHash) != maxUploadIdentityEntries {
		t.Fatalf("entries = %d, want %d", len(index.byHash), maxUploadIdentityEntries)
	}
	if _, ok := index.lookup(m61_1Hash(maxUploadIdentityCandidates + 1)); !ok {
		t.Fatal("the newest candidate must survive the cap")
	}
	if _, ok := index.lookup(m61_1Hash(1)); ok {
		t.Fatal("the oldest candidate must be dropped by the cap")
	}

	// TTL: two reads within 30 s share one build; a read after the TTL reloads.
	cache := &uploadIdentityCache{ttl: uploadIdentityIndexTTL}
	loads := 0
	load := func() *uploadIdentityIndex {
		loads++
		return &uploadIdentityIndex{byHash: map[string]uploadIdentity{}, builtAt: now}
	}
	cache.get(now, load)
	cache.get(now.Add(29*time.Second), load)
	if loads != 1 {
		t.Fatalf("loads inside TTL = %d, want 1", loads)
	}
	cache.get(now.Add(uploadIdentityIndexTTL+time.Second), load)
	if loads != 2 {
		t.Fatalf("loads after TTL = %d, want 2", loads)
	}
}

func TestM61_1UploadIdentityPrecedence(t *testing.T) {
	now := time.Unix(1000, 0)
	hash := m61_1Hash(10)
	base := []uploadIdentityCandidate{
		{Hash: hash, Title: "Session Title", AlbumMBID: "rg-session", Source: uploadIdentitySourceSession, UpdatedAt: 1},
		{Hash: hash, Title: "Cloud Title", AlbumMBID: "rg-cloud", Source: uploadIdentitySourceCloudJob, UpdatedAt: 2},
		{Hash: hash, Title: "Album Cache Title", AlbumMBID: "rg-cache", Source: uploadIdentitySourceAlbumCache, UpdatedAt: 3},
		{Hash: hash, Title: "Track Cache Title", AlbumMBID: "rg-track", Source: uploadIdentitySourceTrackCache, UpdatedAt: 4},
		{Hash: hash, Title: "Discography Title", Source: uploadIdentitySourceDiscog, UpdatedAt: 5},
	}

	build := func(candidates []uploadIdentityCandidate) uploadIdentity {
		t.Helper()
		index := buildUploadIdentityIndex(candidates, now)
		identity, ok := index.lookup(hash)
		if !ok {
			t.Fatal("hash did not resolve")
		}
		return identity
	}

	if got := build(base).Title; got != "Session Title" {
		t.Fatalf("top precedence = %q, want Session Title", got)
	}
	if got := build(base[1:]).Title; got != "Cloud Title" {
		t.Fatalf("without session = %q, want Cloud Title", got)
	}
	if got := build(base[3:]).Title; got != "Track Cache Title" {
		t.Fatalf("without session/cloud/cache = %q, want Track Cache Title", got)
	}

	// Same rank: the newest update wins, not the input order.
	newer := []uploadIdentityCandidate{
		{Hash: hash, Title: "Older", Source: uploadIdentitySourceCloudJob, UpdatedAt: 10},
		{Hash: hash, Title: "Newer", Source: uploadIdentitySourceCloudJob, UpdatedAt: 20},
	}
	if got := build(newer).Title; got != "Newer" {
		t.Fatalf("same-rank winner = %q, want Newer", got)
	}

	// Full tie: deterministic by album MBID.
	tie := []uploadIdentityCandidate{
		{Hash: hash, Title: "Zeta", AlbumMBID: "rg-z", Source: uploadIdentitySourceCloudJob, UpdatedAt: 10},
		{Hash: hash, Title: "Alpha", AlbumMBID: "rg-a", Source: uploadIdentitySourceCloudJob, UpdatedAt: 10},
	}
	if got := build(tie).Title; got != "Alpha" {
		t.Fatalf("tie-break winner = %q, want Alpha", got)
	}

	// v1-only, expired and title-less candidates are not identities.
	if _, ok := buildUploadIdentityIndex([]uploadIdentityCandidate{
		{Hash: strings.Repeat("a", 40), Title: "V1", Source: uploadIdentitySourceCloudJob},
	}, now).lookup(strings.Repeat("a", 40)); ok {
		t.Fatal("a v1 hash must never become a v2 identity")
	}
	expired := buildUploadIdentityIndex([]uploadIdentityCandidate{{
		Hash: hash, Title: "Expired", Source: uploadIdentitySourceTrackCache, ExpiresAt: now.Unix(),
	}}, now)
	if _, ok := expired.lookup(hash); ok {
		t.Fatal("an expired candidate must be dropped")
	}
	untitled := buildUploadIdentityIndex([]uploadIdentityCandidate{{
		Hash: hash, Title: "", Source: uploadIdentitySourceCloudJob,
	}}, now)
	if _, ok := untitled.lookup(hash); ok {
		t.Fatal("a title-less candidate without an MBID is not an identity")
	}

	// MBID-only identity is accepted and still enables the album page.
	mbidOnly := buildUploadIdentityIndex([]uploadIdentityCandidate{{
		Hash: hash, AlbumMBID: "rg-only", Source: uploadIdentitySourceCloudJob,
	}}, now)
	identity, ok := mbidOnly.lookup(hash)
	if !ok || identity.AlbumMBID != "rg-only" || identity.Title != "" {
		t.Fatalf("MBID-only identity = %+v ok=%v", identity, ok)
	}
	row := map[string]any{
		"direction": "up", "info_hash_v2_hex": hash, "title": shortInfoHash(hash),
		"subtitle": "Private swarm", "actions": map[string]any{}, "items": []map[string]any{},
	}
	applied := applyUploadIdentities([]map[string]any{row}, mbidOnly, true)[0]
	if applied["title"] != uploadIdentityUnknownTitle || applied["can_open_album"] != true {
		t.Fatalf("MBID-only row = %v/%v", applied["title"], applied["can_open_album"])
	}
}

func TestM61_1UploadIdentityLoaderIsBounded(t *testing.T) {
	ctx := context.Background()
	makeCandidates := func(name string, n int, source string) []uploadIdentityCandidate {
		out := make([]uploadIdentityCandidate, 0, n)
		for i := 0; i < n; i++ {
			out = append(out, uploadIdentityCandidate{
				Hash: m61_1Hash(i + 1), Title: name, Source: source,
			})
		}
		return out
	}
	sources := []uploadIdentitySource{
		{Name: "cloud", Limit: 2, Fetch: func(context.Context, int) ([]uploadIdentityCandidate, error) {
			return makeCandidates("cloud", 10, uploadIdentitySourceCloudJob), nil
		}},
		{Name: "album", Limit: 3, Fetch: func(context.Context, int) ([]uploadIdentityCandidate, error) {
			return makeCandidates("album", 10, uploadIdentitySourceAlbumCache), nil
		}},
		{Name: "broken", Limit: 100, Fetch: func(context.Context, int) ([]uploadIdentityCandidate, error) {
			return nil, errors.New("store unavailable")
		}},
		{Name: "discography", Limit: 4, Fetch: func(context.Context, int) ([]uploadIdentityCandidate, error) {
			return makeCandidates("discography", 10, uploadIdentitySourceDiscog), nil
		}},
	}
	sessions := makeCandidates("session", maxUploadIdentitySessionRows+100, uploadIdentitySourceSession)
	got := loadUploadIdentityCandidates(ctx, sources, sessions)
	if len(got) != maxUploadIdentitySessionRows+2+3+4 {
		t.Fatalf("loaded = %d, want %d", len(got), maxUploadIdentitySessionRows+2+3+4)
	}
	bySource := map[string]int{}
	for _, candidate := range got {
		bySource[candidate.Source]++
	}
	if bySource[uploadIdentitySourceSession] != maxUploadIdentitySessionRows ||
		bySource[uploadIdentitySourceCloudJob] != 2 ||
		bySource[uploadIdentitySourceAlbumCache] != 3 ||
		bySource[uploadIdentitySourceDiscog] != 4 {
		t.Fatalf("per-source caps = %+v", bySource)
	}

	// Hard total cap: a single oversized source cannot inflate the candidate set.
	oversized := []uploadIdentitySource{{
		Name: "huge", Limit: maxUploadIdentityCandidates * 2,
		Fetch: func(context.Context, int) ([]uploadIdentityCandidate, error) {
			return makeCandidates("huge", maxUploadIdentityCandidates*2, uploadIdentitySourceCloudJob), nil
		},
	}}
	if got := loadUploadIdentityCandidates(ctx, oversized, nil); len(got) != maxUploadIdentityCandidates {
		t.Fatalf("total cap = %d, want %d", len(got), maxUploadIdentityCandidates)
	}

	// A failing source is skipped, not fatal.
	onlyBroken := loadUploadIdentityCandidates(ctx, sources[2:3], nil)
	if len(onlyBroken) != 0 {
		t.Fatalf("broken source produced %d candidates", len(onlyBroken))
	}
}

func TestM61_1TransferV2HashOnly(t *testing.T) {
	v1 := strings.Repeat("a", 40)
	v2 := m61_1Hash(77)
	hashes := v2HashesFromTelemetry([]telemetryRow{
		{TransferID: "v1", InfoHash: v1},
		{TransferID: "v2", InfoHash: v2},
		{TransferID: "empty", InfoHash: ""},
	})
	if len(hashes) != 1 || hashes["v2"] != v2 {
		t.Fatalf("v2 hashes = %+v", hashes)
	}
	if _, ok := hashes["v1"]; ok {
		t.Fatal("a 40-hex v1 hash must not be attached as v2")
	}
}

func TestM61_1SessionCandidatesCarryAlbumAndTrackTitles(t *testing.T) {
	hash := m61_1Hash(88)
	rows := []map[string]any{
		{
			"download_id": "dl-album", "scope_type": "album", "title": "Discovery",
			"artist_name": "Daft Punk", "album_mbid": "rg-discovery",
			"info_hash_v2_hex": hash, "updated_at": int64(10),
		},
		{
			"download_id": "dl-track", "scope_type": "track", "title": "One More Time",
			"artist_name": "Daft Punk", "album_mbid": "",
			"info_hash_v2_hex": m61_1Hash(89), "updated_at": int64(11),
		},
		{"download_id": "dl-nohash", "scope_type": "album", "title": "No Hash"},
	}
	candidates := uploadIdentityCandidatesFromSessions(rows)
	if len(candidates) != 2 {
		t.Fatalf("candidates = %d, want 2", len(candidates))
	}
	if candidates[0].AlbumTitle != "Discovery" || candidates[0].Title != "Discovery" {
		t.Fatalf("album candidate = %+v", candidates[0])
	}
	if candidates[1].Title != "One More Time" || candidates[1].AlbumTitle != "" {
		t.Fatalf("track candidate = %+v", candidates[1])
	}
}
