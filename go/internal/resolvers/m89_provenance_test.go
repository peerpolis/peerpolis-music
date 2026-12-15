package resolvers

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m89LibraryDaemon struct {
	*fakeDaemonClient
	supportsLibrary bool
	pins            []*pbv1.LibraryPinInfo
	pathByContent   map[string]string
}

func (m *m89LibraryDaemon) SupportsLibrary() bool { return m.supportsLibrary }
func (m *m89LibraryDaemon) ListLibraryPins(context.Context, string, string, uint32) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{Pins: m.pins}, nil
}
func (m *m89LibraryDaemon) ResolveLibraryPath(_ context.Context, key *pbv1.LibraryKey) (*pbv1.ResolveLibraryPathResponse, error) {
	path := m.pathByContent[key.GetContentId()]
	return &pbv1.ResolveLibraryPathResponse{Found: path != "", AbsPath: path}, nil
}

func m89ResolverWAV(path string) {
	buf := make([]byte, 44)
	copy(buf[0:4], "RIFF")
	binary.LittleEndian.PutUint32(buf[4:8], 36)
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	binary.LittleEndian.PutUint32(buf[16:20], 16)
	binary.LittleEndian.PutUint16(buf[20:22], 1)
	binary.LittleEndian.PutUint16(buf[22:24], 2)
	binary.LittleEndian.PutUint32(buf[24:28], 44100)
	binary.LittleEndian.PutUint32(buf[28:32], 176400)
	binary.LittleEndian.PutUint16(buf[32:34], 4)
	binary.LittleEndian.PutUint16(buf[34:36], 16)
	copy(buf[36:40], "data")
	binary.LittleEndian.PutUint32(buf[40:44], 0)
	_ = os.WriteFile(path, buf, 0o644)
}

