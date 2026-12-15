package app

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// daemonLibraryPinner adapts the Core M19 library RPCs to the offline pin
// manager. It never copies bytes: the daemon owns staging, promotion and the
// canonical library path.
type daemonLibraryPinner struct {
	client    *daemon.Client
	metaStore *library.YouTubeMetaStore
}

func newDaemonLibraryPinner(client *daemon.Client) *daemonLibraryPinner {
	if client == nil {
		return nil
	}
	return &daemonLibraryPinner{client: client}
}

func (p *daemonLibraryPinner) WithYouTubeMetaStore(meta *library.YouTubeMetaStore) *daemonLibraryPinner {
	if p != nil {
		p.metaStore = meta
	}
	return p
}

// PinOfflineTrack pins one resolved source in the daemon library.
func (p *daemonLibraryPinner) PinOfflineTrack(
	ctx context.Context,
	spec library.OfflineTrackSpec,
	src library.OfflineResolvedSource,
	kind, scopeType, scopeID string,
) (*library.OfflineLibraryItem, error) {
	if p == nil || p.client == nil {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	if strings.TrimSpace(src.YouTubeVideoID) != "" {
		item, err := startAndWaitYouTubeTrackPin(
			ctx, p.client, p.metaStore, spec, src.YouTubeVideoID,
			"", kind, scopeType, scopeID, parentDownloadSessionFromContext(ctx),
		)
		if err == nil && item != nil {
			item.ProviderKind = "youtube_music"
			item.ProviderName = "YouTube Music"
			item.Delivery = "youtube_music"
			item.ReleaseTitle = spec.AlbumTitle
		}
		return item, err
	}
	if !p.client.IsConnected() || !p.client.SupportsLibrary() {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	localDaemon := p.client.LocalDaemon()
	key, ok := libraryKeyForSource(src)
	if !ok {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	kind = library.NormalizePinKind(kind)
	prov := library.ProvenanceForOfflineSource(&src)
	var hint *pbv1.LibraryProvenanceHint
	if prov.ProviderKind != "" || prov.ProviderName != "" || prov.DebridProvider != "" || prov.ReleaseTitle != "" {
		hint = &pbv1.LibraryProvenanceHint{
			ProviderKind:   prov.ProviderKind,
			ProviderName:   prov.ProviderName,
			Delivery:       prov.Delivery,
			DebridProvider: prov.DebridProvider,
			ReleaseTitle:   prov.ReleaseTitle,
		}
	}
	resp, err := p.client.PinLibraryItems(ctx, &pbv1.PinLibraryItemsRequest{
		Keys:       []*pbv1.LibraryKey{key},
		PinKind:    kind,
		ScopeType:  scopeType,
		ScopeId:    scopeID,
		Provenance: hint,
	})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return nil, library.ErrOfflineLibraryUnavailable
		}
		return nil, err
	}
	if resp == nil || len(resp.GetResults()) != 1 {
		return nil, fmt.Errorf("daemon pin returned %d results", len(resp.GetResults()))
	}
	res := resp.GetResults()[0]
	if !res.GetOk() || res.GetItem() == nil {
		msg := strings.TrimSpace(res.GetError())
		if msg == "" {
			msg = "daemon library pin failed"
		}
		return nil, errors.New(msg)
	}
	item := res.GetItem()
	absPath := strings.TrimSpace(res.GetAbsPath())
	if localDaemon {
		if absPath == "" {
			return nil, errors.New("daemon library pin returned no canonical path")
		}
	} else {
		absPath = ""
	}
	itemProv := library.ProvenanceFromDaemonItem(item)
	return &library.OfflineLibraryItem{
		PinID: string(res.GetPinId()), ItemID: item.GetItemId(), ContentID: item.GetContentId(),
		AbsPath: absPath, RelPath: item.GetRelPath(), State: item.GetState(),
		Action: res.GetAction(), SizeBytes: int64(item.GetSizeBytes()),
		Artist: item.GetArtist(), Album: item.GetAlbum(), Title: item.GetTitle(),
		TrackNo: int(item.GetTrackNo()), DiscNo: int(item.GetDiscNo()), Year: int(item.GetYear()),
		MIMEType: item.GetMimeType(), Shared: item.GetShared(),
		RemoteDaemon:       !localDaemon,
		ProviderKind:       itemProv.Provenance.ProviderKind,
		ProviderName:       itemProv.Provenance.ProviderName,
		Delivery:           itemProv.Provenance.Delivery,
		DebridProviderName: itemProv.Provenance.DebridProvider,
		ReleaseTitle:       itemProv.Provenance.ReleaseTitle,
		GroupName:          itemProv.Provenance.GroupName,
		Codec:              itemProv.Quality.Codec,
		BitrateKbps:        itemProv.Quality.BitrateKbps,
		SampleRateHz:       itemProv.Quality.SampleRateHz,
		BitDepth:           itemProv.Quality.BitDepth,
		Channels:           itemProv.Quality.Channels,
		SeedingActive:      item.GetSeedingActive(),
		UploadedBytes:      item.GetUploadedBytes(),
		SeedLinksCount:     item.GetSeedLinksCount(),
	}, nil
}

// UnpinOfflineTracks removes daemon pins, ignoring unsupported daemons.
func (p *daemonLibraryPinner) UnpinOfflineTracks(ctx context.Context, pinIDs, contentIDs []string) error {
	if p == nil || p.client == nil || !p.client.IsConnected() || !p.client.SupportsLibrary() {
		return nil
	}
	_, err := p.client.UnpinLibraryItems(ctx, pinIDs, contentIDs)
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return nil
		}
		return err
	}
	return nil
}

