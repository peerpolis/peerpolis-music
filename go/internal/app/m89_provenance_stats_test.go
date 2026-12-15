package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type m89StatsCoreServer struct {
	pbv1.UnimplementedDaemonServiceServer
	stats    *pbv1.GetLibrarySourceStatsResponse
	statsErr error
	pins     []*pbv1.LibraryPinInfo
}

func (s *m89StatsCoreServer) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.66.0"}, nil
}
func (s *m89StatsCoreServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.66.0", UserId: "node-m89", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}
func (s *m89StatsCoreServer) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{
		LibraryDir: "/library", ActiveLibraryDir: "/library", FreeBytes: 1 << 30, MarkerState: "ok",
	}, nil
}
func (s *m89StatsCoreServer) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: s.pins}, nil
}
func (s *m89StatsCoreServer) ResolveLibraryPath(context.Context, *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
}
func (s *m89StatsCoreServer) GetLibrarySourceStats(context.Context, *pbv1.GetLibrarySourceStatsRequest) (*pbv1.GetLibrarySourceStatsResponse, error) {
	if s.statsErr != nil {
		return nil, s.statsErr
	}
	if s.stats == nil {
		return &pbv1.GetLibrarySourceStatsResponse{}, nil
	}
	return s.stats, nil
}

func startM89StatsRouter(t *testing.T, srv *m89StatsCoreServer) *Router {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)
	tmp := t.TempDir()
	r := NewRouter(Config{
		DataDir:    filepath.Join(tmp, "data"),
		ConfigDir:  filepath.Join(tmp, "config"),
		CacheDir:   filepath.Join(tmp, "cache"),
		DaemonAddr: lis.Addr().String(),
		LogLevel:   "error",
	}, func(string, string) {})
	if _, err := r.Start(context.Background()); err != nil {
		gSrv.Stop()
		t.Fatalf("router.Start: %v", err)
	}
	t.Cleanup(r.Stop)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if r.daemonClient != nil && r.daemonClient.IsConnected() && r.daemonClient.SupportsLibrary() {
			return r
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("daemon client never connected/supported library")
	return nil
}

func m89StatsCall(t *testing.T, r *Router, payload any) (LibrarySourceStatsResponse, string) {
	t.Helper()
	var raw []byte
	if payload != nil {
		raw, _ = json.Marshal(payload)
	}
	envBytes := r.Call(context.Background(), "library.sources.stats", raw)
	var env struct {
		OK    bool                       `json:"ok"`
		Data  LibrarySourceStatsResponse `json:"data"`
		Error string                     `json:"error"`
		Code  string                     `json:"code"`
	}
	if err := json.Unmarshal(envBytes, &env); err != nil {
		t.Fatalf("decode response: %v (%s)", err, envBytes)
	}
	if !env.OK {
		t.Fatalf("library.sources.stats failed (%s): %s", env.Code, env.Error)
	}
	return env.Data, string(envBytes)
}

func m89RowFor(resp LibrarySourceStatsResponse, key string) (LibrarySourceStatRow, bool) {
	for _, row := range resp.Sources {
		if row.SourceKey == key {
			return row, true
		}
	}
	return LibrarySourceStatRow{}, false
}

