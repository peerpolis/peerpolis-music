package resolvers

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

type m91ResolverProvider struct {
	cands []StreamCandidate
}

func (p *m91ResolverProvider) ID() string    { return "m91-provider" }
func (p *m91ResolverProvider) Kind() string  { return ProviderKindTorznab }
func (p *m91ResolverProvider) Name() string  { return "M91 Provider" }
func (p *m91ResolverProvider) Priority() int { return 1 }
func (p *m91ResolverProvider) Resolve(_ context.Context, _ metadata.TrackMeta, _ ResolveOptions) ([]StreamCandidate, error) {
	return append([]StreamCandidate(nil), p.cands...), nil
}

type m91InspectBridge struct {
	mu         sync.Mutex
	metaReqs   int
	bep9Reqs   int
	metaHashes map[string]bool
	files      []*pbv1.ExternalTorrentFile
}

func (b *m91InspectBridge) SupportsExternalStreams() bool { return true }

func (b *m91InspectBridge) InspectExternalTorrent(_ context.Context, req *pbv1.InspectExternalTorrentRequest) (*pbv1.InspectExternalTorrentResponse, error) {
	b.mu.Lock()
	if len(req.GetMetainfo()) > 0 {
		b.metaReqs++
		if b.metaHashes == nil {
			b.metaHashes = map[string]bool{}
		}
		b.metaHashes[req.GetInfoHash()] = true
	} else {
		b.bep9Reqs++
	}
	files := append([]*pbv1.ExternalTorrentFile(nil), b.files...)
	b.mu.Unlock()
	return &pbv1.InspectExternalTorrentResponse{
		InfoHash:       req.GetInfoHash(),
		TorrentName:    "Artist - Album",
		Files:          files,
		TotalFileCount: uint32(len(files)),
		AudioFileCount: uint32(len(files)),
	}, nil
}

func (b *m91InspectBridge) OpenExternalPublicStream(context.Context, *pbv1.OpenExternalPublicStreamRequest) (*pbv1.OpenExternalPublicStreamResponse, error) {
	return nil, nil
}

func m91AlbumTorrentRaw(seed byte, title string) ([]byte, string) {
	info := bencodeDict(
		bencodeKV{"files", bencodeList(
			bencodeDict(
				bencodeKV{"length", bencodeInt(24_000_000)},
				bencodeKV{"path", bencodeList(bencodeStr("01 - Track One.flac"))},
			),
			bencodeDict(
				bencodeKV{"length", bencodeInt(22_000_000)},
				bencodeKV{"path", bencodeList(bencodeStr("02 - Track Two.flac"))},
			),
			bencodeDict(
				bencodeKV{"length", bencodeInt(20_000_000)},
				bencodeKV{"path", bencodeList(bencodeStr("03 - Track Three.flac"))},
			),
		)},
		bencodeKV{"name", bencodeStr(title)},
		bencodeKV{"piece length", bencodeInt(262144)},
		bencodeKV{"pieces", bencodeBytes(bytes.Repeat([]byte{seed}, 20))},
	)
	sum := sha1.Sum(info)
	hash := hex.EncodeToString(sum[:])
	raw := bencodeDict(
		bencodeKV{"announce", bencodeStr("http://tracker.local/announce")},
		bencodeKV{"info", info},
	)
	return raw, hash
}

