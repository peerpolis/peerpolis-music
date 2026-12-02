package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// ==========================================
// UI Milestone 9: Party Stream Resolver Adapter
// ==========================================

type partyStreamAdapter struct {
	resolver *resolvers.StreamResolver
	daemon   *daemon.Client
}

func newPartyStreamAdapter(resolver *resolvers.StreamResolver, daemonClient *daemon.Client) *partyStreamAdapter {
	return &partyStreamAdapter{
		resolver: resolver,
		daemon:   daemonClient,
	}
}

// ResolvePartyTrack resolves a SessionTrackRef into a playable loopback stream URL.
// Priority 1: Direct group_id + pieces_root via Tiers 1-3 (with direct BuildStreamURL fallback).
// Priority 2: RecordingMBID / metadata fallback through the full StreamResolver (opening Tier 4 if needed).
func (a *partyStreamAdapter) ResolvePartyTrack(
	ctx context.Context,
	sessionGroupID string,
	track *pbv1.SessionTrackRef,
) (*daemon.PartyResolvedStream, error) {
	if track == nil {
		return nil, errors.New("party track is nil")
	}

	effGroupID := strings.TrimSpace(track.GetGroupId())
	if effGroupID == "" {
		effGroupID = strings.TrimSpace(sessionGroupID)
	}
	piecesRootHex := ""
	if len(track.GetPiecesRoot()) > 0 {
		piecesRootHex = hex.EncodeToString(track.GetPiecesRoot())
	}

	metaTrack := metadata.TrackMeta{
		RecordingMBID: strings.TrimSpace(track.GetRecordingMbid()),
		Title:         strings.TrimSpace(track.GetTitle()),
		ArtistName:    strings.TrimSpace(track.GetArtist()),
		AlbumTitle:    strings.TrimSpace(track.GetAlbum()),
		DurationMS:    track.GetDurationMs(),
	}

	// Priority 1: Direct group_id + pieces_root in Tiers 1-3.
	if piecesRootHex != "" && effGroupID != "" && a.resolver != nil {
		directTrack := metaTrack
		directTrack.RecordingMBID = fmt.Sprintf("local:track:%s:%s", effGroupID, piecesRootHex)
		includeExt := false
		res, err := a.resolver.Resolve(ctx, directTrack, resolvers.ResolveOptions{
			PreferredGroupIDs: []string{effGroupID},
			IncludeExternal:   &includeExt,
			MaxCandidates:     5,
		})
		if err == nil && res.Best != nil && strings.TrimSpace(res.Best.StreamURL) != "" {
			return candidateToPartyResolvedStream(*res.Best), nil
		}
		if a.daemon != nil {
			if directURL := a.daemon.BuildStreamURL("", effGroupID, piecesRootHex); directURL != "" {
				cand := resolvers.StreamCandidate{
					CandidateID: fmt.Sprintf("pp:%s:%s", effGroupID, piecesRootHex),
					Tier:        resolvers.TierPrivateGroup,
					SourceLabel: "Group",
					GroupID:     effGroupID,
					PiecesRoot:  piecesRootHex,
					Visibility:  "ISOLATED",
					StreamURL:   directURL,
				}
				return candidateToPartyResolvedStream(cand), nil
			}
		}
	}

	// Priority 2: Canonical RecordingMBID / metadata resolution (preferring sessionGroupID).
	if a.resolver == nil {
		return nil, errors.New("stream resolver is not initialized")
	}
	var prefGroups []string
	if effGroupID != "" {
		prefGroups = []string{effGroupID}
	}
	res, err := a.resolver.Resolve(ctx, metaTrack, resolvers.ResolveOptions{
		PreferredGroupIDs: prefGroups,
		MaxCandidates:     10,
	})
	if err != nil {
		return nil, err
	}
	if res.Best == nil {
		if res.Warning != "" {
			return nil, errors.New(res.Warning)
		}
		return nil, errors.New("no playable stream source found for party track")
	}

	best := *res.Best
	if strings.TrimSpace(best.StreamURL) == "" || best.Tier >= resolvers.TierExternal {
		queue := res.Candidates
		if len(queue) == 0 {
			queue = []resolvers.StreamCandidate{best}
		}
		opened, openErr := a.resolver.OpenBestCandidate(ctx, queue, metaTrack, "", 3)
		if openErr != nil {
			return nil, openErr
		}
		best = opened.Candidate
	}
	if strings.TrimSpace(best.StreamURL) == "" {
		return nil, errors.New("resolved candidate missing stream_url")
	}
	return candidateToPartyResolvedStream(best), nil
}

