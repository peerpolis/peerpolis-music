package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/cast"
	chromecasttest "github.com/peerpolis/peerpolis-music/go/internal/cast/chromecast/casttest"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// stubDaemonLibraryResolver implements resolvers.DaemonClient + resolvers.DaemonLibraryLookup
// so we can test resolveDaemonLocalLibraryCandidate's ContentID propagation hermetically.
type stubDaemonLibraryResolver struct {
	pins     []*pbv1.LibraryPinInfo
	resolved map[string]string
}

func (s *stubDaemonLibraryResolver) IsConnected() bool { return true }
func (s *stubDaemonLibraryResolver) Status() daemon.DaemonStatus {
	return daemon.DaemonStatus{Connected: true}
}
func (s *stubDaemonLibraryResolver) ListGroups(context.Context) ([]*pbv1.GroupSummary, error) {
	return nil, nil
}
func (s *stubDaemonLibraryResolver) ListShareMounts(context.Context, string) (*pbv1.ListSharesResponse, error) {
	return &pbv1.ListSharesResponse{}, nil
}
func (s *stubDaemonLibraryResolver) ListStorageLeases(context.Context, string) (*pbv1.ListPoolLeasesResponse, error) {
	return &pbv1.ListPoolLeasesResponse{}, nil
}
func (s *stubDaemonLibraryResolver) Search(context.Context, *pbv1.SearchRequest) ([]*pbv1.SearchHit, error) {
	return nil, nil
}
func (s *stubDaemonLibraryResolver) GetSwarmHealth(context.Context, string, string) (*pbv1.SwarmStatus, error) {
	return nil, nil
}
func (s *stubDaemonLibraryResolver) BuildStreamURL(hitStreamURL, _, _ string) string {
	return hitStreamURL
}
func (s *stubDaemonLibraryResolver) SupportsLibrary() bool { return true }
func (s *stubDaemonLibraryResolver) ListLibraryPins(context.Context, string, string, uint32) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: s.pins}, nil
}
func (s *stubDaemonLibraryResolver) ResolveLibraryPath(_ context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	if p, ok := s.resolved[key.GetContentId()]; ok {
		return &pbv1.ResolveLibraryPathResponse{Found: true, AbsPath: p}, nil
	}
	return &pbv1.ResolveLibraryPathResponse{Found: false}, nil
}

