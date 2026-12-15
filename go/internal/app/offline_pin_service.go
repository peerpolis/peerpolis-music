package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

type offlinePinSourceInfo struct {
	SourceID           string
	AlbumKey           string
	ReleaseTitle       string
	Visibility         string
	Tier               int
	Provider           string
	ProviderKind       string
	ProviderName       string
	Mixed              bool
	InfoHash           string
	InfoHashV2         string
	DebridStatus       string
	DebridProviderID   string
	DebridProviderName string
	Delivery           string
	GroupID            string
	GroupName          string
	YouTubeAlbumID     string
	YouTubeVideoID     string
}

// offlinePinContent is the non-secret content identity captured while the source
// candidate is still in memory. UI M32 persists it after a completed download.
type offlinePinContent struct {
	TrackKey      string
	RecordingMBID string
	Title         string
	ArtistName    string
	AlbumTitle    string
	InfoHash      string
	InfoHashV2    string
	FileIndex     int32
	FileName      string
	SizeBytes     uint64
	Tier          int
	Visibility    string
	Delivery      string
	ReleaseTitle  string
}

type offlinePinPlan struct {
	Items             []library.OfflinePinItem
	Specs             []library.OfflineTrackSpec
	Unmatched         []library.OfflineTrackSpec
	MatchedCount      int
	Total             int
	Baseline          int
	Mixed             bool
	Source            offlinePinSourceInfo
	Session           *sourceSession
	ResolvedSource    resolvers.AlbumSource
	Content           map[string]offlinePinContent
	YouTubeCandidates map[string]resolvers.StreamCandidate
}

// UI M92 delivery modes accepted by offline.pin (OfflinePinRequest.DeliveryMode).
const (
	offlineDeliveryAuto    = "auto"
	offlineDeliveryTorrent = "torrent"
	offlineDeliveryDebrid  = "debrid"
)

