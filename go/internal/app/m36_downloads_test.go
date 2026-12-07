package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
)

func seedM36MappingAndReadyJob(t *testing.T, h *m19Router, providerID, albumMBID, hash string) (string, string) {
	t.Helper()
	ctx := context.Background()
	albumKey := albumKeyFor(albumMBID, "Daft Punk", "Discovery")
	mapping, err := h.router.debridContentStore.UpsertFromDownload(ctx, library.DebridContentMappingInput{
		AlbumKey:     albumKey,
		AlbumMBID:    albumMBID,
		AlbumTitle:   "Discovery",
		ArtistName:   "Daft Punk",
		ReleaseTitle: "Discovery [FLAC]",
		ProviderID:   providerID,
		InfoHash:     hash,
		Files: []library.DebridContentFile{
			{
				TrackKey: "rec-1", RecordingMBID: "rec-1", Title: "One More Time",
				ArtistName: "Daft Punk", AlbumTitle: "Discovery", DiscNumber: 1, TrackNumber: 1,
				FileIndex: 0, FilePath: "01 - One More Time.flac", SizeBytes: 42000000,
				State: library.DebridContentFileMatched,
			},
			{
				TrackKey: "rec-2", RecordingMBID: "rec-2", Title: "Aerodynamic",
				ArtistName: "Daft Punk", AlbumTitle: "Discovery", DiscNumber: 1, TrackNumber: 2,
				FileIndex: 1, FilePath: "02 - Aerodynamic.flac", SizeBytes: 31000000,
				State: library.DebridContentFileMatched,
			},
		},
	})
	if err != nil {
		t.Fatalf("upsert mapping: %v", err)
	}
	if err := h.router.debridContentStore.SetState(ctx, mapping.MapID, library.DebridContentCached, "", nowUnix()); err != nil {
		t.Fatalf("set mapping cached: %v", err)
	}
	job, _, err := h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID,
		Origin:     library.DebridCloudOriginUser,
		AlbumKey:   albumKey,
		MappingID:  mapping.MapID,
		AlbumMBID:  albumMBID,
		AlbumTitle: "Discovery",
		ArtistName: "Daft Punk",
		InfoHash:   hash,
		Status:     library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{
			{Index: 0, Path: "01 - One More Time.flac", SizeBytes: 42000000},
			{Index: 1, Path: "02 - Aerodynamic.flac", SizeBytes: 31000000},
		},
		Tracklist: []library.DebridCloudTrack{
			{RecordingMBID: "rec-1", Title: "One More Time", ArtistName: "Daft Punk", AlbumTitle: "Discovery", TrackNumber: 1, DiscNumber: 1},
			{RecordingMBID: "rec-2", Title: "Aerodynamic", ArtistName: "Daft Punk", AlbumTitle: "Discovery", TrackNumber: 2, DiscNumber: 1},
		},
	})
	if err != nil {
		t.Fatalf("create cloud job: %v", err)
	}
	if err := h.router.debridCloudStore.MarkSubmitted(ctx, job.JobID, "remote-m36", 100, 2, job.SelectedFiles); err != nil {
		t.Fatalf("mark submitted: %v", err)
	}
	return job.JobID, mapping.MapID
}