// ResolveOfflineLibraryItem reads the current daemon state for a content id.
func (p *daemonLibraryPinner) ResolveOfflineLibraryItem(ctx context.Context, contentID string) (*library.OfflineLibraryItem, error) {
	if p == nil || p.client == nil || !p.client.IsConnected() || !p.client.SupportsLibrary() {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	contentID = strings.TrimSpace(contentID)
	if contentID == "" {
		return nil, library.ErrOfflineLibraryUnavailable
	}
	resp, err := p.client.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: contentID})
	if err != nil {
		if _, unsupported := daemon.IsFeatureUnsupported(err); unsupported {
			return nil, library.ErrOfflineLibraryUnavailable
		}
		return nil, err
	}
	localDaemon := p.client.LocalDaemon()
	if !resp.GetFound() || resp.GetItem() == nil {
		return &library.OfflineLibraryItem{ContentID: contentID, State: "missing", RemoteDaemon: !localDaemon}, nil
	}
	item := resp.GetItem()
	absPath := resp.GetAbsPath()
	if !localDaemon {
		absPath = ""
	}
	itemProv := library.ProvenanceFromDaemonItem(item)
	return &library.OfflineLibraryItem{
		ItemID: item.GetItemId(), ContentID: item.GetContentId(), AbsPath: absPath,
		RelPath: item.GetRelPath(), State: item.GetState(), SizeBytes: int64(item.GetSizeBytes()),
		Artist: item.GetArtist(), Album: item.GetAlbum(), Title: item.GetTitle(),
		TrackNo: int(item.GetTrackNo()), DiscNo: int(item.GetDiscNo()), Year: int(item.GetYear()),
		MIMEType: item.GetMimeType(), Shared: item.GetShared(),
		RemoteDaemon:       !localDaemon,
		ProviderKind:       itemProv.Provenance.ProviderKind,
		ProviderName:       itemProv.Provenance.ProviderName,
		Delivery:           itemProv.Provenance.Delivery,
		DebridProviderName: itemProv.Provenance.DebridProvider,
		ReleaseTitle:       itemProv.Provenance.ReleaseTitle,
		GroupName:          itemProv.Provenance.GroupName,
		Codec:              itemProv.Quality.Codec,
		BitrateKbps:        itemProv.Quality.BitrateKbps,
		SampleRateHz:       itemProv.Quality.SampleRateHz,
		BitDepth:           itemProv.Quality.BitDepth,
		Channels:           itemProv.Quality.Channels,
		SeedingActive:      item.GetSeedingActive(),
		UploadedBytes:      item.GetUploadedBytes(),
		SeedLinksCount:     item.GetSeedLinksCount(),
	}, nil
}

// libraryKeyForSource builds a daemon library key from a resolved offline
// source: pieces_root when known, otherwise a v1 (40-char) or v2 (64-char)
// info hash plus file index recovered from the source or deterministic
// transfer id.
func libraryKeyForSource(src library.OfflineResolvedSource) (*pbv1.LibraryKey, bool) {
	// Prefer info_hash + file_index when the opener knew both: the daemon can
	// then download a missing item from the group catalog or seed a promoted
	// external v1/v2 torrent from its unified library.
	if src.FileIndex >= 0 {
		for _, rawHash := range []string{src.InfoHashV2Hex, src.InfoHash} {
			hash := strings.ToLower(strings.TrimSpace(rawHash))
			if len(hash) != 40 && len(hash) != 64 {
				continue
			}
			if _, err := hex.DecodeString(hash); err == nil {
				return &pbv1.LibraryKey{InfoHash: hash, FileIndex: int32(src.FileIndex)}, true
			}
		}
	}
	pieces := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(src.PiecesRoot)), "sha256:")
	if len(pieces) == 64 {
		if raw, err := hex.DecodeString(pieces); err == nil && len(raw) == 32 {
			return &pbv1.LibraryKey{PiecesRoot: raw}, true
		}
	}
	tid := strings.TrimSpace(src.TransferID)
	for _, prefix := range []string{"external:", "debrid:"} {
		if !strings.HasPrefix(tid, prefix) {
			continue
		}
		parts := strings.Split(strings.TrimPrefix(tid, prefix), ":")
		if len(parts) != 2 {
			continue
		}
		hash := strings.ToLower(strings.TrimSpace(parts[0]))
		idx, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || idx < 0 || (len(hash) != 40 && len(hash) != 64) {
			continue
		}
		if _, derr := hex.DecodeString(hash); derr != nil {
			continue
		}
		return &pbv1.LibraryKey{InfoHash: hash, FileIndex: int32(idx)}, true
	}
	return nil, false
}