func TestM89DaemonLibraryCandidateMapsProvenanceAndOldDaemonFallback(t *testing.T) {
	ctx := context.Background()
	media := t.TempDir()
	absPath := filepath.Join(media, "track.wav")
	m89ResolverWAV(absPath)
	track := metadata.TrackMeta{RecordingMBID: "rec-m89", Title: "One", ArtistName: "Artist", AlbumTitle: "Discovery"}

	// Core M44 item: Provenance + seeding fields are preserved.
	newItem := &pbv1.LibraryItemInfo{
		ContentId: "sha256:new-m89", Title: "One", Artist: "Artist", Album: "Discovery",
		State: "present", SizeBytes: 44, Codec: "WAV", SampleRateHz: 44100, BitDepth: 16, Channels: 2,
		Provenance: &pbv1.LibraryProvenanceHint{
			ProviderKind: "torznab", ProviderName: "RuTracker", Delivery: "swarm",
			ReleaseTitle: "Discovery FLAC",
		},
		SeedingActive: true, UploadedBytes: 42_300_000, SeedLinksCount: 1,
	}
	fake := &m89LibraryDaemon{
		fakeDaemonClient: &fakeDaemonClient{connected: true, status: daemon.DaemonStatus{Connected: true}},
		supportsLibrary:  true,
		pins: []*pbv1.LibraryPinInfo{{
			PinId: "pin-new", ContentId: "sha256:new-m89", PinKind: "deliberate", Item: newItem,
		}},
		pathByContent: map[string]string{"sha256:new-m89": absPath},
	}
	resolver := NewStreamResolver(fake, QualityLossless)
	cand, ok := resolver.resolveDaemonLocalLibraryCandidate(ctx, track, "")
	if !ok {
		t.Fatal("expected daemon local library candidate")
	}
	if !cand.IsLocal || cand.Tier != TierLocal || cand.AvailabilityTier != metadata.AvailabilityLocal {
		t.Fatalf("local flags = %+v", cand)
	}
	if cand.ProviderKind != "torznab" || cand.ProviderName != "RuTracker" ||
		cand.Delivery != "swarm" || cand.ReleaseTitle != "Discovery FLAC" {
		t.Fatalf("candidate provenance = %+v", cand)
	}
	if !cand.SeedingActive || cand.UploadedBytes != 42_300_000 || cand.SeedLinksCount != 1 {
		t.Fatalf("candidate seeding = %+v", cand)
	}
	if cand.SourceLabel == "Daemon Library" || cand.ProviderName == "Daemon Library" {
		t.Fatalf("candidate erased provenance to Daemon Library: %+v", cand)
	}

	// Older daemon (< Core M44): honest GetOrigin() mapping.
	origins := []struct {
		origin   string
		kind     string
		name     string
		delivery string
	}{
		{"archive", "archive_org", "Internet Archive", "archive"},
		{"youtube", "youtube_music", "YouTube Music", "youtube_music"},
		{"debrid", "debrid", "Debrid", "debrid"},
		{"external", "torznab", "BitTorrent", "swarm"},
		{"torrent", "peerpolis", "PeerPolis Group", "peerpolis"},
		{"legacy_import", "local", "Local Import", "direct"},
	}
	for _, tc := range origins {
		cid := "sha256:old-" + tc.origin
		oldItem := &pbv1.LibraryItemInfo{
			ContentId: cid, Title: "One", Artist: "Artist", Album: "Discovery",
			Origin: tc.origin, State: "present", SizeBytes: 44,
		}
		oldFake := &m89LibraryDaemon{
			fakeDaemonClient: &fakeDaemonClient{connected: true, status: daemon.DaemonStatus{Connected: true}},
			supportsLibrary:  true,
			pins: []*pbv1.LibraryPinInfo{{
				PinId: "pin-old-" + tc.origin, ContentId: cid, PinKind: "deliberate", Item: oldItem,
			}},
			pathByContent: map[string]string{cid: absPath},
		}
		r := NewStreamResolver(oldFake, QualityLossless)
		c, found := r.resolveDaemonLocalLibraryCandidate(ctx, track, "")
		if !found {
			t.Fatalf("origin %s: no candidate", tc.origin)
		}
		if c.ProviderKind != tc.kind || c.ProviderName != tc.name || c.Delivery != tc.delivery {
			t.Fatalf("origin %s mapped to kind=%q name=%q delivery=%q", tc.origin,
				c.ProviderKind, c.ProviderName, c.Delivery)
		}
	}

	// Genuinely unknown origin uses the honest fallback, never Daemon Library.
	cidUnknown := "sha256:old-unknown"
	unknownFake := &m89LibraryDaemon{
		fakeDaemonClient: &fakeDaemonClient{connected: true, status: daemon.DaemonStatus{Connected: true}},
		supportsLibrary:  true,
		pins: []*pbv1.LibraryPinInfo{{
			PinId: "pin-unknown", ContentId: cidUnknown, PinKind: "deliberate",
			Item: &pbv1.LibraryItemInfo{
				ContentId: cidUnknown, Title: "One", Artist: "Artist", State: "present", SizeBytes: 44,
			},
		}},
		pathByContent: map[string]string{cidUnknown: absPath},
	}
	rUnknown := NewStreamResolver(unknownFake, QualityLossless)
	cUnknown, found := rUnknown.resolveDaemonLocalLibraryCandidate(ctx, track, "")
	if !found {
		t.Fatal("unknown origin: no candidate")
	}
	if cUnknown.ProviderName != "Local Library (origin unknown)" ||
		cUnknown.SourceLabel != "Local Library (origin unknown)" {
		t.Fatalf("unknown fallback = %+v", cUnknown)
	}

	// Offline pin candidate preserves original provenance and probed quality.
	hash40 := strings.Repeat("c", 40)
	pin := &library.OfflinePin{
		PinID: "pin-m89", LocalPath: absPath, SizeBytes: 44, ContentID: "sha256:new-m89",
		OriginProviderKind: "torznab", OriginProviderName: "RuTracker", OriginDelivery: "swarm",
		OriginReleaseTitle: "Discovery FLAC", OriginSourceLabel: "RuTracker", OriginInfoHash: hash40,
		Codec: "WAV", SampleRateHz: 44100, BitDepth: 16, Channels: 2,
	}
	pinCand, built := offlineCandidateFromPin(pin)
	if !built {
		t.Fatal("offline pin did not build candidate")
	}
	if !pinCand.IsLocal || pinCand.Tier != TierLocal || pinCand.ProviderKind != "torznab" ||
		pinCand.ProviderName != "RuTracker" || pinCand.Delivery != "swarm" ||
		pinCand.ReleaseTitle != "Discovery FLAC" {
		t.Fatalf("offline pin candidate = %+v", pinCand)
	}
	if pinCand.Codec != "WAV" || pinCand.SampleRateHz != 44100 || pinCand.BitDepth != 16 {
		t.Fatalf("offline pin quality = %+v", pinCand)
	}
	unknownPinCand, built := offlineCandidateFromPin(&library.OfflinePin{PinID: "pin-unknown", LocalPath: absPath, SizeBytes: 44})
	if !built {
		t.Fatal("unknown pin did not build candidate")
	}
	if unknownPinCand.ProviderName != "Local Library (origin unknown)" ||
		unknownPinCand.ProviderKind != "offline_pin" ||
		unknownPinCand.SourceLabel == "Offline Pinned" {
		t.Fatalf("unknown pin fallback = %+v", unknownPinCand)
	}

	// Resolver offline fast path returns the same real provenance and live
	// reciprocal seeding stats for the pinned content id.
	seededFake := &m89LibraryDaemon{
		fakeDaemonClient: &fakeDaemonClient{connected: true, status: daemon.DaemonStatus{Connected: true}},
		supportsLibrary:  true,
		pins: []*pbv1.LibraryPinInfo{{
			PinId: "pin-seeded", ContentId: "sha256:new-m89", PinKind: "deliberate",
			Item: &pbv1.LibraryItemInfo{
				ContentId: "sha256:new-m89", Title: "One", Artist: "Artist", State: "present",
				SizeBytes: 44, SeedingActive: true, UploadedBytes: 42_300_000, SeedLinksCount: 1,
			},
		}},
	}
	seededResolver := NewStreamResolver(seededFake, QualityLossless)
	seededResolver.SetOfflinePinLookup(&m40StubOfflinePins{pin: pin})
	resolved, err := seededResolver.Resolve(context.Background(), metadata.TrackMeta{
		RecordingMBID: "rec-m89", Title: "One", ArtistName: "Artist", AlbumTitle: "Discovery",
	}, ResolveOptions{})
	if err != nil {
		t.Fatalf("Resolve offline pin: %v", err)
	}
	if resolved.Best == nil || !resolved.Best.IsLocal || resolved.Best.Tier != TierLocal {
		t.Fatalf("Resolve offline best = %+v", resolved.Best)
	}
	if resolved.Best.ProviderKind != "torznab" || resolved.Best.ProviderName != "RuTracker" ||
		resolved.Best.Delivery != "swarm" || resolved.Best.ReleaseTitle != "Discovery FLAC" {
		t.Fatalf("Resolve offline provenance = %+v", resolved.Best)
	}
	if !resolved.Best.SeedingActive || resolved.Best.UploadedBytes != 42_300_000 || resolved.Best.SeedLinksCount != 1 {
		t.Fatalf("Resolve offline seeding = %+v", resolved.Best)
	}
}