// buildOfflinePinPlan resolves the exact per-track openers for one pin.
func (r *Router) buildOfflinePinPlan(ctx context.Context, req OfflinePinRequest, specs []library.OfflineTrackSpec, resolver *resolvers.StreamResolver, mgr *library.OfflinePinManager, candidateIDs map[string]string) (*offlinePinPlan, string, error) {
	plan := &offlinePinPlan{
		Total:             len(specs),
		Content:           map[string]offlinePinContent{},
		YouTubeCandidates: map[string]resolvers.StreamCandidate{},
	}
	fill := req.FillUnmatched
	scopeType := strings.ToLower(strings.TrimSpace(req.ScopeType))
	scopeID := strings.TrimSpace(req.ScopeID)

	// UI M92: an explicit delivery intent must be one of the known modes.
	deliveryMode := strings.ToLower(strings.TrimSpace(req.DeliveryMode))
	switch deliveryMode {
	case "", offlineDeliveryAuto, offlineDeliveryTorrent, offlineDeliveryDebrid:
		if deliveryMode == offlineDeliveryAuto {
			deliveryMode = ""
		}
	default:
		return nil, "invalid_argument", fmt.Errorf("unknown delivery_mode %q (want auto, torrent or debrid)", req.DeliveryMode)
	}

	var sess *sourceSession
	var source resolvers.AlbumSource
	if strings.TrimSpace(req.SourceSessionID) != "" {
		got, err := r.sourceSessions.Get(strings.TrimSpace(req.SourceSessionID))
		if err != nil {
			if errors.Is(err, errSourceSessionExpired) {
				return nil, "source_expired", errors.New("Source selection expired. Refresh sources and try again.")
			}
			return nil, "source_not_found", errors.New("That source is no longer available. Refresh sources.")
		}
		sess = got
		wantKey := albumKeyFor(req.ScopeID, "", firstAlbumTitle(specs))
		if scopeType != library.OfflineScopeAlbum || (wantKey != "" && got.AlbumKey != wantKey) {
			return nil, "source_mismatch", errors.New("This source belongs to a different album.")
		}
		src, ok := got.SourceByID(strings.TrimSpace(req.AlbumSourceID))
		if !ok {
			return nil, "source_not_found", errors.New("That source is no longer available. Refresh sources.")
		}
		source = src
		// UI M33: a post-render check may have proven this release cached after the
		// session was created. Apply the terminal answer to the local source copy so
		// the candidates open through the Debrid path, without mutating the session.
		if st, ok := r.debridStates.get(got.AlbumKey, src.InfoHash); ok && st.Status == resolvers.DebridStatusCached {
			source.DebridStatus = resolvers.DebridStatusCached
			source.DebridProviderID = st.ProviderID
			source.DebridProvider = st.ProviderName
			source.Delivery = resolvers.DeliveryDebrid
			source.Downloadable = true
			source.RequiresDebrid = false
		}
		plan.Session = got
		plan.ResolvedSource = source
		plan.Source = offlinePinSourceInfo{
			SourceID: src.SourceID, AlbumKey: got.AlbumKey, ReleaseTitle: src.ReleaseTitle,
			Visibility: src.Visibility, Tier: src.Tier, Provider: src.ProviderName,
			ProviderKind: src.ProviderKind, ProviderName: src.ProviderName,
			InfoHash: src.InfoHash, InfoHashV2: src.InfoHashV2,
			DebridStatus: src.DebridStatus, DebridProviderID: src.DebridProviderID,
			DebridProviderName: src.DebridProvider,
			Delivery:           src.Delivery, GroupID: src.GroupID, GroupName: src.GroupName,
			YouTubeAlbumID: src.YouTubeAlbumID, YouTubeVideoID: src.YouTubeVideoID,
		}
	}

	// UI M92: "debrid" forces the Debrid handoff for the selected release's
	// matched candidates. Reject cleanly when Debrid is disabled or the
	// release has no v1 info hash (Debrid requires one).
	debridProviderID, debridProviderName := "", ""
	if deliveryMode == offlineDeliveryDebrid {
		if !r.debridEnabled() {
			return nil, "debrid_disabled", errors.New("Debrid is disabled in Settings.")
		}
		if len(source.InfoHash) != 40 {
			return nil, "no_v1_hash", errors.New("This release has no v1 info hash, which Debrid requires.")
		}
		debridProviderID = strings.TrimSpace(source.DebridProviderID)
		debridProviderName = strings.TrimSpace(source.DebridProvider)
		if debridProviderID == "" {
			// Highest-priority configured provider (registry order).
			if providers := r.resolversProviders(); len(providers) > 0 {
				debridProviderID = providers[0].ID()
				debridProviderName = providers[0].Name()
			}
		}
	}

	// Existing pinned tracks are baseline, not new download items. A pin whose
	// canonical file was observed missing is not baseline: it must be re-pinned
	// (UI M27.1 "Download again").
	for _, spec := range specs {
		key := canonicalSpecKey(spec)
		if pin, found, err := r.offlineStore.GetPin(ctx, scopeType, scopeID, key); err == nil && found && pin.Status == library.OfflineStatusPinned && strings.TrimSpace(pin.LocalPath) != "" && !pinMissingFromLibrary(pin) {
			plan.Baseline++
			continue
		} else if found && err == nil && pin.Status == library.OfflineStatusError && !pinMissingFromLibrary(pin) && !r.isRemoteMirrorMode() {
			if existing, ok, _ := r.offlineStore.FindPresentDeliberatePinByTrack(ctx, key, spec.RecordingMBID, spec.ArtistName, spec.Title); ok && existing != nil {
				_, _ = r.offlineStore.UpsertPin(ctx, library.OfflinePin{
					ScopeType:            scopeType,
					ScopeID:              scopeID,
					TrackKey:             key,
					RecordingMBID:        spec.RecordingMBID,
					Title:                spec.Title,
					Artist:               spec.ArtistName,
					Album:                spec.AlbumTitle,
					GroupID:              existing.GroupID,
					PiecesRoot:           existing.PiecesRoot,
					LocalPath:            existing.LocalPath,
					RootPath:             existing.RootPath,
					SizeBytes:            existing.SizeBytes,
					Status:               library.OfflineStatusPinned,
					PinKind:              library.PinKindDeliberate,
					DaemonPinID:          existing.DaemonPinID,
					ContentID:            existing.ContentID,
					RelPath:              existing.RelPath,
					LibraryState:         "present",
					OriginProviderKind:   existing.OriginProviderKind,
					OriginProviderName:   existing.OriginProviderName,
					OriginDelivery:       existing.OriginDelivery,
					OriginDebridProvider: existing.OriginDebridProvider,
					OriginSourceLabel:    existing.OriginSourceLabel,
					OriginReleaseTitle:   existing.OriginReleaseTitle,
					OriginGroupName:      existing.OriginGroupName,
					OriginInfoHash:       existing.OriginInfoHash,
					Codec:                existing.Codec,
					BitrateKbps:          existing.BitrateKbps,
					SampleRateHz:         existing.SampleRateHz,
					BitDepth:             existing.BitDepth,
					Channels:             existing.Channels,
				})
				plan.Baseline++
				continue
			}
		}
		if sess == nil {
			// Legacy track-level candidate cache path.
			if cid := candidateIDs[key]; cid != "" {
				if r.candidateCache == nil {
					return nil, "candidate_expired", errors.New("Source selection expired.")
				}
				cand, err := r.candidateCache.Get(cid, key)
				if err != nil {
					code := "candidate_expired"
					if strings.Contains(strings.ToLower(err.Error()), "another track") {
						code = "candidate_mismatch"
					}
					return nil, code, err
				}
				plan.Items = append(plan.Items, library.OfflinePinItem{Spec: spec, Opener: r.openerForCandidate(resolver, cand, spec)})
				recordPlanContent(plan, spec, cand)
			} else {
				plan.Items = append(plan.Items, library.OfflinePinItem{Spec: spec})
			}
			continue
		}
		cand, ok := sess.CandidateForTrack(source.SourceID, key)
		if !ok || cand.CandidateID == "" {
			if fill {
				if _, fb, found := sess.FallbackForTrack(source.SourceID, key); found {
					plan.Mixed = true
					plan.Items = append(plan.Items, library.OfflinePinItem{Spec: spec, Opener: r.openerForCandidate(resolver, fb, spec)})
					recordPlanContent(plan, spec, fb)
					continue
				}
			}
			plan.Unmatched = append(plan.Unmatched, spec)
			continue
		}
		switch deliveryMode {
		case offlineDeliveryTorrent:
			// Explicit BitTorrent intent: use the swarm even when the release
			// is cached on Debrid.
			cand.DebridStatus = ""
			cand.DebridProviderID = ""
			cand.DebridProviderName = ""
			cand.Delivery = resolvers.DeliverySwarm
		case offlineDeliveryDebrid:
			// Explicit Debrid intent: every matched candidate of this release
			// opens through the Debrid handoff, whatever the instant check said.
			cand.Delivery = resolvers.DeliveryDebrid
			if strings.TrimSpace(cand.DebridProviderID) == "" {
				cand.DebridProviderID = debridProviderID
				cand.DebridProviderName = debridProviderName
			}
		default:
			if source.DebridStatus == resolvers.DebridStatusCached && strings.EqualFold(strings.TrimSpace(cand.InfoHash), strings.TrimSpace(source.InfoHash)) {
				cand.DebridStatus = resolvers.DebridStatusCached
				cand.DebridProviderID = source.DebridProviderID
				cand.DebridProviderName = source.DebridProvider
				cand.Delivery = resolvers.DeliveryDebrid
			}
		}
		plan.Items = append(plan.Items, library.OfflinePinItem{Spec: spec, Opener: r.openerForCandidate(resolver, cand, spec)})
		recordPlanContent(plan, spec, cand)
		if cand.Delivery == resolvers.DeliveryYouTubeMusic && strings.TrimSpace(cand.YouTubeVideoID) != "" {
			plan.YouTubeCandidates[key] = cand
		}
	}
	plan.Specs = specs
	plan.MatchedCount = len(plan.Items)
	plan.Source.Mixed = plan.Mixed
	return plan, "", nil
}