// Failing-first test for Defect A: a 100% ready cloud job must leave Active and appear in Completed.
func TestM36ReadyCloudJobMovesFromActiveToCompleted(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()

	jobID, mapID := seedM36MappingAndReadyJob(t, h, providerID, "alb-m36", strings.Repeat("a", 40))

	ok, activeData, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "active"})
	if !ok {
		t.Fatalf("downloads.list active: %s", errText)
	}
	activeRows, _ := activeData["rows"].([]any)
	if len(activeRows) != 0 {
		t.Fatalf("ready cloud job must not appear in Active; got %d rows: %+v", len(activeRows), activeRows)
	}
	activeCounts, _ := activeData["counts"].(map[string]any)
	if got := int(activeCounts["active_tab"].(float64)); got != 0 {
		t.Fatalf("counts.active_tab = %d, want 0", got)
	}

	ok, completedData, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "completed"})
	if !ok {
		t.Fatalf("downloads.list completed: %s", errText)
	}
	completedRows, _ := completedData["rows"].([]any)
	if len(completedRows) != 1 {
		t.Fatalf("completed rows = %d, want 1 (%+v)", len(completedRows), completedRows)
	}
	row := completedRows[0].(map[string]any)
	if row["download_id"] != "cloud:"+jobID {
		t.Fatalf("download_id = %v, want cloud:%s", row["download_id"], jobID)
	}
	if row["state"] != library.DebridCloudReady {
		t.Fatalf("state = %v, want ready", row["state"])
	}
	if row["debrid_map_id"] != mapID {
		t.Fatalf("debrid_map_id = %v, want %s", row["debrid_map_id"], mapID)
	}
	if row["album_mbid"] != "alb-m36" {
		t.Fatalf("album_mbid = %v, want alb-m36", row["album_mbid"])
	}
	if int(row["total_tracks"].(float64)) != 2 || int(row["completed_tracks"].(float64)) != 2 {
		t.Fatalf("track counts = %v/%v, want 2/2", row["completed_tracks"], row["total_tracks"])
	}
	if int64(row["bytes_total"].(float64)) != 73000000 {
		t.Fatalf("bytes_total = %v, want 73000000", row["bytes_total"])
	}
	actions, _ := row["actions"].(map[string]any)
	if actions["cancel"] != false || actions["remove"] != true || actions["open_album"] != true {
		t.Fatalf("actions = %+v", actions)
	}

	ok, statsData, errText, _ := h.call(t, "downloads.stats", nil)
	if !ok {
		t.Fatalf("downloads.stats: %s", errText)
	}
	statsCounts, _ := statsData["counts"].(map[string]any)
	if int(statsCounts["active_tab"].(float64)) != 0 || int(statsCounts["completed_tab"].(float64)) != 1 || int(statsCounts["cloud_cache"].(float64)) != 0 {
		t.Fatalf("stats counts mismatch: %+v", statsCounts)
	}
}

// Failing-first test for Defect B: downloads.items for cloud:<job_id> projects M32 mapping and fallbacks.
func TestM36CloudDownloadItemsProjectsMappingAndFallbacks(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()
	ctx := context.Background()

	// 1. M32-mapped cloud job.
	jobID, _ := seedM36MappingAndReadyJob(t, h, providerID, "alb-m36-items", strings.Repeat("b", 40))
	ok, data, errText, _ := h.call(t, "downloads.items", map[string]any{"download_id": "cloud:" + jobID})
	if !ok {
		t.Fatalf("downloads.items cloud: %s", errText)
	}
	if int(data["total"].(float64)) != 2 {
		t.Fatalf("total = %v, want 2 (data=%+v)", data["total"], data)
	}
	items, _ := data["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items len = %d, want 2", len(items))
	}
	first := items[0].(map[string]any)
	if first["title"] != "One More Time" || first["state"] != "ready" || int(first["percent"].(float64)) != 100 {
		t.Fatalf("first item = %+v", first)
	}
	if first["local_path"] != "" {
		t.Fatalf("cloud item must not fabricate local_path: %v", first["local_path"])
	}
	if int64(first["bytes_total"].(float64)) != 42000000 || int64(first["bytes_done"].(float64)) != 42000000 {
		t.Fatalf("first item bytes = %v/%v", first["bytes_done"], first["bytes_total"])
	}

	// 2. Fallback to job.Tracklist + SelectedFiles when MappingID is empty (AlbumSourcesDialog submit).
	tracklistJob, _, err := h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID,
		Origin:     library.DebridCloudOriginUser,
		AlbumMBID:  "alb-no-map",
		AlbumTitle: "Homework",
		ArtistName: "Daft Punk",
		InfoHash:   strings.Repeat("c", 40),
		Status:     library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{
			{Index: 0, Path: "01 - Da Funk.flac", SizeBytes: 25000000},
		},
		Tracklist: []library.DebridCloudTrack{
			{RecordingMBID: "rec-df", Title: "Da Funk", ArtistName: "Daft Punk", AlbumTitle: "Homework", TrackNumber: 1},
			{RecordingMBID: "rec-miss", Title: "Missing Track", ArtistName: "Daft Punk", AlbumTitle: "Homework", TrackNumber: 2},
		},
	})
	if err != nil {
		t.Fatalf("create tracklist job: %v", err)
	}
	ok, fbData, errText, _ := h.call(t, "downloads.items", map[string]any{"download_id": "cloud:" + tracklistJob.JobID})
	if !ok || int(fbData["total"].(float64)) != 2 {
		t.Fatalf("tracklist fallback = ok=%v err=%s data=%+v", ok, errText, fbData)
	}
	fbItems := fbData["items"].([]any)
	if fbItems[0].(map[string]any)["state"] != "ready" || fbItems[1].(map[string]any)["state"] != "unmatched" {
		t.Fatalf("tracklist fallback states = %+v", fbItems)
	}

	// 3. Fallback to SelectedFiles alone when Tracklist is empty.
	filesJob, _, err := h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID,
		Origin:     library.DebridCloudOriginUser,
		AlbumTitle: "Raw Files",
		InfoHash:   strings.Repeat("d", 40),
		Status:     library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{
			{Index: 2, Path: "Disc 1/03 - Alive.flac", SizeBytes: 12000000},
		},
	})
	if err != nil {
		t.Fatalf("create files job: %v", err)
	}
	ok, filesData, errText, _ := h.call(t, "downloads.items", map[string]any{"download_id": "cloud:" + filesJob.JobID})
	if !ok || int(filesData["total"].(float64)) != 1 {
		t.Fatalf("files fallback = ok=%v err=%s data=%+v", ok, errText, filesData)
	}
	if filesData["items"].([]any)[0].(map[string]any)["title"] != "03 - Alive.flac" {
		t.Fatalf("files fallback title = %+v", filesData["items"])
	}

	// 4. Empty mapping + empty tracklist + empty files -> explicit unavailable copy.
	emptyJob, _, err := h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID,
		Origin:     library.DebridCloudOriginUser,
		AlbumTitle: "Minimal Job",
		InfoHash:   strings.Repeat("e", 40),
		Status:     library.DebridCloudQueued,
	})
	if err != nil {
		t.Fatalf("create empty job: %v", err)
	}
	ok, emptyData, errText, _ := h.call(t, "downloads.items", map[string]any{"download_id": "cloud:" + emptyJob.JobID})
	if !ok {
		t.Fatalf("empty job items failed: %s", errText)
	}
	if emptyData["track_list_unavailable"] != true || strings.TrimSpace(emptyData["track_list_reason"].(string)) == "" {
		t.Fatalf("expected explicit unavailable flag/reason, got %+v", emptyData)
	}
}