func candidateToPartyResolvedStream(c resolvers.StreamCandidate) *daemon.PartyResolvedStream {
	candMap := map[string]any{
		"candidate_id":      c.CandidateID,
		"tier":              c.Tier,
		"availability_tier": c.AvailabilityTier,
		"source_label":      c.SourceLabel,
		"provider_id":       c.ProviderID,
		"provider_kind":     c.ProviderKind,
		"provider_name":     c.ProviderName,
		"group_id":          c.GroupID,
		"group_name":        c.GroupName,
		"visibility":        c.Visibility,
		"info_hash":         c.InfoHash,
		"info_hash_v2_hex":  c.InfoHashV2Hex,
		"pieces_root":       c.PiecesRoot,
		"stream_url":        c.StreamURL,
		"file_name":         c.FileName,
		"mime_type":         c.MimeType,
		"codec":             c.Codec,
		"bitrate_kbps":      c.BitrateKbps,
		"size_bytes":        c.SizeBytes,
		"seeders":           c.Seeders,
		"leechers":          c.Leechers,
		"active_peers":      c.ActivePeers,
		"complete":          c.Complete,
		"is_local":          c.IsLocal,
		"score":             c.Score,
	}
	if c.ReplayGain != nil {
		candMap["replaygain"] = map[string]any{
			"track_key":     c.ReplayGain.TrackKey,
			"track_gain_db": c.ReplayGain.TrackGainDB,
			"track_peak":    c.ReplayGain.TrackPeak,
			"album_gain_db": c.ReplayGain.AlbumGainDB,
			"album_peak":    c.ReplayGain.AlbumPeak,
		}
	}
	return &daemon.PartyResolvedStream{
		StreamURL:   c.StreamURL,
		Candidate:   candMap,
		Codec:       c.Codec,
		Visibility:  c.Visibility,
		Tier:        c.Tier,
		SourceLabel: c.SourceLabel,
		GroupName:   c.GroupName,
		Seeders:     c.Seeders,
	}
}

// ==========================================
// UI Milestone 9: JSON Request DTOs
// ==========================================

type PartyJoinRequest struct {
	GroupID     string `json:"group_id"`
	DisplayName string `json:"display_name,omitempty"`
}

type PartyPositionRequest struct {
	PositionMS *int64 `json:"position_ms,omitempty"`
}

type PartyTrackInput struct {
	GroupID       string `json:"group_id,omitempty"`
	ManifestID    string `json:"manifest_id,omitempty"`
	PiecesRootHex string `json:"pieces_root_hex,omitempty"`
	PiecesRoot    string `json:"pieces_root,omitempty"`
	Title         string `json:"title,omitempty"`
	Artist        string `json:"artist,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	Album         string `json:"album,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	AddedByUserID string `json:"added_by_user_id,omitempty"`
}