func firstAlbumTitle(specs []library.OfflineTrackSpec) string {
	for _, s := range specs {
		if strings.TrimSpace(s.AlbumTitle) != "" {
			return s.AlbumTitle
		}
	}
	return ""
}

func canonicalSpecKey(spec library.OfflineTrackSpec) string {
	if k := strings.TrimSpace(spec.TrackKey); k != "" {
		return k
	}
	return library.CanonicalTrackKey(spec.RecordingMBID, spec.ArtistName, spec.Title)
}

func (r *Router) openerForCandidate(resolver *resolvers.StreamResolver, cand resolvers.StreamCandidate, base library.OfflineTrackSpec) library.OfflineSourceOpener {
	return func(ctx context.Context, spec library.OfflineTrackSpec) (*library.OfflineResolvedSource, error) {
		if resolver == nil {
			return nil, library.ErrOfflineNoSource
		}
		opened, err := resolver.OpenCandidate(resolvers.WithManagedTrackersDisabled(ctx), cand, metadata.TrackMeta{
			RecordingMBID: spec.RecordingMBID, Title: spec.Title, ArtistName: spec.ArtistName,
			AlbumTitle: spec.AlbumTitle, DurationMS: spec.DurationMS,
		}, "")
		if err != nil {
			code, msg := library.OfflineErrorInfo(err)
			_ = code
			return nil, errors.New(msg)
		}
		oc := opened.Candidate
		if strings.TrimSpace(oc.StreamURL) != "" && !r.isTrustedStreamURL(oc.StreamURL) {
			return nil, library.ErrOfflineUnsafeURL
		}
		fileIndex := -1
		if oc.FileIndex != nil && *oc.FileIndex >= 0 {
			fileIndex = int(*oc.FileIndex)
		}
		return &library.OfflineResolvedSource{
			Tier: oc.Tier, GroupID: oc.GroupID, InfoHash: oc.InfoHash, InfoHashV2Hex: oc.InfoHashV2Hex,
			PiecesRoot: oc.PiecesRoot, StreamURL: oc.StreamURL, FileName: oc.FileName,
			SizeBytes: oc.SizeBytes, TransferID: transferIDForOpenedCandidate(oc),
			FileIndex:      fileIndex,
			ContentID:      oc.ContentID,
			MimeType:       oc.MimeType,
			Codec:          oc.Codec,
			YouTubeVideoID: oc.YouTubeVideoID,
			YouTubeAlbumID: oc.YouTubeAlbumID,
			ProviderKind:   oc.ProviderKind, ProviderName: oc.ProviderName, Delivery: oc.Delivery,
			DebridProviderName: oc.DebridProviderName, GroupName: oc.GroupName,
			SourceLabel: oc.SourceLabel, ReleaseTitle: oc.ReleaseTitle,
			BitrateKbps: oc.BitrateKbps, SampleRateHz: oc.SampleRateHz,
			BitDepth: oc.BitDepth, Channels: oc.Channels, QualityProbed: oc.QualityProbed,
		}, nil
	}
}

