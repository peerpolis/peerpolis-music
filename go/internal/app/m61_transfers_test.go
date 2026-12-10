package app

import (
	"strings"
	"testing"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// UI M61: the Transfers surface merges downloads with uploads, never duplicates a
// transfer, never mutates its inputs and gates the peer detail on Core M32.

func m61Download(hash, title string) map[string]any {
	return map[string]any{"info_hash_v2_hex": hash, "title": title, "state": "downloading"}
}

func m61Upload(hash string) map[string]any {
	return map[string]any{"info_hash_v2_hex": hash, "direction": "up", "title": shortInfoHash(hash), "state": "seeding"}
}

func TestM61TransfersMergesDownloadsAndUploads(t *testing.T) {
	downloads := []map[string]any{m61Download("aa", "Album A")}
	uploads := []map[string]any{m61Upload("bb"), m61Upload("cc")}
	merged, dropped := mergeTransferRows(downloads, uploads)
	if len(merged) != 3 || dropped != 0 {
		t.Fatalf("merged=%d dropped=%d, want 3/0", len(merged), dropped)
	}
	if merged[0]["direction"] != "down" {
		t.Fatalf("download direction = %v", merged[0]["direction"])
	}
	if merged[1]["direction"] != "up" || merged[2]["direction"] != "up" {
		t.Fatalf("upload directions = %v/%v", merged[1]["direction"], merged[2]["direction"])
	}
}

func TestM61TransfersDedupeByInfoHash(t *testing.T) {
	downloads := []map[string]any{m61Download("dup-hash", "Album A")}
	uploads := []map[string]any{m61Upload("dup-hash"), m61Upload("other")}
	merged, dropped := mergeTransferRows(downloads, uploads)
	if dropped != 1 || len(merged) != 2 {
		t.Fatalf("dedupe = dropped %d merged %d, want 1/2", dropped, len(merged))
	}
	if merged[1]["info_hash_v2_hex"] != "other" {
		t.Fatalf("wrong upload survived: %v", merged[1])
	}
}

func TestM61TransfersNeverMutatesTransfers(t *testing.T) {
	downloads := []map[string]any{{"title": "no hash", "state": "downloading"}}
	uploads := []map[string]any{m61Upload("hh")}
	merged, _ := mergeTransferRows(downloads, uploads)
	if len(merged) != 2 {
		t.Fatalf("rows without identity must still be kept: %d", len(merged))
	}
	if _, injected := downloads[0]["direction"]; injected {
		t.Fatal("merge mutated the download input")
	}
	if uploads[0]["direction"] != "up" {
		t.Fatal("merge mutated the upload input")
	}
}

func TestM61TransfersCapabilityGateForPeerDetail(t *testing.T) {
	out := encodeTransfersPeersError(status.Error(codes.Unimplemented, "unknown method"))
	if !strings.Contains(string(out), `"unsupported"`) {
		t.Fatalf("Unimplemented did not map to unsupported: %s", out)
	}
	out = encodeTransfersPeersError(status.Error(codes.Unavailable, "daemon down"))
	if !strings.Contains(string(out), `"daemon_error"`) {
		t.Fatalf("transport error did not map to daemon_error: %s", out)
	}
}

func m61SwarmPeer(id string, seeder bool, progress uint32) *pbv1.SwarmPeerDetail {
	return &pbv1.SwarmPeerDetail{
		PeerIdShort:      id,
		Addr:             "203.0.113.9:6881",
		Client:           "qBittorrent/5",
		ProgressPermille: progress,
		Seeder:           seeder,
	}
}

// Zero-peer seeding must never look idle: the row carries an explicit waiting
// state and a "Seeding" availability/source label.
func TestM61TransfersZeroPeerSeedingIsHonest(t *testing.T) {
	upload := map[string]any{
		"download_id":      "swarm:abc",
		"kind":             "seeding",
		"direction":        "up",
		"state":            "seeding",
		"peer_state":       "waiting",
		"client_plane":     "private",
		"info_hash_v2_hex": strings.Repeat("a", 64),
		"group_id":         "grp-1",
		"peers":            0,
		"seeders":          0,
		"upload_bps":       int64(0),
	}
	rows := annotateTransferRows([]map[string]any{upload})
	if len(rows) != 1 {
		t.Fatalf("rows = %d, want 1", len(rows))
	}
	row := rows[0]
	if row["direction_label"] != "Upload" || row["availability_label"] != "Seeding" {
		t.Fatalf("zero-peer upload lost its direction: %v/%v", row["direction_label"], row["availability_label"])
	}
	labels, _ := row["source_labels"].([]string)
	if !m61HasString(labels, "Group swarm") || !m61HasString(labels, "Seeding") {
		t.Fatalf("source labels = %v", labels)
	}
	if row["peer_state"] != "waiting" {
		t.Fatalf("peer_state = %v, want waiting", row["peer_state"])
	}
	if !transferHasPeerDetail(row) {
		t.Fatal("a group plus 64-character hash must offer peer detail")
	}
	// The projection must not mutate the caller's row.
	if _, injected := upload["direction_label"]; injected {
		t.Fatal("annotation mutated the input row")
	}
}

func TestM61TransfersAnnotationsAreAdditiveOnly(t *testing.T) {
	download := map[string]any{"download_id": "dl-1", "state": "active", "download_bps": int64(1200)}
	rows := annotateTransferRows([]map[string]any{download})
	if rows[0]["direction"] != "down" || rows[0]["direction_label"] != "Download" {
		t.Fatalf("download direction = %v/%v", rows[0]["direction"], rows[0]["direction_label"])
	}
	if rows[0]["rate_bps"] != int64(1200) {
		t.Fatalf("rate_bps = %v, want 1200", rows[0]["rate_bps"])
	}
	if _, ok := download["direction"]; ok {
		t.Fatal("annotation mutated the input map")
	}
	if transferHasPeerDetail(download) {
		t.Fatal("a row without group and hash must not claim peer detail")
	}
}

func TestM61TransfersPeerDetailSortedAndCapped(t *testing.T) {
	peers := []*pbv1.SwarmPeerDetail{
		m61SwarmPeer("pebble", false, 900),
		m61SwarmPeer("alpha", true, 1000),
		m61SwarmPeer("gamma", false, 100),
		nil,
	}
	rows, total := swarmPeerRows(peers, 2)
	if total != 3 || len(rows) != 2 {
		t.Fatalf("rows=%d total=%d, want 2/3", len(rows), total)
	}
	// Seeders first, then the most complete peer; nil peers are dropped.
	if rows[0]["peer_id_short"] != "alpha" || rows[1]["peer_id_short"] != "pebble" {
		t.Fatalf("unexpected order: %v, %v", rows[0]["peer_id_short"], rows[1]["peer_id_short"])
	}
	if rows[0]["seeder"] != true {
		t.Fatal("seeder flag lost")
	}
}

func TestM61TransfersPeerLimitClamped(t *testing.T) {
	cases := map[uint32]uint32{0: 100, 50: 50, 200: 200, 201: 200, 5000: 200}
	for in, want := range cases {
		if got := normalizeSwarmPeerLimit(in); got != want {
			t.Fatalf("normalizeSwarmPeerLimit(%d) = %d, want %d", in, got, want)
		}
	}
}

func m61HasString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