type PartyTrackCommandRequest struct {
	Track      *PartyTrackInput `json:"track,omitempty"`
	PositionMS int64            `json:"position_ms,omitempty"`
	// Flattened fields accepted for ergonomic callers.
	GroupID       string `json:"group_id,omitempty"`
	ManifestID    string `json:"manifest_id,omitempty"`
	PiecesRootHex string `json:"pieces_root_hex,omitempty"`
	PiecesRoot    string `json:"pieces_root,omitempty"`
	Title         string `json:"title,omitempty"`
	Artist        string `json:"artist,omitempty"`
	ArtistName    string `json:"artist_name,omitempty"`
	Album         string `json:"album,omitempty"`
	AlbumTitle    string `json:"album_title,omitempty"`
	DurationMS    int64  `json:"duration_ms,omitempty"`
	RecordingMBID string `json:"recording_mbid,omitempty"`
	AddedByUserID string `json:"added_by_user_id,omitempty"`
}

func (r PartyTrackCommandRequest) resolvedInput() PartyTrackInput {
	in := PartyTrackInput{}
	if r.Track != nil {
		in = *r.Track
	}
	if in.GroupID == "" {
		in.GroupID = r.GroupID
	}
	if in.ManifestID == "" {
		in.ManifestID = r.ManifestID
	}
	if in.PiecesRootHex == "" {
		in.PiecesRootHex = r.PiecesRootHex
	}
	if in.PiecesRoot == "" {
		in.PiecesRoot = r.PiecesRoot
	}
	if in.Title == "" {
		in.Title = r.Title
	}
	if in.Artist == "" {
		in.Artist = r.Artist
	}
	if in.ArtistName == "" {
		in.ArtistName = r.ArtistName
	}
	if in.Album == "" {
		in.Album = r.Album
	}
	if in.AlbumTitle == "" {
		in.AlbumTitle = r.AlbumTitle
	}
	if in.DurationMS == 0 {
		in.DurationMS = r.DurationMS
	}
	if in.RecordingMBID == "" {
		in.RecordingMBID = r.RecordingMBID
	}
	if in.AddedByUserID == "" {
		in.AddedByUserID = r.AddedByUserID
	}
	return in
}

type PartyQueueRemoveRequest struct {
	QueueIndex *int `json:"queue_index,omitempty"`
	Index      *int `json:"index,omitempty"`
}

type PartyQueueReorderRequest struct {
	QueueIndex  *int `json:"queue_index,omitempty"`
	TargetIndex *int `json:"target_index,omitempty"`
	FromIndex   *int `json:"from_index,omitempty"`
	ToIndex     *int `json:"to_index,omitempty"`
}

type PartyReactRequest struct {
	Emoji         string `json:"emoji,omitempty"`
	ReactionEmoji string `json:"reaction_emoji,omitempty"`
	Text          string `json:"text,omitempty"`
	ReactionText  string `json:"reaction_text,omitempty"`
	EmojiOrText   string `json:"emoji_or_text,omitempty"`
}

type PartyTransferHostRequest struct {
	TargetPeerID     string `json:"target_peer_id,omitempty"`
	TargetHostPeerID string `json:"target_host_peer_id,omitempty"`
}

// ==========================================
// UI Milestone 9: Router Command Handlers
// ==========================================

func (r *Router) handlePartyJoin(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyJoinRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.join request: %w", err))
	}
	if strings.TrimSpace(req.GroupID) == "" {
		return EncodeError(errors.New("party.join: group_id is required"))
	}
	state, err := mgr.Join(ctx, req.GroupID, req.DisplayName)
	if err != nil {
		return EncodeError(fmt.Errorf("party.join: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyLeave(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "party.leave"); err != nil {
		return EncodeError(err)
	}
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	res, err := mgr.Leave(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("party.leave: %w", err))
	}
	return EncodeOK(res)
}