func transferIDForOpenedCandidate(c resolvers.StreamCandidate) string {
	if c.FileIndex == nil || *c.FileIndex < 0 {
		return ""
	}
	hash := strings.ToLower(strings.TrimSpace(c.InfoHash))
	if len(hash) != 40 && len(hash) != 64 {
		return ""
	}
	prefix := "external:"
	if c.Delivery == resolvers.DeliveryDebrid {
		prefix = "debrid:"
	}
	return fmt.Sprintf("%s%s:%d", prefix, hash, *c.FileIndex)
}

func (r *Router) createDownloadSession(ctx context.Context, req OfflinePinRequest, plan *offlinePinPlan, title, subtitle string) (*library.DownloadSession, bool) {
	if r.downloadsStore == nil {
		return nil, false
	}
	scopeType := strings.ToLower(strings.TrimSpace(req.ScopeType))
	scopeID := strings.TrimSpace(req.ScopeID)
	scopeKey := library.OfflineScopeKey(scopeType, scopeID, "")
	if existing, ok, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey); ok {
		return &existing, true
	}
	kind := scopeType
	if kind == "" {
		kind = "track"
	}
	albumMBID := ""
	artistName := ""
	if len(plan.Specs) > 0 {
		artistName = plan.Specs[0].ArtistName
	}
	if scopeType == library.OfflineScopeAlbum {
		albumMBID = scopeID
	}
	sess := library.DownloadSession{
		ScopeType: scopeType, ScopeID: scopeID, ScopeKey: scopeKey, Kind: kind,
		Title: title, Subtitle: subtitle, AlbumMBID: albumMBID, ArtistName: artistName,
		SourceKind: "user", State: "active", SourceTier: plan.Source.Tier,
		SourceVisibility: plan.Source.Visibility, SourceProvider: plan.Source.Provider,
		SourceRelease: plan.Source.ReleaseTitle, MixedSources: plan.Mixed,
		TotalTracks: plan.Total, PendingTracks: len(plan.Items),
		UnmatchedTracks: len(plan.Unmatched),
		OfflineDir: func() string {
			if r.offlineMgr != nil {
				return r.offlineMgr.OfflineDir()
			}
			return ""
		}(),
		StartedAt: nowUnix(),
	}
	tracks := make([]library.DownloadSessionTrack, 0, plan.Total)
	ordinal := 0
	for _, spec := range plan.Specs {
		key := canonicalSpecKey(spec)
		pin, found, _ := r.offlineStore.GetPin(ctx, scopeType, scopeID, key)
		st := "pending"
		path := ""
		size := int64(0)
		if found && pin.Status == library.OfflineStatusPinned && !pinMissingFromLibrary(pin) {
			st = "pinned"
			path = pin.LocalPath
			size = pin.SizeBytes
		}
		tracks = append(tracks, library.DownloadSessionTrack{
			Ordinal: ordinal, TrackKey: key, RecordingMBID: spec.RecordingMBID,
			Title: spec.Title, ArtistName: spec.ArtistName, AlbumTitle: spec.AlbumTitle,
			DurationMS: spec.DurationMS, State: st, Percent: -1, LocalPath: path,
			FileSize: size, VerificationState: "unverified",
		})
		ordinal++
	}
	for _, spec := range plan.Unmatched {
		tracks = append(tracks, library.DownloadSessionTrack{
			Ordinal: ordinal, TrackKey: canonicalSpecKey(spec), RecordingMBID: spec.RecordingMBID,
			Title: spec.Title, ArtistName: spec.ArtistName, AlbumTitle: spec.AlbumTitle,
			DurationMS: spec.DurationMS, State: "unmatched", Percent: -1,
			ErrorCode: "unmatched", ErrorText: "Not included in the selected release.", VerificationState: "unverified",
		})
		ordinal++
	}
	created, err := r.downloadsStore.Create(ctx, sess)
	if err != nil {
		if existing, ok, _ := r.downloadsStore.FindActiveByScope(ctx, scopeKey); ok {
			return &existing, true
		}
		return nil, false
	}
	_ = r.downloadsStore.ReplaceTracks(ctx, created.SessionID, tracks)
	return &created, false
}