func newM66101TestDB(t *testing.T) *library.DB {
	t.Helper()
	db, err := library.Open(context.Background(), filepath.Join(t.TempDir(), "library.db"))
	if err != nil {
		t.Fatalf("library.Open: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func writeM66101AudioFile(t *testing.T, dir, rel string, body []byte) string {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(full, body, 0o600); err != nil {
		t.Fatalf("write file: %v", err)
	}
	return full
}

func TestM66_10_1DaemonLibraryFileURLPropagatesContentID(t *testing.T) {
	t.Parallel()

	libDir := t.TempDir()
	audioPath := writeM66101AudioFile(t, libDir, "Artist A/Album X/song.flac", bytes.Repeat([]byte("fLaC"), 256))
	piecesRoot, _ := hex.DecodeString(strings.Repeat("11", 32))

	stubDaemon := &stubDaemonLibraryResolver{
		pins: []*pbv1.LibraryPinInfo{
			{
				PinId:   "pin-daemon-1",
				PinKind: "deliberate",
				Item: &pbv1.LibraryItemInfo{
					ItemId:     "itm_" + strings.Repeat("a", 24),
					ContentId:  m66ContentID,
					PiecesRoot: piecesRoot,
					Title:      "Song A",
					Artist:     "Artist A",
					Album:      "Different Local Tag Album",
					MimeType:   "audio/flac",
					State:      "present",
					SizeBytes:  1024,
				},
			},
		},
		resolved: map[string]string{
			m66ContentID: audioPath,
		},
	}

	resolver := resolvers.NewStreamResolver(stubDaemon, "")
	res, err := resolver.Resolve(context.Background(), metadata.TrackMeta{
		Title:      "Song A",
		ArtistName: "Artist A",
		AlbumTitle: "Catalog Remastered Edition",
	}, resolvers.ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	var daemonCand *resolvers.StreamCandidate
	for i := range res.Candidates {
		if strings.HasPrefix(res.Candidates[i].CandidateID, "daemonlib:") {
			daemonCand = &res.Candidates[i]
			break
		}
	}
	if daemonCand == nil {
		t.Fatalf("expected daemonlib candidate, got %+v", res.Candidates)
	}
	if daemonCand.ContentID != m66ContentID {
		t.Fatalf("StreamCandidate.ContentID = %q, want %q", daemonCand.ContentID, m66ContentID)
	}
	if !strings.HasPrefix(daemonCand.StreamURL, "file://") {
		t.Fatalf("expected file:// stream URL, got %q", daemonCand.StreamURL)
	}

	// Now pass that file:// candidate's ContentID to cast.prepare even when
	// catalog album metadata differs from daemon tags -> Tier 1 resolves via
	// ResolveLibraryPath(ContentID) to /media/tr<hash>, NEVER hitting RegisterCastStream.
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	fake.items[m66ContentID] = m66Item(t, m66ContentID, "Different Title Tag", "Different Artist Tag")
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, _, _, _ := m661Router(t, fake, nil, mdns, conn)

	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
		Reason    string `json:"reason"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":        "Song A",
			"artist_name":  "Artist A",
			"album_title":  "Catalog Remastered Edition",
			"duration_ms":  240000,
			"candidate_id": daemonCand.CandidateID,
			"content_id":   daemonCand.ContentID,
			"pieces_root":  daemonCand.PiecesRoot,
			"stream_url":   daemonCand.StreamURL,
			"content_type": daemonCand.MimeType,
		},
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("prepare = %+v", prepared)
	}
	if len(fake.streamCalls) != 0 {
		t.Fatalf("daemon library track should not call RegisterCastStream, got %d calls", len(fake.streamCalls))
	}

	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("start failed")
	}
	if !strings.HasPrefix(conn.URL(), media.URL+"/media/tr") {
		t.Fatalf("cast URL = %q, want %s/media/tr...", conn.URL(), media.URL)
	}
}

func TestM66_10_1ClientOfflinePinCastsViaLocalFeeder(t *testing.T) {
	t.Parallel()

	db := newM66101TestDB(t)
	offlineStore := library.NewOfflinePinStore(db)
	offlineDir := t.TempDir()
	audioBytes := bytes.Repeat([]byte("FLAC-OFFLINE-PIN-BYTES-"), 128)
	pinPath := writeM66101AudioFile(t, offlineDir, "tracks/offline-only.flac", audioBytes)

	pin, err := offlineStore.UpsertPin(context.Background(), library.OfflinePin{
		ScopeType:     "track",
		ScopeID:       "track:artist b|offline song",
		TrackKey:      "track:artist b|offline song",
		RecordingMBID: "mbid-offline-1",
		Title:         "Offline Song",
		Artist:        "Artist B",
		Album:         "Offline Album",
		LocalPath:     pinPath,
		RootPath:      offlineDir,
		SizeBytes:     int64(len(audioBytes)),
		Status:        library.OfflineStatusPinned,
		PinKind:       library.PinKindDeliberate,
	})
	if err != nil {
		t.Fatalf("UpsertPin: %v", err)
	}

	// Daemon is connected, but the track is NOT in peerpolisd's library.
	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
	mgr.setLocalLibrary(newStoreCastLocalLibrary(offlineStore, nil, nil, nil))
	mgr.localSrv.SetLANIPsForTest(func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})

	callM66(t, r, "cast.discover", map[string]any{})
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(pinPath)}).String()
	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
		Reason    string `json:"reason"`
		Message   string `json:"message"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":          "Offline Song",
			"artist_name":    "Artist B",
			"album_title":    "Offline Album",
			"duration_ms":    195000,
			"track_key":      pin.TrackKey,
			"recording_mbid": pin.RecordingMBID,
			"candidate_id":   "offline:" + pin.PinID,
			"stream_url":     fileURL,
		},
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("offline pin prepare failed: %+v", prepared)
	}
	if len(fake.streamCalls) != 0 {
		t.Fatalf("file:// offline pin must never be sent to peerpolisd RegisterCastStream: %+v", fake.streamCalls)
	}

	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("start failed for client offline pin")
	}
	castURL := conn.URL()
	if !strings.Contains(castURL, "/client-cast/") {
		t.Fatalf("cast URL = %q, want /client-cast/<token>", castURL)
	}
	if conn.ContentType() != "audio/flac" {
		t.Fatalf("contentType = %q, want audio/flac", conn.ContentType())
	}

	// Verify the served URL actually streams the exact offline pin bytes over HTTP.
	res, err := http.Get(castURL)
	if err != nil {
		t.Fatalf("GET %s: %v", castURL, err)
	}
	body, _ := io.ReadAll(res.Body)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK || !bytes.Equal(body, audioBytes) {
		t.Fatalf("GET status=%d bodyLen=%d want=%d", res.StatusCode, len(body), len(audioBytes))
	}
}

