package library

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func m89WAVBytes() []byte {
	buf := make([]byte, 44)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)      // PCM
	binary.LittleEndian.PutUint16(buf[22:24], 2)      // stereo
	binary.LittleEndian.PutUint32(buf[24:28], 44100)  // sample rate
	binary.LittleEndian.PutUint32(buf[28:32], 176400) // byte rate
	binary.LittleEndian.PutUint16(buf[32:34], 4)      // block align
	binary.LittleEndian.PutUint16(buf[34:36], 16)     // bits per sample
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], 0)
	return buf
}

func TestM89OfflinePinPreservesOriginalSourceProvenance(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	db, err := Open(ctx, filepath.Join(tmp, "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()

	wav := m89WAVBytes()
	mediaDir := filepath.Join(tmp, "media")
	if err := os.MkdirAll(mediaDir, 0o755); err != nil {
		t.Fatal(err)
	}
	trackFile := filepath.Join(mediaDir, "track.wav")
	if err := os.WriteFile(trackFile, wav, 0o644); err != nil {
		t.Fatal(err)
	}
	fileURL := "file://" + filepath.ToSlash(trackFile)

	hash40 := strings.Repeat("a", 40)
	sources := map[string]*OfflineResolvedSource{
		"rec-bt": {
			Tier: 4, StreamURL: fileURL, FileName: "track.wav", SizeBytes: uint64(len(wav)),
			InfoHash: hash40, ProviderKind: "torznab", ProviderName: "RuTracker",
			Delivery: "swarm", ReleaseTitle: "Discovery FLAC",
		},
		"rec-debrid": {
			Tier: 4, StreamURL: fileURL, FileName: "track.wav", SizeBytes: uint64(len(wav)),
			ProviderKind: "debrid", ProviderName: "Real-Debrid", Delivery: "debrid",
			DebridProviderName: "Real-Debrid", ReleaseTitle: "Discovery Debrid",
		},
		"rec-archive": {
			Tier: 4, StreamURL: fileURL, FileName: "track.wav", SizeBytes: uint64(len(wav)),
			ProviderKind: "archive_org", ProviderName: "Internet Archive", Delivery: "archive",
			ReleaseTitle: "Discovery Archive",
		},
		"rec-youtube": {
			Tier: 4, StreamURL: fileURL, FileName: "track.wav", SizeBytes: uint64(len(wav)),
			ProviderKind: "youtube_music", ProviderName: "YouTube Music", Delivery: "youtube_music",
			ReleaseTitle: "Discovery YouTube", YouTubeVideoID: "yt-m89",
		},
	}
	store := NewOfflinePinStore(db)
	mgr := NewOfflinePinManager(store, filepath.Join(tmp, "offline"), &mockOfflineResolver{sources: sources}, nil, nil)

	items := []OfflinePinItem{
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-bt", Title: "One", ArtistName: "Artist", AlbumTitle: "Discovery"}},
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-debrid", Title: "Two", ArtistName: "Artist", AlbumTitle: "Discovery"}},
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-archive", Title: "Three", ArtistName: "Artist", AlbumTitle: "Discovery"}},
		{Spec: OfflineTrackSpec{RecordingMBID: "rec-youtube", Title: "Four", ArtistName: "Artist", AlbumTitle: "Discovery"}},
	}
	res, err := mgr.PinItemsWithOptions(ctx, OfflineScopeAlbum, "alb-m89", items, OfflinePinOptions{ExpectedTotalTracks: 4})
	if err != nil {
		t.Fatalf("PinItems: %v", err)
	}
	if res.PinnedCount != 4 || res.ErrorCount != 0 {
		t.Fatalf("pin result = %+v", res)
	}

	checks := []struct {
		key, kind, name, delivery, release string
	}{
		{"rec-bt", "torznab", "RuTracker", "swarm", "Discovery FLAC"},
		{"rec-debrid", "debrid", "Real-Debrid", "debrid", "Discovery Debrid"},
		{"rec-archive", "archive_org", "Internet Archive", "archive", "Discovery Archive"},
		{"rec-youtube", "youtube_music", "YouTube Music", "youtube_music", "Discovery YouTube"},
	}
	for _, want := range checks {
		pin, ok, err := store.GetPin(ctx, OfflineScopeAlbum, "alb-m89", want.key)
		if err != nil || !ok {
			t.Fatalf("get pin %s: ok=%v err=%v", want.key, ok, err)
		}
		if pin.Status != OfflineStatusPinned {
			t.Fatalf("%s status = %q", want.key, pin.Status)
		}
		if pin.OriginProviderKind != want.kind || pin.OriginProviderName != want.name ||
			pin.OriginDelivery != want.delivery || pin.OriginReleaseTitle != want.release {
			t.Fatalf("%s provenance = kind=%q name=%q delivery=%q release=%q", want.key,
				pin.OriginProviderKind, pin.OriginProviderName, pin.OriginDelivery, pin.OriginReleaseTitle)
		}
		if pin.Codec != "WAV" || pin.SampleRateHz != 44100 || pin.BitDepth != 16 || pin.Channels != 2 {
			t.Fatalf("%s probed quality = codec=%q rate=%d depth=%d channels=%d", want.key,
				pin.Codec, pin.SampleRateHz, pin.BitDepth, pin.Channels)
		}
		if pin.BitrateKbps <= 0 {
			t.Fatalf("%s expected probed bitrate, got %d", want.key, pin.BitrateKbps)
		}
	}
	btPin, _, _ := store.GetPin(ctx, OfflineScopeAlbum, "alb-m89", "rec-bt")
	if btPin.OriginInfoHash != hash40 {
		t.Fatalf("v1 info hash not preserved: %q", btPin.OriginInfoHash)
	}
	// Generic tier labels must never overwrite a specific provider name.
	if err := store.UpdatePinProvenance(ctx, btPin.PinID, OfflinePinProvenance{
		ProviderKind: "torznab", ProviderName: "Offline Library", Delivery: "swarm", SourceLabel: "Offline Pin",
	}); err != nil {
		t.Fatalf("generic update: %v", err)
	}
	after, _, _ := store.GetPin(ctx, OfflineScopeAlbum, "alb-m89", "rec-bt")
	if after.OriginProviderName != "RuTracker" || after.OriginSourceLabel == "Offline Pin" {
		t.Fatalf("generic label overwrote specific provenance: %+v", after)
	}
}

func TestM89ExistingPinsBackfillProvenanceFromSessionsAndAffinity(t *testing.T) {
	ctx := context.Background()
	db, err := Open(ctx, filepath.Join(t.TempDir(), "music.db"))
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer db.Close()
	store := NewOfflinePinStore(db)

	hash40 := strings.Repeat("b", 40)
	affJSON := `{"kind":"public_swarm","provider_kind":"torznab","provider_name":"RuTracker","release_title":"Affinity Album FLAC","info_hash":"` + hash40 + `"}`
	if err := db.SQL().QueryRowContext(ctx, `SELECT 1`).Scan(new(int)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO track_source_affinity(track_key, affinity_json, updated_at_unix) VALUES(?, ?, 100)`,
		"rec-aff", affJSON); err != nil {
		t.Fatalf("insert affinity: %v", err)
	}

	localPath := filepath.Join(t.TempDir(), "legacy.wav")
	if err := os.WriteFile(localPath, m89WAVBytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	pinAff, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-backfill", TrackKey: "rec-aff",
		RecordingMBID: "rec-aff", Title: "Affinity Track", Artist: "Artist",
		LocalPath: localPath, SizeBytes: 44, Status: OfflineStatusPinned,
	})
	if err != nil {
		t.Fatal(err)
	}
	pinSession, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeAlbum, ScopeID: "alb-session", TrackKey: "rec-session",
		RecordingMBID: "rec-session", Title: "Session Track", Artist: "Artist",
		SizeBytes: 1234, Status: OfflineStatusPinned,
	})
	if err != nil {
		t.Fatal(err)
	}
	pinDaemon, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: "rec-daemon", TrackKey: "rec-daemon",
		RecordingMBID: "rec-daemon", Title: "Daemon Track", Artist: "Artist",
		ContentID: "sha256:daemon-m89", SizeBytes: 999, Status: OfflineStatusPinned,
	})
	if err != nil {
		t.Fatal(err)
	}
	pinUnknown, err := store.UpsertPin(ctx, OfflinePin{
		ScopeType: OfflineScopeTrack, ScopeID: "rec-unknown", TrackKey: "rec-unknown",
		RecordingMBID: "rec-unknown", Title: "Unknown Track", Artist: "Artist",
		SizeBytes: 500, Status: OfflineStatusPinned,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO download_sessions(session_id, scope_type, scope_id, scope_key, kind, title,
		 source_kind, state, source_tier, source_visibility, source_provider_name,
		 source_release_title, source_codec, source_quality, total_tracks, completed_tracks,
		 started_at, finished_at, updated_at)
		 VALUES('sess-m89', 'album', 'alb-session', 'album:alb-session', 'album', 'Session Album',
		 'user', 'completed', 4, 'PUBLIC_OPEN', 'Internet Archive',
		 'Archive Session Album', 'FLAC', '24-bit/96 kHz', 1, 1, 100, 200, 200)`); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if _, err := db.SQL().ExecContext(ctx,
		`INSERT INTO download_session_tracks(session_id, ordinal, track_key, recording_mbid,
		 title, artist_name, state, percent, verification_state)
		 VALUES('sess-m89', 0, 'rec-session', 'rec-session', 'Session Track', 'Artist', 'pinned', 100, 'verified')`); err != nil {
		t.Fatalf("insert session track: %v", err)
	}

	lookup := func(context.Context) map[string]DaemonLibraryProvenance {
		return map[string]DaemonLibraryProvenance{
			"sha256:daemon-m89": {
				Provenance: OfflinePinProvenance{
					ProviderKind: "youtube_music", ProviderName: "YouTube Music",
					Delivery: "youtube_music", ReleaseTitle: "Daemon YouTube Album",
				},
				Quality: OfflineAudioQuality{Codec: "OPUS", BitrateKbps: 160},
			},
		}
	}
	if err := store.BackfillProvenance(ctx, lookup); err != nil {
		t.Fatalf("BackfillProvenance: %v", err)
	}

	aff, _, _ := store.GetPin(ctx, OfflineScopeAlbum, "alb-backfill", "rec-aff")
	if aff.OriginProviderKind != "torznab" || aff.OriginProviderName != "RuTracker" ||
		aff.OriginDelivery != "swarm" || aff.OriginReleaseTitle != "Affinity Album FLAC" {
		t.Fatalf("affinity backfill = %+v", aff)
	}
	if aff.OriginInfoHash != hash40 {
		t.Fatalf("affinity info hash = %q", aff.OriginInfoHash)
	}
	if aff.Codec != "WAV" || aff.SampleRateHz != 44100 {
		t.Fatalf("affinity pin quality not probed backfill: %+v", aff)
	}
	sess, _, _ := store.GetPin(ctx, OfflineScopeAlbum, "alb-session", "rec-session")
	if sess.OriginProviderKind != "archive_org" || sess.OriginProviderName != "Internet Archive" ||
		sess.OriginDelivery != "archive" || sess.OriginReleaseTitle != "Archive Session Album" {
		t.Fatalf("session backfill = %+v", sess)
	}
	if sess.Codec != "FLAC" || sess.SampleRateHz != 96000 || sess.BitDepth != 24 {
		t.Fatalf("session quality backfill = %+v", sess)
	}
	daemonPin, _, _ := store.GetPin(ctx, OfflineScopeTrack, "rec-daemon", "rec-daemon")
	if daemonPin.OriginProviderKind != "youtube_music" || daemonPin.OriginProviderName != "YouTube Music" ||
		daemonPin.Codec != "OPUS" || daemonPin.BitrateKbps != 160 {
		t.Fatalf("daemon backfill = %+v", daemonPin)
	}
	unknown, _, _ := store.GetPin(ctx, OfflineScopeTrack, "rec-unknown", "rec-unknown")
	if unknown.OriginProviderKind != "" || unknown.OriginProviderName != "" {
		t.Fatalf("unknown pin must remain unknown: %+v", unknown)
	}
	if unknown.SizeBytes != 500 || pinUnknown.SizeBytes != 500 {
		t.Fatalf("backfill mutated unrelated data: %+v", unknown)
	}

	// Idempotent second pass must not change or lose rows.
	if err := store.BackfillProvenance(ctx, lookup); err != nil {
		t.Fatalf("second BackfillProvenance: %v", err)
	}
	all, err := store.ListPins(ctx, "", "", OfflineStatusPinned)
	if err != nil || len(all) != 4 {
		t.Fatalf("pins after second backfill = %d err=%v", len(all), err)
	}
	for _, id := range []string{pinAff.PinID, pinSession.PinID, pinDaemon.PinID} {
		found := false
		for _, p := range all {
			if p.PinID == id {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("pin %s lost during backfill", id)
		}
	}
}