func TestM36ClassifierMatrixAndStatsConsistency(t *testing.T) {
	cases := []struct {
		name       string
		source     downloadRowSource
		state      string
		completed  int
		handoff    string
		sourceKind string
		want       downloadTab
	}{
		{"session active", downloadSourceSession, "active", 0, "", "", downloadTabActive},
		{"session paused", downloadSourceSession, "paused", 0, "", "", downloadTabActive},
		{"session completed", downloadSourceSession, "completed", 3, "", "", downloadTabCompleted},
		{"session partial", downloadSourceSession, "partial", 2, "", "", downloadTabCompleted},
		{"session canceled partial", downloadSourceSession, "canceled", 1, "", "", downloadTabCompleted},
		{"session canceled zero", downloadSourceSession, "canceled", 0, "", "", downloadTabFailed},
		{"session failed", downloadSourceSession, "failed", 0, "", "", downloadTabFailed},
		{"session interrupted", downloadSourceSession, "interrupted", 0, "", "", downloadTabFailed},
		{"cloud queued", downloadSourceCloudJob, library.DebridCloudQueued, 0, library.DebridCloudHandoffNone, "", downloadTabActive},
		{"cloud downloading", downloadSourceCloudJob, library.DebridCloudDownloading, 0, library.DebridCloudHandoffNone, "", downloadTabActive},
		{"cloud ready none", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffNone, "", downloadTabCompleted},
		{"cloud ready done", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffDone, "", downloadTabCompleted},
		{"cloud ready handoff queued", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffQueued, "", downloadTabActive},
		{"cloud ready handoff running", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffRunning, "", downloadTabActive},
		{"cloud ready handoff error", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffError, "", downloadTabFailed},
		{"cloud ready handoff canceled", downloadSourceCloudJob, library.DebridCloudReady, 0, library.DebridCloudHandoffCanceled, "", downloadTabFailed},
		{"cloud error", downloadSourceCloudJob, library.DebridCloudError, 0, library.DebridCloudHandoffNone, "", downloadTabFailed},
		{"cloud canceled", downloadSourceCloudJob, library.DebridCloudCanceled, 0, library.DebridCloudHandoffNone, "", downloadTabFailed},
		{"archive fetching", downloadSourceArchive, "archive_job_state_fetching", 0, "", "", downloadTabActive},
		{"archive completed", downloadSourceArchive, "archive_job_state_completed", 3, "", "", downloadTabCompleted},
		{"archive seeding", downloadSourceArchive, "archive_job_state_seeding", 3, "", "", downloadTabCompleted},
		{"archive failed", downloadSourceArchive, "archive_job_state_failed", 0, "", "", downloadTabFailed},
		{"auto cache running", downloadSourceAutoCache, library.AlbumCacheStateRunning, 0, "", "", downloadTabActive},
		{"auto cache done", downloadSourceAutoCache, library.AlbumCacheStateDone, 0, "", "", downloadTabExclude},
		{"transfer downloading", downloadSourceTransfer, "downloading", 0, "", "debrid_hybrid", downloadTabActive},
		{"transfer completed", downloadSourceTransfer, "completed", 0, "", "debrid_hybrid", downloadTabExclude},
		{"transfer seeding", downloadSourceTransfer, "seeding", 0, "", "external_torrent", downloadTabExclude},
		{"transfer local ignored", downloadSourceTransfer, "downloading", 0, "", "local", downloadTabExclude},
		{"legacy completed", downloadSourceLegacyPin, "completed", 2, "", "", downloadTabCompleted},
		{"legacy failed", downloadSourceLegacyPin, "failed", 0, "", "", downloadTabFailed},
	}
	for _, tc := range cases {
		if got := classifyDownloadRow(tc.source, tc.state, tc.completed, tc.handoff, tc.sourceKind); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}

	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()
	ctx := context.Background()

	// Seed 1 queued (active), 1 ready (completed), 1 error (failed), and 1 ready+handoff error (failed).
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("1", 40), AlbumTitle: "Queued Job", Status: library.DebridCloudQueued,
	})
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("2", 40), AlbumTitle: "Ready Job", Status: library.DebridCloudReady,
	})
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("3", 40), AlbumTitle: "Error Job", Status: library.DebridCloudError,
	})
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("4", 40), AlbumTitle: "Handoff Error Job",
		Status: library.DebridCloudReady, HandoffState: library.DebridCloudHandoffError, HandoffErrorCode: "handoff_open_failed",
	})

	ok, statsData, errText, _ := h.call(t, "downloads.stats", nil)
	if !ok {
		t.Fatalf("stats: %s", errText)
	}
	sc := statsData["counts"].(map[string]any)
	if int(sc["active_tab"].(float64)) != 1 || int(sc["completed_tab"].(float64)) != 1 || int(sc["failed_tab"].(float64)) != 2 || int(sc["cloud_cache"].(float64)) != 1 {
		t.Fatalf("stats counts = %+v", sc)
	}

	for _, check := range []struct {
		tab  string
		want int
	}{{"active", 1}, {"completed", 1}, {"failed", 2}} {
		ok, listData, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": check.tab})
		if !ok {
			t.Fatalf("list %s: %s", check.tab, errText)
		}
		rows, _ := listData["rows"].([]any)
		if len(rows) != check.want {
			t.Fatalf("tab %s rows = %d, want %d (%+v)", check.tab, len(rows), check.want, rows)
		}
	}
}