func (r *Router) handlePartyStatus(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "party.status"); err != nil {
		return EncodeError(err)
	}
	if mgr == nil {
		return EncodeOK(daemon.PartyStateDTO{
			Active:          false,
			Queue:           []daemon.PartyTrackDTO{},
			Participants:    []daemon.PartyParticipantDTO{},
			RecentReactions: []daemon.PartyReactionDTO{},
		})
	}
	state, err := mgr.Status(ctx)
	if err != nil {
		return EncodeError(fmt.Errorf("party.status: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyPlay(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyPositionRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid party.play request: %w", err))
		}
	}
	cmd := &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PLAY,
	}
	if req.PositionMS != nil {
		if *req.PositionMS < 0 {
			return EncodeError(errors.New("party.play: position_ms must be non-negative"))
		}
		cmd.PositionMs = *req.PositionMS
	}
	state, err := mgr.SendCommand(ctx, cmd)
	if err != nil {
		return EncodeError(fmt.Errorf("party.play: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyPause(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyPositionRequest
	if trimmed := bytes.TrimSpace(reqJSON); len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeError(fmt.Errorf("invalid party.pause request: %w", err))
		}
	}
	cmd := &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_PAUSE,
	}
	if req.PositionMS != nil {
		if *req.PositionMS < 0 {
			return EncodeError(errors.New("party.pause: position_ms must be non-negative"))
		}
		cmd.PositionMs = *req.PositionMS
	}
	state, err := mgr.SendCommand(ctx, cmd)
	if err != nil {
		return EncodeError(fmt.Errorf("party.pause: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartySeek(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyPositionRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.seek request: %w", err))
	}
	if req.PositionMS == nil {
		return EncodeError(errors.New("party.seek: position_ms is required"))
	}
	if *req.PositionMS < 0 {
		return EncodeError(errors.New("party.seek: position_ms must be non-negative"))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:       pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SEEK,
		PositionMs: *req.PositionMS,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.seek: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartySetTrack(
	ctx context.Context,
	mgr *daemon.PartySessionManager,
	client *daemon.Client,
	resolver *resolvers.StreamResolver,
	reqJSON []byte,
) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyTrackCommandRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.setTrack request: %w", err))
	}
	localUserID := ""
	if client != nil {
		localUserID = client.Status().UserID
	}
	trackRef, err := parseSessionTrackRef(req.resolvedInput(), mgr.ActiveGroupID(), localUserID)
	if err != nil {
		return EncodeError(fmt.Errorf("party.setTrack: %w", err))
	}
	enrichSessionTrackPiecesRoot(ctx, resolver, mgr.ActiveGroupID(), trackRef)

	posMS := req.PositionMS
	if posMS < 0 {
		posMS = 0
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:       pbv1.SessionCommandType_SESSION_COMMAND_TYPE_SET_TRACK,
		Track:      trackRef,
		PositionMs: posMS,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.setTrack: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyQueueAdd(
	ctx context.Context,
	mgr *daemon.PartySessionManager,
	client *daemon.Client,
	resolver *resolvers.StreamResolver,
	reqJSON []byte,
) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyTrackCommandRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.queue.add request: %w", err))
	}
	localUserID := ""
	if client != nil {
		localUserID = client.Status().UserID
	}
	trackRef, err := parseSessionTrackRef(req.resolvedInput(), mgr.ActiveGroupID(), localUserID)
	if err != nil {
		return EncodeError(fmt.Errorf("party.queue.add: %w", err))
	}
	enrichSessionTrackPiecesRoot(ctx, resolver, mgr.ActiveGroupID(), trackRef)

	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:  pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_ADD,
		Track: trackRef,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.queue.add: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyQueueRemove(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyQueueRemoveRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.queue.remove request: %w", err))
	}
	idxPtr := req.QueueIndex
	if idxPtr == nil {
		idxPtr = req.Index
	}
	if idxPtr == nil {
		return EncodeError(errors.New("party.queue.remove: queue_index is required"))
	}
	if *idxPtr < 0 {
		return EncodeError(errors.New("party.queue.remove: queue_index must be non-negative"))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:       pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_REMOVE,
		QueueIndex: uint32(*idxPtr),
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.queue.remove: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyQueueReorder(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyQueueReorderRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.queue.reorder request: %w", err))
	}
	fromPtr := req.QueueIndex
	if fromPtr == nil {
		fromPtr = req.FromIndex
	}
	toPtr := req.TargetIndex
	if toPtr == nil {
		toPtr = req.ToIndex
	}
	if fromPtr == nil || toPtr == nil {
		return EncodeError(errors.New("party.queue.reorder: queue_index and target_index are required"))
	}
	if *fromPtr < 0 || *toPtr < 0 {
		return EncodeError(errors.New("party.queue.reorder: queue indices must be non-negative"))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:        pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_REORDER,
		QueueIndex:  uint32(*fromPtr),
		TargetIndex: uint32(*toPtr),
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.queue.reorder: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyQueueNext(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "party.queue.next"); err != nil {
		return EncodeError(err)
	}
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type: pbv1.SessionCommandType_SESSION_COMMAND_TYPE_QUEUE_NEXT,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.queue.next: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyReact(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyReactRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.react request: %w", err))
	}
	rawEmoji := strings.TrimSpace(req.Emoji)
	if rawEmoji == "" {
		rawEmoji = strings.TrimSpace(req.ReactionEmoji)
	}
	rawText := strings.TrimSpace(req.Text)
	if rawText == "" {
		rawText = strings.TrimSpace(req.ReactionText)
	}
	if rawEmoji == "" && rawText == "" && strings.TrimSpace(req.EmojiOrText) != "" {
		rawText = strings.TrimSpace(req.EmojiOrText)
	}

	cleanEmoji, cleanText, err := daemon.SanitizePartyReaction(rawEmoji, rawText)
	if err != nil {
		return EncodeError(fmt.Errorf("party.react: %w", err))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:          pbv1.SessionCommandType_SESSION_COMMAND_TYPE_REACTION,
		ReactionEmoji: cleanEmoji,
		ReactionText:  cleanText,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.react: %w", err))
	}
	return EncodeOK(state)
}

func (r *Router) handlePartyTransferHost(ctx context.Context, mgr *daemon.PartySessionManager, reqJSON []byte) []byte {
	if mgr == nil {
		return EncodeError(errors.New("party session manager is not initialized"))
	}
	var req PartyTransferHostRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeError(fmt.Errorf("invalid party.transferHost request: %w", err))
	}
	target := strings.TrimSpace(req.TargetPeerID)
	if target == "" {
		target = strings.TrimSpace(req.TargetHostPeerID)
	}
	if target == "" {
		return EncodeError(errors.New("party.transferHost: target_peer_id is required"))
	}
	state, err := mgr.SendCommand(ctx, &pbv1.SessionCommand{
		Type:             pbv1.SessionCommandType_SESSION_COMMAND_TYPE_TRANSFER_HOST,
		TargetHostPeerId: target,
	})
	if err != nil {
		return EncodeError(fmt.Errorf("party.transferHost: %w", err))
	}
	return EncodeOK(state)
}