func TestM91InspectGroupUsesMetaInfoCacheAndInspectsAllCachedRows(t *testing.T) {
	cache := NewMetaInfoCache(t.TempDir())
	cands := make([]StreamCandidate, 0, 14)
	cachedHashes := map[string]bool{}
	for i := 0; i < 12; i++ {
		raw, hash := m91AlbumTorrentRaw(byte(i+1), fmt.Sprintf("Artist - Album %02d", i))
		if storedHash, ok := cache.Put(raw, hash); !ok || storedHash != hash {
			t.Fatalf("MetaInfoCache.Put torrent %d failed", i)
		}
		cachedHashes[hash] = true
		cands = append(cands, StreamCandidate{
			CandidateID:   fmt.Sprintf("m91-cached-%02d", i),
			Tier:          TierExternal,
			Visibility:    "PUBLIC_OPEN",
			InfoHash:      hash,
			ProviderID:    "m91-provider",
			ProviderKind:  ProviderKindTorznab,
			ProviderName:  "M91 Provider",
			ReleaseTitle:  fmt.Sprintf("Artist - Album %02d [FLAC]", i),
			Seeders:       10 + i,
			Codec:         "FLAC",
			RelevanceTier: RelevanceExactAlbumTrack,
			SourceLabel:   "External",
		})
	}
	for i := 0; i < 2; i++ {
		hash := fmt.Sprintf("%040x", 0xc0de00+i)
		cands = append(cands, StreamCandidate{
			CandidateID:   fmt.Sprintf("m91-magnet-%02d", i),
			Tier:          TierExternal,
			Visibility:    "PUBLIC_OPEN",
			InfoHash:      hash,
			ProviderID:    "m91-provider",
			ProviderKind:  ProviderKindTorznab,
			ProviderName:  "M91 Provider",
			ReleaseTitle:  fmt.Sprintf("Artist - Album Magnet %02d [FLAC]", i),
			Seeders:       200 + i,
			Codec:         "FLAC",
			RelevanceTier: RelevanceExactAlbumTrack,
			SourceLabel:   "External",
		})
	}
	bridge := &m91InspectBridge{
		files: []*pbv1.ExternalTorrentFile{
			{FileIndex: 0, Path: "01 - Track One.flac", SizeBytes: 24_000_000},
			{FileIndex: 1, Path: "02 - Track Two.flac", SizeBytes: 22_000_000},
			{FileIndex: 2, Path: "03 - Track Three.flac", SizeBytes: 20_000_000},
		},
	}
	stream := NewStreamResolver(nil, QualityLossless)
	stream.SetExternalBridge(bridge)
	stream.SetMetaInfoCache(cache)
	stream.RegisterExternalResolver(&m91ResolverProvider{cands: cands})
	resolver := NewAlbumSourceResolver(stream)

	tracks := []metadata.TrackMeta{
		{RecordingMBID: "m91-rec-1", Title: "Track One", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1},
		{RecordingMBID: "m91-rec-2", Title: "Track Two", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 2},
		{RecordingMBID: "m91-rec-3", Title: "Track Three", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 3},
	}
	res, err := resolver.Resolve(context.Background(), AlbumSourcesOptions{
		Tracks:               tracks,
		AlbumTitle:           "Album",
		ArtistName:           "Artist",
		IncludeExternal:      true,
		SkipLocal:            true,
		TotalTimeout:         10 * time.Second,
		ProviderTimeout:      2 * time.Second,
		ProviderPhaseTimeout: 2 * time.Second,
		InspectTimeout:       2 * time.Second,
		InspectConcurrency:   4,
	})
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	bridge.mu.Lock()
	metaReqs, bep9Reqs := bridge.metaReqs, bridge.bep9Reqs
	metaHashes := bridge.metaHashes
	bridge.mu.Unlock()
	if metaReqs != 12 {
		t.Fatalf("InspectExternalTorrent metainfo requests = %d, want 12", metaReqs)
	}
	if bep9Reqs != 2 {
		t.Fatalf("InspectExternalTorrent network (BEP 9) requests = %d, want 2", bep9Reqs)
	}
	for hash := range cachedHashes {
		if !metaHashes[hash] {
			t.Fatalf("cached hash %s was not inspected with Metainfo", hash)
		}
	}
	if res.InspectTotal != 14 || res.InspectDone != 14 {
		t.Fatalf("inspect totals = %d/%d, want 14/14 (2-tier queue must inspect all cached rows plus network cap)", res.InspectDone, res.InspectTotal)
	}
	if len(res.Sources) != 14 {
		t.Fatalf("sources = %d, want 14", len(res.Sources))
	}
	for _, src := range res.Sources {
		if src.InspectState != "inspected" {
			t.Fatalf("source %s inspect_state = %q, want inspected (source=%+v)", src.InfoHash, src.InspectState, src)
		}
		if src.MatchedTracks != 3 || !src.Downloadable {
			t.Fatalf("source %s matched=%d downloadable=%v, want 3/true", src.InfoHash, src.MatchedTracks, src.Downloadable)
		}
	}
}

func TestM91LocalMetainfoFallbackAndNonTorrentReady(t *testing.T) {
	// Offline/daemon-disconnected verification: cached metainfo still inspects
	// locally with zero network and a magnet-only row fails honestly.
	raw, hash := m91AlbumTorrentRaw(7, "Artist - Album Offline")
	cache := NewMetaInfoCache(t.TempDir())
	if _, ok := cache.Put(raw, hash); !ok {
		t.Fatal("cache.Put failed")
	}
	stream := NewStreamResolver(nil, QualityLossless)
	stream.SetMetaInfoCache(cache) // no external bridge: daemon disconnected
	resolver := NewAlbumSourceResolver(stream)
	g := &albumGroup{
		key:     "external:hash:" + hash,
		plane:   "external",
		primary: StreamCandidate{InfoHash: hash, ReleaseTitle: "Artist - Album Offline"},
	}
	ent, err := resolver.inspectGroup(context.Background(), g, time.Second)
	if err != nil {
		t.Fatalf("offline local inspect: %v", err)
	}
	if ent == nil || len(ent.resp.GetFiles()) != 3 {
		t.Fatalf("offline local files = %+v", ent)
	}
	magnetOnly := &albumGroup{
		key:     "external:hash:" + strings.Repeat("d", 40),
		plane:   "external",
		primary: StreamCandidate{InfoHash: strings.Repeat("d", 40), ReleaseTitle: "Artist - Album Offline"},
	}
	if _, err := resolver.inspectGroup(context.Background(), magnetOnly, time.Second); !errors.Is(err, errInspectDaemonDisconnected) {
		t.Fatalf("magnet-only daemon-disconnected error = %v, want errInspectDaemonDisconnected", err)
	}

	// Archive.org and other non-hash external sources are ready immediately.
	tracks := []metadata.TrackMeta{{RecordingMBID: "m91-archive-1", Title: "Track One", ArtistName: "Artist", AlbumTitle: "Album", TrackNumber: 1}}
	archiveCand := StreamCandidate{
		CandidateID: "archive:item:file", Tier: TierExternal, Visibility: "PUBLIC_OPEN",
		ProviderID: "archive_org", ProviderKind: ProviderKindArchive, ProviderName: "Internet Archive",
		Delivery: DeliveryArchive, ArchiveIdentifier: "item", ReleaseTitle: "Artist - Album",
		FileName: "01 - Track One.flac", Codec: "FLAC",
	}
	key := albumTrackKey(tracks[0])
	archive := &albumGroup{
		key: "external:archive:item", plane: "external", primary: archiveCand,
		cands: []StreamCandidate{archiveCand}, covers: map[string]bool{key: true},
		trackCands: map[string]StreamCandidate{key: archiveCand},
	}
	src := archive.toSource(tracks)
	if src.InspectState != "ready" || !src.Downloadable || src.DisabledReason != "" {
		t.Fatalf("archive source = inspect:%q downloadable:%v reason:%q, want ready/true/empty",
			src.InspectState, src.Downloadable, src.DisabledReason)
	}
}