func TestM36DedupePrecedenceAndBookkeeping(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()
	ctx := context.Background()

	// 1. Ready job with HandoffState=done + pinned offline_pins (legacy:album:alb-handoff) -> appears once in Completed.
	if _, err := h.router.offlineStore.UpsertPin(ctx, library.OfflinePin{
		PinID: "pin-ho", ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-handoff",
		TrackKey: "rec-ho", RecordingMBID: "rec-ho", Title: "Handoff Track", Artist: "Artist", Album: "Handoff Album",
		LocalPath: "/tmp/ho.flac", SizeBytes: 100, Status: library.OfflineStatusPinned, PinnedAt: 100,
	}); err != nil {
		t.Fatalf("upsert pin: %v", err)
	}
	hoJob, _, err := h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, AlbumMBID: "alb-handoff", AlbumTitle: "Handoff Album",
		InfoHash: strings.Repeat("5", 40), Status: library.DebridCloudReady,
	})
	if err != nil {
		t.Fatalf("create handoff job: %v", err)
	}
	_ = h.router.debridCloudStore.SetHandoff(ctx, hoJob.JobID, library.DebridCloudHandoffDone, "", "album:alb-handoff")

	// 2. Completed session + M32 local_warm ready job linked via SourceDownloadID -> appears once in Completed.
	sess, err := h.router.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-warm", ScopeKey: "album:alb-warm",
		Kind: library.OfflineScopeAlbum, Title: "Warm Album", AlbumMBID: "alb-warm",
		State: "completed", TotalTracks: 1, CompletedTracks: 1, FinishedAt: 200,
	})
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	warmMap, err := h.router.debridContentStore.UpsertFromDownload(ctx, library.DebridContentMappingInput{
		AlbumKey: "alb-warm", AlbumMBID: "alb-warm", AlbumTitle: "Warm Album",
		ProviderID: providerID, InfoHash: strings.Repeat("6", 40), SourceDownloadID: sess.SessionID,
		Files: []library.DebridContentFile{{TrackKey: "rec-w", Title: "Warm Track", FileIndex: 0, SizeBytes: 500}},
	})
	if err != nil {
		t.Fatalf("upsert warm mapping: %v", err)
	}
	_ = h.router.debridContentStore.SetState(ctx, warmMap.MapID, library.DebridContentCached, "", nowUnix())
	_, _, err = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, Origin: library.DebridCloudOriginLocalWarm,
		AlbumKey: "alb-warm", MappingID: warmMap.MapID, AlbumMBID: "alb-warm",
		AlbumTitle: "Warm Album", InfoHash: strings.Repeat("6", 40), Status: library.DebridCloudReady,
	})
	if err != nil {
		t.Fatalf("create warm job: %v", err)
	}

	// 3. Active warm job for a previously completed session MUST still appear in Active.
	sess2, err := h.router.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-warming", ScopeKey: "album:alb-warming",
		Kind: library.OfflineScopeAlbum, Title: "Warming Album", AlbumMBID: "alb-warming",
		State: "completed", TotalTracks: 1, CompletedTracks: 1, FinishedAt: 300,
	})
	if err != nil {
		t.Fatalf("create session 2: %v", err)
	}
	warmMap2, _ := h.router.debridContentStore.UpsertFromDownload(ctx, library.DebridContentMappingInput{
		AlbumKey: "alb-warming", AlbumMBID: "alb-warming", AlbumTitle: "Warming Album",
		ProviderID: providerID, InfoHash: strings.Repeat("7", 40), SourceDownloadID: sess2.SessionID,
		Files: []library.DebridContentFile{{TrackKey: "rec-w2", Title: "Warming Track", FileIndex: 0, SizeBytes: 500}},
	})
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, Origin: library.DebridCloudOriginLocalWarm,
		AlbumKey: "alb-warming", MappingID: warmMap2.MapID, AlbumMBID: "alb-warming",
		AlbumTitle: "Warming Album", InfoHash: strings.Repeat("7", 40), Status: library.DebridCloudDownloading,
	})

	ok, compData, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "completed"})
	if !ok {
		t.Fatalf("list completed: %s", errText)
	}
	compRows := compData["rows"].([]any)
	if len(compRows) != 3 {
		t.Fatalf("expected 3 deduped completed rows (legacy handoff + 2 sessions), got %d: %+v", len(compRows), compRows)
	}
	for _, raw := range compRows {
		id := raw.(map[string]any)["download_id"].(string)
		if strings.HasPrefix(id, "cloud:") {
			t.Fatalf("deduped cloud job should not appear alongside session/legacy: %s", id)
		}
	}

	ok, actData, errText, _ := h.call(t, "downloads.list", map[string]any{"tab": "active"})
	if !ok {
		t.Fatalf("list active: %s", errText)
	}
	actRows := actData["rows"].([]any)
	if len(actRows) != 1 || !strings.HasPrefix(actRows[0].(map[string]any)["download_id"].(string), "cloud:") {
		t.Fatalf("expected active warming cloud job in Active, got %+v", actRows)
	}
}

