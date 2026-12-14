package app

import (
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 86: Core M40 display metadata only fills upload rows that the
// local UI M61.1 identity index did not resolve. These tests are pure: no daemon,
// no store and no network.

func m86Swarm(hash, title, artist, album string) *pbv1.SwarmBottleneckSummary {
	return &pbv1.SwarmBottleneckSummary{
		GroupId:          "grp-m86",
		InfoHashV2Hex:    hash,
		SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
		ClientPlane:      "private",
		ActivePeers:      1,
		ConnectedSeeders: 1,
		TotalBytes:       100,
		CompletedBytes:   100,
		Bottleneck:       "healthy",
		DisplayTitle:     title,
		DisplayArtist:    artist,
		DisplayAlbum:     album,
	}
}

func m86EmptyIndex() *uploadIdentityIndex {
	return buildUploadIdentityIndex(nil, time.Unix(1000, 0))
}

func m86Annotate(swarm *pbv1.SwarmBottleneckSummary, index *uploadIdentityIndex, catalogAvailable bool) map[string]any {
	rows := buildUploadRows([]*pbv1.SwarmBottleneckSummary{swarm})
	return applyCoreSwarmDisplay(applyUploadIdentities(rows, index, catalogAvailable))[0]
}

func TestM86UploadRowCoreDisplayMetadata(t *testing.T) {
	hash := m61_1Hash(2101)
	swarm := m86Swarm(hash, "Discovery", "Daft Punk", "Discovery")
	rows := buildUploadRows([]*pbv1.SwarmBottleneckSummary{swarm})
	if rows[0]["title"] != shortInfoHash(hash) {
		t.Fatalf("projection title = %v, want the short hash", rows[0]["title"])
	}
	if rows[0]["core_display_title"] != "Discovery" || rows[0]["core_display_artist"] != "Daft Punk" {
		t.Fatalf("projection did not carry the core fields: %+v", rows[0])
	}

	row := applyCoreSwarmDisplay(applyUploadIdentities(rows, m86EmptyIndex(), false))[0]
	checks := map[string]any{
		"title":               "Discovery",
		"subtitle":            "Daft Punk",
		"album_title":         "Discovery",
		"artist_name":         "Daft Punk",
		"album_mbid":          "",
		"identity_source":     uploadIdentitySourceCoreManifest,
		"identity_confidence": uploadIdentityConfidenceLow,
		"identity_label":      uploadIdentityCoreManifestLabel,
		"can_open_album":      false,
	}
	for key, want := range checks {
		if got := row[key]; got != want {
			t.Fatalf("%s = %v, want %v", key, got, want)
		}
	}
	for _, key := range []string{"core_display_title", "core_display_artist", "core_display_album"} {
		if _, ok := row[key]; ok {
			t.Fatalf("internal key %q leaked into the row", key)
		}
	}
	if rows[0]["title"] != shortInfoHash(hash) {
		t.Fatal("applyCoreSwarmDisplay mutated its input")
	}
	if row["direction"] != "up" || row["download_id"] != "swarm:"+hash {
		t.Fatalf("row identity changed: direction=%v download_id=%v", row["direction"], row["download_id"])
	}
}

func TestM86CoreDisplayTitleFallsBackToAlbum(t *testing.T) {
	hash := m61_1Hash(2102)
	row := m86Annotate(m86Swarm(hash, "", "Miles Davis", "Kind of Blue"), m86EmptyIndex(), false)
	if row["title"] != "Kind of Blue" {
		t.Fatalf("title = %v, want the album fallback", row["title"])
	}
	if row["subtitle"] != "Miles Davis" {
		t.Fatalf("subtitle = %v, want the artist", row["subtitle"])
	}
	if row["album_title"] != "Kind of Blue" || row["artist_name"] != "Miles Davis" {
		t.Fatalf("album/artist = %v/%v", row["album_title"], row["artist_name"])
	}
}

func TestM86LocalIndexWinsOverCoreMetadata(t *testing.T) {
	hash := m61_1Hash(2103)
	swarm := m86Swarm(hash, "Core Title", "Core Artist", "Core Album")
	index := buildUploadIdentityIndex([]uploadIdentityCandidate{{
		Hash: hash, Title: "Discovery", Artist: "Daft Punk", AlbumTitle: "Discovery",
		AlbumMBID: "rg-discovery", Source: uploadIdentitySourceCloudJob, UpdatedAt: 100,
	}}, time.Unix(1000, 0))
	row := m86Annotate(swarm, index, true)

	if row["title"] != "Discovery" || row["artist_name"] != "Daft Punk" {
		t.Fatalf("local index did not win: %v/%v", row["title"], row["artist_name"])
	}
	if row["identity_source"] != uploadIdentitySourceCloudJob {
		t.Fatalf("identity_source = %v, want the local source", row["identity_source"])
	}
	if row["can_open_album"] != true || row["album_mbid"] != "rg-discovery" {
		t.Fatalf("local album action was lost: %v/%v", row["can_open_album"], row["album_mbid"])
	}
}

func TestM86CoreDisplayEmptyKeepsFallback(t *testing.T) {
	hash := m61_1Hash(2104)
	row := m86Annotate(m86Swarm(hash, "", "", ""), m86EmptyIndex(), true)

	if row["title"] != uploadIdentityUnknownTitle {
		t.Fatalf("fallback title = %v, want %q", row["title"], uploadIdentityUnknownTitle)
	}
	if row["subtitle"] != shortInfoHash(hash) {
		t.Fatalf("fallback subtitle = %v, want the short hash", row["subtitle"])
	}
	for key, want := range map[string]any{
		"album_title": "", "album_mbid": "", "artist_name": "",
		"identity_source":     uploadIdentitySourceNone,
		"identity_confidence": uploadIdentityConfidenceNone,
		"identity_label":      uploadIdentityUnknownLabel,
		"can_open_album":      false,
	} {
		if got := row[key]; got != want {
			t.Fatalf("%s = %v, want %v", key, got, want)
		}
	}
}

func TestM86CoreDisplayNeverOpensAlbum(t *testing.T) {
	hash := m61_1Hash(2105)
	row := m86Annotate(m86Swarm(hash, "Discovery", "Daft Punk", "Discovery"), m86EmptyIndex(), true)

	if row["identity_source"] != uploadIdentitySourceCoreManifest {
		t.Fatalf("identity_source = %v, want %q", row["identity_source"], uploadIdentitySourceCoreManifest)
	}
	if row["can_open_album"] != false || row["album_mbid"] != "" {
		t.Fatalf("core metadata enabled the album page: %v/%v", row["can_open_album"], row["album_mbid"])
	}
}

func TestM86OldDaemonKeepsFallback(t *testing.T) {
	// An older daemon leaves the Core M40 fields empty; that must be identical to
	// the pre-M86 fallback, not an error or a guessed title.
	hash := m61_1Hash(2106)
	swarm := m86Swarm(hash, "", "", "")
	for _, key := range []string{"core_display_title", "core_display_artist", "core_display_album"} {
		if _, ok := buildUploadRows([]*pbv1.SwarmBottleneckSummary{swarm})[0][key]; ok {
			t.Fatalf("empty core field %q was carried", key)
		}
	}
	row := m86Annotate(swarm, m86EmptyIndex(), true)
	if row["identity_source"] != uploadIdentitySourceNone {
		t.Fatalf("old-daemon row = %v, want the honest fallback", row["identity_source"])
	}
}

func TestM86DiagnosticsDTOExposesDisplayFields(t *testing.T) {
	dto := toSwarmBottleneckDTO(&pbv1.SwarmBottleneckSummary{
		GroupId:          "grp-m86",
		InfoHashV2Hex:    m61_1Hash(2107),
		SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_ISOLATED,
		ClientPlane:      "private",
		ActivePeers:      2,
		ConnectedSeeders: 1,
		TotalBytes:       100,
		CompletedBytes:   50,
		Bottleneck:       "healthy",
		DisplayTitle:     "Discovery",
		DisplayArtist:    "Daft Punk",
		DisplayAlbum:     "Discovery",
	})
	if dto.DisplayTitle != "Discovery" || dto.DisplayArtist != "Daft Punk" || dto.DisplayAlbum != "Discovery" {
		t.Fatalf("DTO display = %q/%q/%q", dto.DisplayTitle, dto.DisplayArtist, dto.DisplayAlbum)
	}
	if dto.GroupID != "grp-m86" || dto.Bottleneck != "healthy" || dto.ActivePeers != 2 {
		t.Fatalf("DTO existing fields changed: %+v", dto)
	}
	if empty := toSwarmBottleneckDTO(nil); empty.DisplayTitle != "" || empty.GroupID != "" {
		t.Fatalf("nil summary = %+v", empty)
	}
}