func TestM66_10_1ClientMirrorCastsWhenDaemonOffline(t *testing.T) {
	t.Parallel()

	db := newM66101TestDB(t)
	mirrorStore := library.NewMirrorStore(db)
	mirrorDir := t.TempDir()
	audioBytes := bytes.Repeat([]byte("MIRROR-AUDIO-BYTES"), 128)
	mirrorPath := writeM66101AudioFile(t, mirrorDir, "Artist C/Mirror Album/song.opus", audioBytes)

	contentID := "sha256:" + strings.Repeat("b", 64)
	if _, err := mirrorStore.UpsertItemAndRef(context.Background(), library.MirrorItem{
		ContentID:  contentID,
		RelPath:    "Artist C/Mirror Album/song.opus",
		MirrorRoot: mirrorDir,
		LocalPath:  mirrorPath,
		SizeBytes:  int64(len(audioBytes)),
		PinKind:    library.PinKindDeliberate,
		State:      library.MirrorStatePresent,
		Artist:     "Artist C",
		Album:      "Mirror Album",
		Title:      "Mirror Track",
	}, library.MirrorRef{
		ScopeType: "track",
		ScopeID:   "track:artist c|mirror track",
		TrackKey:  "track:artist c|mirror track",
		ContentID: contentID,
		PinKind:   library.PinKindDeliberate,
	}); err != nil {
		t.Fatalf("UpsertItemAndRef: %v", err)
	}

	// Case 1: peerpolisd completely disconnected.
	offlineDaemon := &fakeCastDaemon{connected: false}
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, offlineDaemon, nil, mdns, conn)
	mgr.setLocalLibrary(newStoreCastLocalLibrary(nil, nil, mirrorStore, nil))
	mgr.localSrv.SetLANIPsForTest(func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})

	discovered := decodeM66[struct {
		Devices    []castDeviceView `json:"devices"`
		Capability castGate         `json:"capability"`
	}](t, callM66(t, r, "cast.discover", map[string]any{}), "discover")
	if !discovered.Capability.Supported || !discovered.Capability.Backends[cast.KindChromecast].Supported {
		t.Fatalf("offline mirror gate should support Chromecast: %+v", discovered.Capability)
	}
	if len(discovered.Devices) != 1 {
		t.Fatalf("devices = %+v", discovered.Devices)
	}

	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":       "Mirror Track",
			"artist_name": "Artist C",
			"album_title": "Mirror Album",
			"duration_ms": 210000,
			"content_id":  contentID,
		},
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("mirror prepare when daemon offline failed: %+v", prepared)
	}

	started := decodeM66[struct {
		Started bool `json:"started"`
	}](t, callM66(t, r, "cast.start", map[string]any{
		"prepare_id":   prepared.PrepareID,
		"position_ms":  0,
		"local_paused": true,
	}), "start")
	if !started.Started {
		t.Fatal("start failed for mirrored track while daemon offline")
	}
	if !strings.Contains(conn.URL(), "/client-cast/") || conn.ContentType() != "audio/ogg" {
		t.Fatalf("cast URL=%q ct=%q, want /client-cast/... audio/ogg", conn.URL(), conn.ContentType())
	}

	// Online-only track (absent from local mirror) returns honest offline guidance.
	onlineOnly := decodeM66[struct {
		Castable bool   `json:"castable"`
		Reason   string `json:"reason"`
		Message  string `json:"message"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":       "Cloud Only Song",
			"artist_name": "Remote Artist",
		},
	}), "prepare online-only")
	if onlineOnly.Castable || onlineOnly.Reason != "track_not_available_offline" {
		t.Fatalf("expected track_not_available_offline, got %+v", onlineOnly)
	}

	// Case 2: peerpolisd connected but [mediaserver] enabled = false -> still casts local mirror!
	disabledDaemon := &fakeCastDaemon{connected: true, info: &pbv1.MediaServerStatus{Enabled: false}}
	mgr.setClient(disabledDaemon)
	gate, _ := mgr.evaluateGate(context.Background())
	if !gate.Supported || !gate.Backends[cast.KindChromecast].Supported {
		t.Fatalf("gate with disabled daemon mediaserver should still allow local Chromecast: %+v", gate)
	}
}

func TestM66_10_1ClientLocalFeederRejectsArbitraryPath(t *testing.T) {
	t.Parallel()

	db := newM66101TestDB(t)
	offlineStore := library.NewOfflinePinStore(db)
	mirrorStore := library.NewMirrorStore(db)

	// Create an arbitrary unowned file outside any store.
	arbitraryFile := writeM66101AudioFile(t, t.TempDir(), "secret.flac", []byte("not-in-any-store"))
	arbitraryURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(arbitraryFile)}).String()

	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)
	mgr.setLocalLibrary(newStoreCastLocalLibrary(offlineStore, nil, mirrorStore, nil))
	mgr.localSrv.SetLANIPsForTest(func() []netip.Addr {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}
	})

	callM66(t, r, "cast.discover", map[string]any{})
	for _, badURL := range []string{"file:///etc/passwd", arbitraryURL} {
		prepared := decodeM66[struct {
			Castable bool   `json:"castable"`
			Reason   string `json:"reason"`
		}](t, callM66(t, r, "cast.prepare", map[string]any{
			"track": map[string]any{
				"title":       "Arbitrary",
				"artist_name": "Untrusted",
				"stream_url":  badURL,
			},
		}), "prepare arbitrary")
		if prepared.Castable {
			t.Fatalf("arbitrary file path %q was erroneously accepted for casting", badURL)
		}
	}
	if mgr.localSrv.Port() != 0 {
		t.Fatalf("LocalMediaServer should never have started for rejected paths, port=%d", mgr.localSrv.Port())
	}
	if len(fake.streamCalls) != 0 {
		t.Fatalf("file:// paths must not hit RegisterCastStream, got %d calls", len(fake.streamCalls))
	}
}

func TestM66_10_1MatchManifestHandlesMissingAlbumAndDuplicates(t *testing.T) {
	t.Parallel()

	cidMP3 := "sha256:" + strings.Repeat("1", 64)
	cidFLAC := "sha256:" + strings.Repeat("2", 64)

	media := m66MediaServer(t, http.StatusOK)
	fake := m66FakeDaemon(media.URL)
	fake.info.DlnaEnabled = false
	page := &pbv1.ExportLibraryManifestResponse{
		Total: 2,
		Tracks: []*pbv1.ManifestTrack{
			{
				ContentId:   cidMP3,
				Title:       "Nightcall",
				Artist:      "Kavinsky",
				Album:       "OutRun (Deluxe Edition)",
				Codec:       "MP3",
				MimeType:    "audio/mpeg",
				BitrateKbps: 320,
				SizeBytes:   8_000_000,
				State:       "present",
			},
			{
				ContentId:   cidFLAC,
				Title:       "Nightcall",
				Artist:      "Kavinsky",
				Album:       "OutRun (Deluxe Edition)",
				Codec:       "FLAC",
				MimeType:    "audio/flac",
				BitrateKbps: 980,
				SizeBytes:   32_000_000,
				State:       "present",
			},
		},
	}
	fake.manifestPages = []*pbv1.ExportLibraryManifestResponse{page, page}
	fake.items[cidFLAC] = &pbv1.LibraryItemInfo{
		ItemId:    "itm_" + strings.Repeat("c", 24),
		ContentId: cidFLAC,
		Title:     "Nightcall",
		Artist:    "Kavinsky",
		Album:     "OutRun (Deluxe Edition)",
		MimeType:  "audio/flac",
		SizeBytes: 32_000_000,
	}

	mdns := &fakeCastMDNS{devices: []cast.Device{m661ChromecastDevice()}}
	conn := chromecasttest.NewFakeConn()
	r, mgr, _, _ := m661Router(t, fake, nil, mdns, conn)

	// 1. Different album tag ("OutRun" vs "OutRun (Deluxe Edition)") + 2 versions -> picks FLAC deterministically.
	gotCID, ok, oldDaemon := mgr.matchManifest(context.Background(), castTrackRequest{
		Title:      "Nightcall",
		ArtistName: "Kavinsky",
		Album:      "OutRun",
	})
	if oldDaemon || !ok || gotCID != cidFLAC {
		t.Fatalf("matchManifest (differing album + duplicates) = (%q, %v, %v), want (%q, true, false)", gotCID, ok, oldDaemon, cidFLAC)
	}

	// 2. Omitted album tag -> also picks FLAC deterministically and prepares cleanly.
	fake.manifestCalls = 0
	callM66(t, r, "cast.discover", map[string]any{})
	prepared := decodeM66[struct {
		Castable  bool   `json:"castable"`
		PrepareID string `json:"prepare_id"`
	}](t, callM66(t, r, "cast.prepare", map[string]any{
		"track": map[string]any{
			"title":       "Nightcall",
			"artist_name": "Kavinsky",
			"duration_ms": 258000,
		},
	}), "prepare")
	if !prepared.Castable || prepared.PrepareID == "" {
		t.Fatalf("prepare via relaxed matchManifest failed: %+v", prepared)
	}
	_ = time.Second
}