func TestM36CloudRemoveDoesNotTouchLocalFiles(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	p := newM32ProviderServer(t)
	providerID := saveM19GenericProvider(t, h, p.srv)
	h.router.debridWarm.Stop()
	ctx := context.Background()

	// Local offline pin that must survive cloud job removal.
	if _, err := h.router.offlineStore.UpsertPin(ctx, library.OfflinePin{
		PinID: "pin-local", ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-local",
		TrackKey: "rec-local", Title: "Local Track", Artist: "Artist", Album: "Local Album",
		LocalPath: "/tmp/local.flac", SizeBytes: 1234, Status: library.OfflineStatusPinned, PinnedAt: 100,
	}); err != nil {
		t.Fatalf("upsert pin: %v", err)
	}

	jobID, mapID := seedM36MappingAndReadyJob(t, h, providerID, "alb-cloud-rm", strings.Repeat("8", 40))

	// clear_finished must NOT delete ready cloud jobs.
	ok, _, errText, _ := h.call(t, "downloads.bulk", map[string]any{"action": "clear_finished"})
	if !ok {
		t.Fatalf("clear_finished: %s", errText)
	}
	if _, err := h.router.debridCloudStore.Get(ctx, jobID); err != nil {
		t.Fatalf("clear_finished must keep ready cloud job: %v", err)
	}

	// Explicit remove on cloud:<job_id> deletes cloud job and marks mapping stale without removing local pins.
	ok, rmData, errText, _ := h.call(t, "downloads.removeOffline", map[string]any{
		"download_id": "cloud:" + jobID, "confirm": true,
	})
	if !ok {
		t.Fatalf("remove cloud: %s", errText)
	}
	if int(rmData["removed_pins"].(float64)) != 0 || int(rmData["removed_files"].(float64)) != 0 {
		t.Fatalf("cloud remove touched local pins/files: %+v", rmData)
	}
	if _, err := h.router.debridCloudStore.Get(ctx, jobID); err == nil {
		t.Fatal("cloud job should be deleted after remove")
	}
	if m, ok, _ := h.router.debridContentStore.Get(ctx, mapID); !ok || m.State != library.DebridContentStale {
		t.Fatalf("mapping should be stale after cloud delete, got ok=%v state=%q", ok, m.State)
	}
	pins, _ := h.router.offlineStore.ListPins(ctx, "", "", "")
	if len(pins) != 1 || pins[0].PinID != "pin-local" {
		t.Fatalf("local offline pins altered: %+v", pins)
	}
}