func TestM89LibrarySourceStatsAggregatesSuccessQualityAndSeeding(t *testing.T) {
	ctx := context.Background()
	srv := &m89StatsCoreServer{
		stats: &pbv1.GetLibrarySourceStatsResponse{
			TotalTracks: 4, TotalBytes: 4_000_000,
			KnownProvenanceTracks: 4, UnknownProvenanceTracks: 0,
			TotalSeedingTracks: 2, TotalUploadedBytes: 1_000_000_000,
			Sources: []*pbv1.LibrarySourceStatEntry{
				{
					ProviderKind: "torznab", ProviderName: "RuTracker", Delivery: "swarm",
					TrackCount: 3, TotalBytes: 3_000_000,
					LosslessTracks: 2, LossyTracks: 1, HiResTracks: 1,
					AvgBitrateKbps: 900, DominantCodec: "FLAC",
					SeedingTracks: 2, UploadedBytes: 1_000_000_000,
				},
				{
					ProviderKind: "youtube_music", ProviderName: "YouTube Music", Delivery: "youtube_music",
					TrackCount: 1, TotalBytes: 1_000_000,
					LosslessTracks: 0, LossyTracks: 1, HiResTracks: 0,
					AvgBitrateKbps: 160, DominantCodec: "OPUS",
				},
			},
		},
		pins: []*pbv1.LibraryPinInfo{{
			PinId: "pin-dup", ContentId: "sha256:dup-m89", PinKind: "deliberate",
			Item: &pbv1.LibraryItemInfo{
				ContentId: "sha256:dup-m89", Title: "Dup", Artist: "Artist", State: "present",
				SizeBytes: 1_000_000, Origin: "external",
				Provenance: &pbv1.LibraryProvenanceHint{
					ProviderKind: "torznab", ProviderName: "RuTracker", Delivery: "swarm",
				},
			},
		}},
	}
	r := startM89StatsRouter(t, srv)

	// A local pin whose content id is already represented by Core stats must be
	// deduplicated by library_content_id.
	if _, err := r.offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-m89", TrackKey: "rec-dup",
		RecordingMBID: "rec-dup", Title: "Dup", Artist: "Artist",
		SizeBytes: 1_000_000, Status: library.OfflineStatusPinned, ContentID: "sha256:dup-m89",
		OriginProviderKind: "torznab", OriginProviderName: "RuTracker", OriginDelivery: "swarm",
	}); err != nil {
		t.Fatalf("seed duplicate pin: %v", err)
	}
	// A client-only legacy pin with unknown provenance contributes one unknown track.
	if _, err := r.offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeTrack, ScopeID: "rec-unknown", TrackKey: "rec-unknown",
		RecordingMBID: "rec-unknown", Title: "Unknown", Artist: "Artist",
		SizeBytes: 500_000, Status: library.OfflineStatusPinned,
		Codec: "MP3", BitrateKbps: 320,
	}); err != nil {
		t.Fatalf("seed unknown pin: %v", err)
	}

	// Durable download history: RuTracker 3 success / 1 failure, YouTube 1 success.
	hash40 := strings.Repeat("d", 40)
	ruSess, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-ru", ScopeKey: "album:alb-ru",
		Kind: "album", Title: "Album", State: "completed", SourceTier: 4,
		SourceVisibility: "PUBLIC_OPEN", SourceProvider: "RuTracker",
		SourceRelease: "Abum", TotalTracks: 4, CompletedTracks: 3, FailedTracks: 1,
		TransferIDs: []string{"external:" + hash40 + ":0"},
	})
	if err != nil {
		t.Fatalf("create ru session: %v", err)
	}
	if err := r.downloadsStore.ReplaceTracks(ctx, ruSess.SessionID, []library.DownloadSessionTrack{
		{Ordinal: 0, TrackKey: "r1", Title: "One", State: "pinned"},
		{Ordinal: 1, TrackKey: "r2", Title: "Two", State: "pinned"},
		{Ordinal: 2, TrackKey: "r3", Title: "Three", State: "pinned"},
		{Ordinal: 3, TrackKey: "r4", Title: "Four", State: "failed"},
	}); err != nil {
		t.Fatalf("replace ru tracks: %v", err)
	}
	ytSess, err := r.downloadsStore.Create(ctx, library.DownloadSession{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-yt", ScopeKey: "album:alb-yt",
		Kind: "album", Title: "YT Album", State: "completed", SourceTier: 4,
		SourceProvider: "YouTube Music", TotalTracks: 1, CompletedTracks: 1,
	})
	if err != nil {
		t.Fatalf("create yt session: %v", err)
	}
	if err := r.downloadsStore.ReplaceTracks(ctx, ytSess.SessionID, []library.DownloadSessionTrack{
		{Ordinal: 0, TrackKey: "y1", Title: "YT", State: "pinned"},
	}); err != nil {
		t.Fatalf("replace yt tracks: %v", err)
	}

	resp, raw := m89StatsCall(t, r, map[string]any{"sort": "tracks"})
	if !resp.DaemonSeedingSupported {
		t.Fatal("Core M44 source stats must report daemon_seeding_supported=true")
	}
	if resp.TotalTracks != 5 || resp.TotalBytes != 4_500_000 ||
		resp.KnownProvenanceTracks != 4 || resp.UnknownProvenanceTracks != 1 ||
		resp.TotalSeedingTracks != 2 || resp.TotalUploadedBytes != 1_000_000_000 {
		t.Fatalf("summary = %+v", resp)
	}
	if len(resp.Sources) != 3 {
		t.Fatalf("sources = %+v", resp.Sources)
	}
	ru, ok := m89RowFor(resp, "torznab:rutracker")
	if !ok {
		t.Fatalf("missing RuTracker row: %+v", resp.Sources)
	}
	if ru.ProviderKind != "torznab" || ru.ProviderName != "RuTracker" || ru.Delivery != "swarm" ||
		ru.DisplayLabel != "BitTorrent • RuTracker" {
		t.Fatalf("ru source identity = %+v", ru)
	}
	if ru.TracksInLibrary != 3 || ru.LibrarySharePct != 60.0 || ru.TotalBytes != 3_000_000 {
		t.Fatalf("ru library fields = %+v", ru)
	}
	if ru.DownloadAttempts != 4 || ru.DownloadSuccesses != 3 || ru.DownloadFailures != 1 || ru.SuccessRatePct != 75.0 {
		t.Fatalf("ru success stats = %+v", ru)
	}
	if ru.LosslessTracks != 2 || ru.LossyTracks != 1 || ru.LosslessPct != 66.7 || ru.HiResTracks != 1 ||
		ru.AvgBitrateKbps != 900 || ru.DominantCodec != "FLAC" {
		t.Fatalf("ru quality stats = %+v", ru)
	}
	if ru.SeedingTracks != 2 || ru.UploadedBytes != 1_000_000_000 {
		t.Fatalf("ru seeding stats = %+v", ru)
	}
	yt, ok := m89RowFor(resp, "youtube_music:youtube-music")
	if !ok {
		t.Fatalf("missing YouTube row: %+v", resp.Sources)
	}
	if yt.DisplayLabel != "YouTube Music" || yt.TracksInLibrary != 1 || yt.LibrarySharePct != 20.0 ||
		yt.DownloadAttempts != 1 || yt.DownloadSuccesses != 1 || yt.SuccessRatePct != 100.0 ||
		yt.LosslessPct != 0.0 || yt.AvgBitrateKbps != 160 || yt.DominantCodec != "OPUS" {
		t.Fatalf("youtube row = %+v", yt)
	}
	unknownRow, ok := m89RowFor(resp, "unknown")
	if !ok {
		t.Fatalf("missing unknown row: %+v", resp.Sources)
	}
	if unknownRow.DisplayLabel != "Unknown / Legacy Import" || unknownRow.TracksInLibrary != 1 ||
		unknownRow.LibrarySharePct != 20.0 || unknownRow.AvgBitrateKbps != 320 ||
		unknownRow.DominantCodec != "MP3" {
		t.Fatalf("unknown row = %+v", unknownRow)
	}

	// Sorting surfaces.
	byRate, _ := m89StatsCall(t, r, map[string]any{"sort": "success_rate"})
	if len(byRate.Sources) < 2 ||
		byRate.Sources[0].SourceKey != "youtube_music:youtube-music" ||
		byRate.Sources[1].SourceKey != "torznab:rutracker" {
		t.Fatalf("success_rate sort = %+v", byRate.Sources)
	}
	byShares, _ := m89StatsCall(t, r, map[string]any{"sort": "shared"})
	if len(byShares.Sources) == 0 || byShares.Sources[0].SourceKey != "torznab:rutracker" {
		t.Fatalf("shared sort = %+v", byShares.Sources)
	}
	byQuality, _ := m89StatsCall(t, r, map[string]any{"sort": "quality"})
	if len(byQuality.Sources) == 0 || byQuality.Sources[0].SourceKey != "torznab:rutracker" {
		t.Fatalf("quality sort = %+v", byQuality.Sources)
	}

	// Strict redaction: no paths, URLs, magnets, info hashes, content ids or tokens.
	lowerRaw := strings.ToLower(raw)
	for _, forbidden := range []string{"/home/", `c:\\`, "http://", "https://", "magnet:", "sha256:", "info_hash", "token=", "passkey="} {
		if strings.Contains(lowerRaw, forbidden) {
			t.Fatalf("library.sources.stats leaked %q: %s", forbidden, raw)
		}
	}
	if regexp.MustCompile(`(?i)\b[0-9a-f]{40}\b|\b[0-9a-f]{64}\b`).MatchString(raw) {
		t.Fatalf("library.sources.stats leaked a raw info hash: %s", raw)
	}

	// Older daemon degradation: Unimplemented GetLibrarySourceStats falls back
	// to daemon library pins + offline_pins with daemon_seeding_supported=false.
	oldSrv := &m89StatsCoreServer{
		statsErr: status.Error(codes.Unimplemented, "GetLibrarySourceStats not implemented"),
		pins: []*pbv1.LibraryPinInfo{{
			PinId: "pin-old", ContentId: "sha256:old-m89", PinKind: "deliberate",
			Item: &pbv1.LibraryItemInfo{
				ContentId: "sha256:old-m89", Title: "Old", Artist: "Artist",
				State: "present", SizeBytes: 1000, Origin: "archive_org",
			},
		}},
	}
	oldRouter := startM89StatsRouter(t, oldSrv)
	if _, err := oldRouter.offlineStore.UpsertPin(ctx, library.OfflinePin{
		ScopeType: library.OfflineScopeAlbum, ScopeID: "alb-old", TrackKey: "rec-old",
		RecordingMBID: "rec-old", Title: "Old", Artist: "Artist",
		ContentID: "sha256:old-m89", SizeBytes: 1000, Status: library.OfflineStatusPinned,
		Codec: "FLAC", SampleRateHz: 44100, BitDepth: 16,
	}); err != nil {
		t.Fatalf("seed old pin: %v", err)
	}
	oldResp, _ := m89StatsCall(t, oldRouter, map[string]any{})
	if oldResp.DaemonSeedingSupported {
		t.Fatal("older daemon must report daemon_seeding_supported=false")
	}
	if oldResp.TotalTracks != 1 || oldResp.KnownProvenanceTracks != 1 ||
		oldResp.UnknownProvenanceTracks != 0 || oldResp.TotalSeedingTracks != 0 {
		t.Fatalf("older daemon summary = %+v", oldResp)
	}
	oldArchive, ok := m89RowFor(oldResp, "archive_org:internet-archive")
	if !ok {
		t.Fatalf("older daemon archive row missing: %+v", oldResp.Sources)
	}
	if oldArchive.ProviderName != "Internet Archive" || oldArchive.TracksInLibrary != 1 ||
		oldArchive.LosslessTracks != 1 || oldArchive.DominantCodec != "FLAC" {
		t.Fatalf("older daemon archive row = %+v", oldArchive)
	}
}