// ==========================================
// Parsing & Enrichment Helpers
// ==========================================

func parseSessionTrackRef(in PartyTrackInput, sessionGroupID, localUserID string) (*pbv1.SessionTrackRef, error) {
	groupID := strings.TrimSpace(in.GroupID)
	manifestID := strings.TrimSpace(in.ManifestID)
	title := strings.TrimSpace(in.Title)
	artist := strings.TrimSpace(in.Artist)
	if artist == "" {
		artist = strings.TrimSpace(in.ArtistName)
	}
	album := strings.TrimSpace(in.Album)
	if album == "" {
		album = strings.TrimSpace(in.AlbumTitle)
	}
	recordingMBID := strings.TrimSpace(in.RecordingMBID)
	addedBy := strings.TrimSpace(in.AddedByUserID)
	if addedBy == "" {
		addedBy = strings.TrimSpace(localUserID)
	}

	var piecesRoot []byte
	rawHex := strings.TrimSpace(in.PiecesRootHex)
	if rawHex == "" {
		rawHex = strings.TrimSpace(in.PiecesRoot)
	}
	if rawHex != "" {
		decoded, err := decodePiecesRootBytes(rawHex)
		if err != nil {
			return nil, fmt.Errorf("invalid pieces_root: %w", err)
		}
		piecesRoot = decoded
	}

	// Extract group_id and pieces_root from synthetic local:track:<group_id>:<pieces_root_hex> IDs.
	if len(piecesRoot) == 0 && strings.HasPrefix(recordingMBID, "local:track:") {
		parts := strings.SplitN(strings.TrimPrefix(recordingMBID, "local:track:"), ":", 2)
		if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
			if decoded, err := hex.DecodeString(parts[1]); err == nil && len(decoded) > 0 {
				piecesRoot = decoded
				if groupID == "" {
					groupID = parts[0]
				}
			}
		}
	}

	if groupID == "" {
		groupID = strings.TrimSpace(sessionGroupID)
	}

	if len(piecesRoot) == 0 && manifestID == "" && title == "" {
		return nil, errors.New("track requires title, manifest_id, or pieces_root")
	}
	durMS := in.DurationMS
	if durMS < 0 {
		durMS = 0
	}
	return &pbv1.SessionTrackRef{
		GroupId:       groupID,
		ManifestId:    manifestID,
		PiecesRoot:    piecesRoot,
		Title:         title,
		Artist:        artist,
		Album:         album,
		DurationMs:    durMS,
		RecordingMbid: recordingMBID,
		AddedByUserId: addedBy,
	}, nil
}