func TestM36SearchSortAndPaginationAfterClassification(t *testing.T) {
	h := startM19Router(t)
	defer h.clean()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) }))
	defer srv.Close()
	providerID := saveM19GenericProvider(t, h, srv)
	h.router.debridWarm.Stop()
	ctx := context.Background()

	_, _ = h.router.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-s1", ScopeKey: "album:alb-s1",
		Kind: library.OfflineScopeAlbum, Title: "Beta Session", ArtistName: "Zed",
		State: "completed", TotalTracks: 1, CompletedTracks: 1, BytesTotal: 100, FinishedAt: 10,
	})
	_, _, _ = h.router.debridCloudStore.Create(ctx, library.DebridCloudJob{
		ProviderID: providerID, InfoHash: strings.Repeat("9", 40),
		AlbumTitle: "Alpha Cloud", ArtistName: "Amy", Status: library.DebridCloudReady,
		SelectedFiles: []library.DebridCloudFile{{Index: 0, Path: "01.flac", SizeBytes: 5000}},
	})

	ok, queryData, errText, _ := h.call(t, "downloads.list", map[string]any{
		"tab": "completed", "query": "Alpha",
	})
	if !ok {
		t.Fatalf("query list: %s", errText)
	}
	qRows := queryData["rows"].([]any)
	if len(qRows) != 1 || qRows[0].(map[string]any)["title"] != "Alpha Cloud" {
		t.Fatalf("query rows = %+v", qRows)
	}
	// Counts must still reflect all classified rows in the tab.
	if int(queryData["counts"].(map[string]any)["completed_tab"].(float64)) != 2 {
		t.Fatalf("counts should ignore query filter: %+v", queryData["counts"])
	}

	ok, sortedData, errText, _ := h.call(t, "downloads.list", map[string]any{
		"tab": "completed", "sort": "size_desc", "limit": 1, "offset": 0,
	})
	if !ok {
		t.Fatalf("sorted list: %s", errText)
	}
	sRows := sortedData["rows"].([]any)
	if len(sRows) != 1 || sRows[0].(map[string]any)["title"] != "Alpha Cloud" {
		t.Fatalf("expected largest (Alpha Cloud 5000B) first, got %+v", sRows)
	}

	ok, page2Data, errText, _ := h.call(t, "downloads.list", map[string]any{
		"tab": "completed", "sort": "size_desc", "limit": 1, "offset": 1,
	})
	if !ok {
		t.Fatalf("page 2 list: %s", errText)
	}
	p2Rows := page2Data["rows"].([]any)
	if len(p2Rows) != 1 || p2Rows[0].(map[string]any)["title"] != "Beta Session" {
		t.Fatalf("expected Beta Session on page 2, got %+v", p2Rows)
	}
}