func (r *Router) finalizeDownloadSession(ctx context.Context, sess *library.DownloadSession, plan *offlinePinPlan, res library.PinResult) {
	// Capture the store once: Router.Stop() nils the field, and a retry goroutine may
	// reach this point after shutdown. Reading r.downloadsStore at each call site
	// would race with that write and panic (M41 retry under load).
	store := r.downloadsStore
	if store == nil || sess == nil {
		return
	}
	tracks, _ := store.ListItems(ctx, sess.SessionID, 0, 10000)
	byKey := make(map[string]*library.DownloadSessionTrack, len(tracks))
	for i := range tracks {
		byKey[tracks[i].TrackKey] = &tracks[i]
	}
	for _, tr := range res.Tracks {
		if item := byKey[tr.TrackKey]; item != nil {
			item.State = tr.Status
			switch tr.Status {
			case library.OfflineStatusPinned:
				item.State = "pinned"
				item.Percent = 100
			case library.OfflineStatusError:
				if tr.Phase == "canceled" {
					item.State = "canceled"
				} else {
					item.State = "failed"
				}
			}
			item.Percent = tr.Percent
			item.BytesDone = tr.BytesDone
			item.BytesTotal = tr.TotalBytes
			item.ErrorCode = tr.ErrorCode
			item.ErrorText = tr.ErrorText
			item.SourceTier = tr.SourceTier
			item.SourceLabel = tr.SourceLabel
		}
	}
	for _, pin := range res.Pins {
		if item := byKey[pin.TrackKey]; item != nil {
			item.State = "pinned"
			item.Percent = 100
			item.LocalPath = pin.LocalPath
			item.FileSize = pin.SizeBytes
		}
	}
	for _, spec := range plan.Unmatched {
		if item := byKey[canonicalSpecKey(spec)]; item != nil {
			item.State = "unmatched"
			item.ErrorCode = "unmatched"
			item.ErrorText = "Not included in the selected release."
		}
	}
	completed, failed, unmatched, pending := 0, 0, 0, 0
	for i := range tracks {
		switch tracks[i].State {
		case "pinned":
			completed++
		case "failed", "canceled":
			failed++
		case "unmatched":
			unmatched++
		default:
			pending++
		}
	}
	_ = store.ReplaceTracks(ctx, sess.SessionID, tracks)
	_ = store.UpdateProgress(ctx, sess.SessionID, completed, failed, unmatched, pending, sess.BytesDone, sess.BytesTotal)
	state := "completed"
	switch {
	case res.Paused:
		state = "paused"
	case res.Canceled:
		state = "canceled"
	case completed == 0 && failed > 0:
		state = "failed"
	case failed > 0 || unmatched > 0 || pending > 0:
		state = "partial"
	}
	finished := int64(0)
	if state == "completed" || state == "partial" || state == "canceled" || state == "failed" {
		finished = nowUnix()
	}
	_ = store.SetState(ctx, sess.SessionID, state, "", res.Message, finished)
	// UI M32: record the album/content mapping for completed downloads before
	// the event is emitted, so downloads/album-source consumers see it.
	r.recordCompletedDownloadMapping(ctx, sess, plan, tracks, state, completed)
	_ = r.Emit("downloads.updated", map[string]any{
		"download_id": sess.SessionID, "scope_key": sess.ScopeKey,
		"action": "finalize", "state": state,
	})
}

func downloadSessionTitle(ctx context.Context, libStore *library.LibraryStore, scopeType, scopeID string, specs []library.OfflineTrackSpec) (string, string) {
	switch scopeType {
	case library.OfflineScopePlaylist:
		if libStore != nil && strings.TrimSpace(scopeID) != "" {
			if pl, err := libStore.GetPlaylist(ctx, scopeID); err == nil {
				return pl.Name, "Playlist"
			}
		}
		return "Playlist", "Offline"
	case library.OfflineScopeLiked:
		return "Liked Songs", "Offline"
	case library.OfflineScopeTrack:
		if len(specs) > 0 {
			return specs[0].Title, specs[0].ArtistName
		}
		return "Track", "Offline"
	default:
		if len(specs) > 0 {
			title := specs[0].AlbumTitle
			if title == "" {
				title = scopeID
			}
			return title, specs[0].ArtistName
		}
		return scopeID, "Offline"
	}
}