func decodePiecesRootBytes(raw string) ([]byte, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return nil, nil
	}
	if len(trimmed)%2 == 0 {
		if decoded, err := hex.DecodeString(trimmed); err == nil {
			return decoded, nil
		}
	}
	if decoded, err := base64.StdEncoding.DecodeString(trimmed); err == nil {
		return decoded, nil
	}
	if decoded, err := base64.RawStdEncoding.DecodeString(trimmed); err == nil {
		return decoded, nil
	}
	return nil, errors.New("expected hex or base64 encoded bytes")
}

// enrichSessionTrackPiecesRoot performs a quick, non-fatal Tier 1-3 lookup when queueing a catalog
// track without pieces_root so group followers can stream the exact group file directly.
func enrichSessionTrackPiecesRoot(
	ctx context.Context,
	resolver *resolvers.StreamResolver,
	sessionGroupID string,
	ref *pbv1.SessionTrackRef,
) {
	if resolver == nil || ref == nil || len(ref.GetPiecesRoot()) > 0 || strings.TrimSpace(ref.GetTitle()) == "" {
		return
	}
	enrichCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	includeExt := false
	var prefGroups []string
	if gid := strings.TrimSpace(sessionGroupID); gid != "" {
		prefGroups = []string{gid}
	}
	res, err := resolver.Resolve(enrichCtx, metadata.TrackMeta{
		RecordingMBID: ref.GetRecordingMbid(),
		Title:         ref.GetTitle(),
		ArtistName:    ref.GetArtist(),
		AlbumTitle:    ref.GetAlbum(),
		DurationMS:    ref.GetDurationMs(),
	}, resolvers.ResolveOptions{
		PreferredGroupIDs: prefGroups,
		IncludeExternal:   &includeExt,
		MaxCandidates:     3,
	})
	if err != nil || res.Best == nil || strings.TrimSpace(res.Best.PiecesRoot) == "" {
		return
	}
	if decoded, decErr := hex.DecodeString(strings.TrimSpace(res.Best.PiecesRoot)); decErr == nil && len(decoded) > 0 {
		ref.PiecesRoot = decoded
		if strings.TrimSpace(res.Best.GroupID) != "" {
			ref.GroupId = strings.TrimSpace(res.Best.GroupID)
		}
	}
}
