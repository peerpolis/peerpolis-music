package app

import (
	"strings"
	"testing"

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
