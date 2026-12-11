package app

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/config"
	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 71: cross-device continuity commands.
//
// The daemon owns device identity, the 60 s throttle and 30-day retention. These
// handlers only translate between the bounded CONTINUITY_STATE payload and the
// display-only DTO the QML surface renders. Nothing here can steer another
// device, open a stream, record history or touch the metadata providers.

const (
	continuityDefaultMaxAgeDays = 30
	continuityMaxMaxAgeDays     = 365
	continuityFreshWindowMS     = 5 * 60 * 1000
	continuityPromptMaxAgeMS    = 24 * 60 * 60 * 1000
	continuityMaxQueueItems     = 200
	continuityMaxPositionMS     = 86_400_000
	continuityWindowBefore      = 20
	continuityMaxTextBytes      = 256
	continuityContentIDCacheMax = 64
	continuityListTimeout       = 5 * time.Second
	continuityContinueTimeout   = 8 * time.Second
	continuityPublishTimeout    = 4 * time.Second
	continuityLibraryLookupWait = 2 * time.Second
	continuityContentIDWait     = 1 * time.Second

	continuityResolutionContentID = "content_id"
	continuityResolutionPieces    = "pieces_root"
	continuityResolutionMBID      = "recording_mbid"
	continuityResolutionDisplay   = "display_metadata"
	continuityResolutionNone      = "none"

	continuityStatePlayingNow   = "playing_now"
	continuityStatePlayingStale = "playing_stale"
	continuityStatePaused       = "paused"
	continuityStateRadio        = "radio"
	continuityStateUnknownTrack = "unknown_track"
	continuityStateUnknownTime  = "unknown_time"
	continuityQueueKindContext  = "context"
	continuityQueueKindRadio    = "radio"
	continuityBlockRadio        = "radio"
	continuityBlockNoTrack      = "no_track"
	continuityBlockNoIdentity   = "no_identity"
)

// ---------------------------------------------------------------------------
// DTOs
// ---------------------------------------------------------------------------

type continuityTrackInput struct {
	Title         string `json:"title"`
	ArtistName    string `json:"artist_name"`
	AlbumTitle    string `json:"album_title"`
	RecordingMBID string `json:"recording_mbid"`
	PiecesRoot    string `json:"pieces_root"`
	ContentID     string `json:"content_id"`
	DurationMS    int64  `json:"duration_ms"`
}

type continuityPublishRequest struct {
	Playing       bool                   `json:"playing"`
	PositionMS    int64                  `json:"position_ms"`
	QueueKind     string                 `json:"queue_kind"`
	ContextIndex  int                    `json:"context_index"`
	Current       *continuityTrackInput  `json:"current"`
	ContextTracks []continuityTrackInput `json:"context_tracks"`
}

type continuityPublishResponse struct {
	Published    bool   `json:"published"`
	Throttled    bool   `json:"throttled"`
	Reason       string `json:"reason,omitempty"`
	QueueCount   int    `json:"queue_count"`
	ContextIndex int    `json:"context_index"`
	UpdatedAtMS  int64  `json:"updated_at_ms,omitempty"`
}

type continuityListRequest struct {
	MaxAgeDays uint32 `json:"max_age_days"`
}

type continuityTrackView struct {
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	DurationMS int64  `json:"duration_ms"`
}

type continuityQueueView struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
	Index int    `json:"index"`
}

type continuityDeviceView struct {
	DeviceID          string              `json:"device_id"`
	DeviceName        string              `json:"device_name"`
	IsSelf            bool                `json:"is_self"`
	Playing           bool                `json:"playing"`
	State             string              `json:"state"`
	AgeMS             int64               `json:"age_ms"`
	UpdatedAtMS       int64               `json:"updated_at_ms"`
	Revision          uint64              `json:"revision"`
	Track             continuityTrackView `json:"track"`
	PositionMS        int64               `json:"position_ms"`
	Queue             continuityQueueView `json:"queue"`
	Resolution        string              `json:"resolution"`
	Resumable         bool                `json:"resumable"`
	Searchable        bool                `json:"searchable"`
	ResumeBlockReason string              `json:"resume_block_reason"`
}

type continuityPromptView struct {
	Allowed    bool                 `json:"allowed"`
	Reason     string               `json:"reason,omitempty"`
	DeviceID   string               `json:"device_id,omitempty"`
	DeviceName string               `json:"device_name,omitempty"`
	Track      *continuityTrackView `json:"track,omitempty"`
	PositionMS int64                `json:"position_ms,omitempty"`
	AgeMS      int64                `json:"age_ms,omitempty"`
}

type continuityListResponse struct {
	Supported         bool                   `json:"supported"`
	Probed            bool                   `json:"probed"`
	Connected         bool                   `json:"connected"`
	Enabled           bool                   `json:"enabled"`
	PromptEnabled     bool                   `json:"prompt_enabled"`
	SelfDeviceName    string                 `json:"self_device_name"`
	SelfAmbiguous     bool                   `json:"self_ambiguous"`
	Message           string                 `json:"message"`
	Devices           []continuityDeviceView `json:"devices"`
	Prompt            continuityPromptView   `json:"prompt"`
	NeverAskDeviceIDs []string               `json:"never_ask_device_ids"`
}

type continuityContinueRequest struct {
	DeviceID string `json:"device_id"`
}

type continuitySession struct {
	ContextTracks []library.PlaybackTrack `json:"context_tracks"`
	CurrentIndex  int                     `json:"current_index"`
	PositionMS    int64                   `json:"position_ms"`
	QueueKind     string                  `json:"queue_kind"`
	SkippedCount  int                     `json:"skipped_count"`
	DedupedCount  int                     `json:"deduped_count"`
	TotalCount    int                     `json:"total_count"`
}

type continuityContinueResponse struct {
	DeviceID       string             `json:"device_id"`
	DeviceName     string             `json:"device_name"`
	Resolution     string             `json:"resolution"`
	DeferredSearch bool               `json:"deferred_search"`
	SearchQuery    string             `json:"search_query,omitempty"`
	Notice         string             `json:"notice,omitempty"`
	Session        *continuitySession `json:"session,omitempty"`
}

type continuityResolvedTrack struct {
	TrackKey      string
	Title         string
	Artist        string
	Album         string
	RecordingMBID string
	DurationMS    int64
}

// ---------------------------------------------------------------------------
// Publish
// ---------------------------------------------------------------------------

// handleContinuityPublish builds the bounded state and publishes it. Failures
// are silent by contract: an unreachable or older daemon is a reason scalar on
// an ok envelope, never a user-visible error. The daemon overwrites identity and
// applies the 60 s playing throttle.
func (r *Router) handleContinuityPublish(ctx context.Context, client *daemon.Client, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	response := continuityPublishResponse{}
	if !continuityEnabled(settingsStore) {
		response.Reason = "disabled"
		return EncodeOK(response)
	}
	var req continuityPublishRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid continuity.publish request."))
	}
	state, contextIndex, queueCount := r.buildContinuityState(ctx, client, &req)
	response.ContextIndex = contextIndex
	response.QueueCount = queueCount
	if state == nil {
		response.Reason = "no_track"
		return EncodeOK(response)
	}
	if client == nil || !client.IsConnected() {
		response.Reason = "not_connected"
		return EncodeOK(response)
	}
	if !client.SupportsContinuity() {
		response.Reason = "unsupported"
		return EncodeOK(response)
	}
	callCtx, cancel := context.WithTimeout(ctx, continuityPublishTimeout)
	defer cancel()
	out, err := client.PublishContinuity(callCtx, state)
	if err != nil {
		if feature, unsupported := daemon.IsFeatureUnsupported(err); unsupported && feature != daemon.FeatureContinuity {
			return EncodeErrorCode("daemon_error", errors.New("Could not publish the continuity state."))
		}
		switch {
		case isContinuityUnsupported(err):
			response.Reason = "unsupported"
		case status.Code(err) == codes.InvalidArgument:
			response.Reason = "invalid"
		case errors.Is(err, daemon.ErrNotConnected):
			response.Reason = "not_connected"
		default:
			return EncodeErrorCode("daemon_error", errors.New("Could not publish the continuity state."))
		}
		return EncodeOK(response)
	}
	response.Published = !out.GetThrottled()
	response.Throttled = out.GetThrottled()
	response.UpdatedAtMS = out.GetUpdatedAtMs()
	if out.GetThrottled() {
		response.Reason = "throttled"
	}
	return EncodeOK(response)
}

// buildContinuityState normalizes the client snapshot into a ContinuityStateV1.
// It re-applies every bound the daemon enforces, so a bad caller can never reach
// the daemon with an oversized or malformed state.
func (r *Router) buildContinuityState(ctx context.Context, client *daemon.Client, req *continuityPublishRequest) (*pbv1.ContinuityStateV1, int, int) {
	if req == nil || req.Current == nil {
		return nil, 0, 0
	}
	title := boundContinuityText(req.Current.Title)
	artist := boundContinuityText(req.Current.ArtistName)
	mbid := boundContinuityText(req.Current.RecordingMBID)
	rootHex := normalizePiecesRootHex(req.Current.PiecesRoot)
	if title == "" && artist == "" && mbid == "" && rootHex == "" {
		return nil, 0, 0
	}
	kind := normalizeContinuityQueueKind(req.QueueKind)
	queued := req.ContextTracks
	index := req.ContextIndex
	position := req.PositionMS
	if position < 0 {
		position = 0
	}
	if position > continuityMaxPositionMS {
		position = continuityMaxPositionMS
	}
	if kind == continuityQueueKindRadio {
		queued = nil
		index = 0
		position = 0
	}
	if len(queued) > continuityMaxQueueItems {
		start := index - continuityWindowBefore
		if start < 0 {
			start = 0
		}
		if start > len(queued)-continuityMaxQueueItems {
			start = len(queued) - continuityMaxQueueItems
		}
		end := start + continuityMaxQueueItems
		if end > len(queued) {
			end = len(queued)
		}
		index -= start
		queued = queued[start:end]
	}
	if len(queued) == 0 {
		index = 0
	} else {
		if index < 0 {
			index = 0
		}
		if index >= len(queued) {
			index = len(queued) - 1
		}
	}
	state := &pbv1.ContinuityStateV1{
		Playing:       req.Playing,
		PositionMs:    position,
		ContentId:     normalizeContinuityContentID(req.Current.ContentID),
		RecordingMbid: mbid,
		Title:         title,
		Artist:        artist,
		QueueKind:     kind,
		ContextIndex:  uint32(index),
		ContextCount:  uint32(len(queued)),
	}
	if rootHex != "" {
		if raw, err := hex.DecodeString(rootHex); err == nil && len(raw) == 32 {
			state.PiecesRoot = raw
		}
	}
	if state.ContentId == "" && rootHex != "" && client != nil && client.IsConnected() && client.SupportsLibrary() {
		state.ContentId = r.continuityContentIDForRoot(ctx, client, rootHex)
	}
	for _, item := range queued {
		state.Queue = append(state.Queue, &pbv1.ContinuityQueueItem{
			ContentId:     normalizeContinuityContentID(item.ContentID),
			Title:         boundContinuityText(item.Title),
			Artist:        boundContinuityText(item.ArtistName),
			Album:         boundContinuityText(item.AlbumTitle),
			RecordingMbid: boundContinuityText(item.RecordingMBID),
			DurationMs:    clampContinuityDuration(item.DurationMS),
		})
	}
	return state, index, len(queued)
}

// continuityContentIDForRoot resolves a pieces_root to the daemon's canonical
// content id with a bounded cache. It is best-effort: a miss, an older daemon or
// a timeout simply leaves content_id empty and the state keeps recording_mbid.
func (r *Router) continuityContentIDForRoot(parent context.Context, client *daemon.Client, rootHex string) string {
	if r == nil || client == nil || rootHex == "" {
		return ""
	}
	r.continuityMu.Lock()
	cached := r.continuityByRoot[rootHex]
	r.continuityMu.Unlock()
	if cached != "" {
		return cached
	}
	raw, err := hex.DecodeString(rootHex)
	if err != nil || len(raw) != 32 {
		return ""
	}
	callCtx, cancel := context.WithTimeout(parent, continuityContentIDWait)
	defer cancel()
	resp, err := client.ResolveLibraryPath(callCtx, &pbv1.LibraryKey{PiecesRoot: raw})
	if err != nil || resp == nil || !resp.GetFound() {
		return ""
	}
	id := strings.TrimSpace(resp.GetItem().GetContentId())
	if !validContinuityContentID(id) {
		return ""
	}
	r.continuityMu.Lock()
	if r.continuityByRoot == nil {
		r.continuityByRoot = make(map[string]string)
	}
	for len(r.continuityByRoot) >= continuityContentIDCacheMax {
		for key := range r.continuityByRoot {
			delete(r.continuityByRoot, key)
			break
		}
	}
	r.continuityByRoot[rootHex] = id
	r.continuityMu.Unlock()
	return id
}

// ---------------------------------------------------------------------------
// List
// ---------------------------------------------------------------------------

// handleContinuityList returns the display-only device list plus the launch
// prompt decision. It never returns an empty list for a daemon that predates
// M37.1: that case is {supported:false, message:…} on an ok envelope.
func (r *Router) handleContinuityList(ctx context.Context, client *daemon.Client, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	var req continuityListRequest
	trimmed := bytes.TrimSpace(reqJSON)
	if len(trimmed) > 0 {
		if err := json.Unmarshal(trimmed, &req); err != nil {
			return EncodeErrorCode("invalid_argument", errors.New("Invalid continuity.list request."))
		}
	}
	settings := continuitySettings(settingsStore)
	maxAgeDays := req.MaxAgeDays
	if maxAgeDays == 0 {
		maxAgeDays = continuityDefaultMaxAgeDays
	}
	if maxAgeDays > continuityMaxMaxAgeDays {
		maxAgeDays = continuityMaxMaxAgeDays
	}
	response := continuityListResponse{
		Enabled:           settings.Enabled,
		PromptEnabled:     settings.PromptOnLaunch,
		Devices:           []continuityDeviceView{},
		NeverAskDeviceIDs: append([]string{}, settings.NeverAskDeviceIDs...),
		Prompt:            continuityPromptView{},
	}
	if response.NeverAskDeviceIDs == nil {
		response.NeverAskDeviceIDs = []string{}
	}
	if client == nil {
		response.Message = continuityConnectMessage
		return EncodeOK(response)
	}
	state := client.Status()
	response.Connected = state.Connected
	response.SelfDeviceName = strings.TrimSpace(state.DeviceName)
	capabilities := client.Capabilities()
	response.Probed = capabilities.Probed
	response.Supported = capabilities.Supports(daemon.FeatureContinuity)
	if !response.Connected {
		response.Message = continuityConnectMessage
		response.Prompt = continuityPromptView{Reason: "disconnected"}
		return EncodeOK(response)
	}
	if !response.Supported {
		response.Message = daemon.FeatureMessageForVersion(daemon.FeatureContinuity, state.Version)
		response.Prompt = continuityPromptView{Reason: "unsupported"}
		return EncodeOK(response)
	}
	if !settings.Enabled {
		response.Prompt = continuityPromptView{Reason: "disabled"}
		return EncodeOK(response)
	}
	callCtx, cancel := context.WithTimeout(ctx, continuityListTimeout)
	defer cancel()
	states, err := client.GetContinuity(callCtx, maxAgeDays)
	if err != nil {
		return encodeContinuityCommandError(err, "list")
	}
	now := time.Now().UTC()
	devices, ambiguous := buildContinuityDeviceViews(states, now, response.SelfDeviceName)
	response.Devices = devices
	response.SelfAmbiguous = ambiguous
	response.Prompt = buildContinuityPrompt(settings, devices, response.SelfDeviceName)
	return EncodeOK(response)
}

// buildContinuityDeviceViews dedupes by device id (defensive; the daemon
// returns the latest per device), classifies each row, marks this device when
// exactly one row matches its name, and sorts other devices first.
func buildContinuityDeviceViews(states []*pbv1.ContinuityStateV1, now time.Time, selfName string) ([]continuityDeviceView, bool) {
	latest := make(map[string]*pbv1.ContinuityStateV1, len(states))
	for _, state := range states {
		if state == nil {
			continue
		}
		id := strings.TrimSpace(state.GetDeviceId())
		if id == "" {
			continue
		}
		current := latest[id]
		if current == nil || continuityNewer(state, current) {
			latest[id] = state
		}
	}
	ordered := make([]*pbv1.ContinuityStateV1, 0, len(latest))
	for _, state := range latest {
		ordered = append(ordered, state)
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].GetUpdatedAtMs() != ordered[j].GetUpdatedAtMs() {
			return ordered[i].GetUpdatedAtMs() > ordered[j].GetUpdatedAtMs()
		}
		return ordered[i].GetDeviceId() < ordered[j].GetDeviceId()
	})

	matches := 0
	for _, state := range ordered {
		if continuityNameMatchesSelf(state.GetDeviceName(), selfName) {
			matches++
		}
	}
	ambiguous := matches > 1

	devices := make([]continuityDeviceView, 0, len(ordered))
	for _, state := range ordered {
		view := newContinuityDeviceView(state, now)
		view.IsSelf = matches == 1 && continuityNameMatchesSelf(state.GetDeviceName(), selfName)
		devices = append(devices, view)
	}
	sort.SliceStable(devices, func(i, j int) bool {
		if devices[i].IsSelf != devices[j].IsSelf {
			return !devices[i].IsSelf
		}
		if devices[i].UpdatedAtMS != devices[j].UpdatedAtMS {
			return devices[i].UpdatedAtMS > devices[j].UpdatedAtMS
		}
		return devices[i].DeviceID < devices[j].DeviceID
	})
	return devices, ambiguous
}

func newContinuityDeviceView(state *pbv1.ContinuityStateV1, now time.Time) continuityDeviceView {
	title := strings.TrimSpace(state.GetTitle())
	artist := strings.TrimSpace(state.GetArtist())
	mbid := strings.TrimSpace(state.GetRecordingMbid())
	contentID := strings.TrimSpace(state.GetContentId())
	rootHex := hex.EncodeToString(state.GetPiecesRoot())
	if len(state.GetPiecesRoot()) != 32 {
		rootHex = ""
	}
	kind := normalizeContinuityQueueKind(state.GetQueueKind())
	updatedAt := state.GetUpdatedAtMs()
	age := int64(0)
	if updatedAt > 0 {
		age = now.UnixMilli() - updatedAt
		if age < 0 {
			age = 0
		}
	}
	resolution := continuityResolution(contentID, rootHex, mbid, title)
	resumable := kind != continuityQueueKindRadio && resolution != continuityResolutionNone && resolution != continuityResolutionDisplay
	searchable := resolution == continuityResolutionDisplay
	blockReason := ""
	if !resumable {
		switch {
		case kind == continuityQueueKindRadio:
			blockReason = continuityBlockRadio
		case resolution == continuityResolutionNone:
			blockReason = continuityBlockNoTrack
		default:
			blockReason = continuityBlockNoIdentity
		}
	}
	position := state.GetPositionMs()
	if position < 0 {
		position = 0
	}
	if position > continuityMaxPositionMS {
		position = continuityMaxPositionMS
	}
	queueIndex := int(state.GetContextIndex())
	queueCount := int(state.GetContextCount())
	if queueCount == 0 {
		queueCount = len(state.GetQueue())
	}
	if queueCount < 0 {
		queueCount = 0
	}
	if queueIndex < 0 {
		queueIndex = 0
	}
	if queueCount > 0 && queueIndex >= queueCount {
		queueIndex = queueCount - 1
	}
	view := continuityDeviceView{
		DeviceID:    strings.TrimSpace(state.GetDeviceId()),
		DeviceName:  strings.TrimSpace(state.GetDeviceName()),
		Playing:     state.GetPlaying(),
		AgeMS:       age,
		UpdatedAtMS: updatedAt,
		Revision:    state.GetRevision(),
		Track: continuityTrackView{
			Title:  title,
			Artist: artist,
		},
		PositionMS:        position,
		Queue:             continuityQueueView{Kind: kind, Count: queueCount, Index: queueIndex},
		Resolution:        resolution,
		Resumable:         resumable,
		Searchable:        searchable,
		ResumeBlockReason: blockReason,
	}
	switch {
	case kind == continuityQueueKindRadio:
		view.State = continuityStateRadio
	case resolution == continuityResolutionNone:
		view.State = continuityStateUnknownTrack
	case updatedAt <= 0:
		view.State = continuityStateUnknownTime
	case state.GetPlaying() && age < continuityFreshWindowMS:
		view.State = continuityStatePlayingNow
	case state.GetPlaying():
		view.State = continuityStatePlayingStale
	default:
		view.State = continuityStatePaused
	}
	view.Track.DurationMS = continuityQueueDuration(state)
	return view
}

// continuityQueueDuration returns the sender's current track duration, which the
// state message does not carry directly; it is the queue entry at context_index
// when that entry identifies the same track.
func continuityQueueDuration(state *pbv1.ContinuityStateV1) int64 {
	index := int(state.GetContextIndex())
	queue := state.GetQueue()
	if index < 0 || index >= len(queue) || queue[index] == nil {
		return 0
	}
	item := queue[index]
	if !strings.EqualFold(strings.TrimSpace(item.GetTitle()), strings.TrimSpace(state.GetTitle())) {
		itemMBID := strings.TrimSpace(item.GetRecordingMbid())
		stateMBID := strings.TrimSpace(state.GetRecordingMbid())
		if itemMBID == "" || stateMBID == "" || !strings.EqualFold(itemMBID, stateMBID) {
			return 0
		}
	}
	return clampContinuityDuration(item.GetDurationMs())
}

// buildContinuityPrompt decides whether the launch banner may offer a device.
// It only ever suppresses: the sheet still lists every state up to 30 days.
func buildContinuityPrompt(settings config.ContinuitySettings, devices []continuityDeviceView, selfName string) continuityPromptView {
	if !settings.Enabled || !settings.PromptOnLaunch {
		return continuityPromptView{Reason: "disabled"}
	}
	never := make(map[string]bool, len(settings.NeverAskDeviceIDs))
	for _, id := range settings.NeverAskDeviceIDs {
		never[id] = true
	}
	var newest *continuityDeviceView
	for i := range devices {
		device := &devices[i]
		if device.IsSelf {
			continue
		}
		if newest == nil {
			newest = device
		}
		if !device.Resumable || never[device.DeviceID] ||
			continuityNameMatchesSelf(device.DeviceName, selfName) ||
			device.UpdatedAtMS <= 0 || device.AgeMS > continuityPromptMaxAgeMS {
			continue
		}
		track := device.Track
		return continuityPromptView{
			Allowed:    true,
			DeviceID:   device.DeviceID,
			DeviceName: device.DeviceName,
			Track:      &track,
			PositionMS: device.PositionMS,
			AgeMS:      device.AgeMS,
		}
	}
	if newest == nil {
		return continuityPromptView{Reason: "no_candidate"}
	}
	switch {
	case continuityNameMatchesSelf(newest.DeviceName, selfName):
		return continuityPromptView{Reason: "self"}
	case never[newest.DeviceID]:
		return continuityPromptView{Reason: "never_ask"}
	case newest.AgeMS > continuityPromptMaxAgeMS:
		return continuityPromptView{Reason: "stale"}
	case newest.UpdatedAtMS <= 0:
		return continuityPromptView{Reason: "stale"}
	case newest.Queue.Kind == continuityQueueKindRadio:
		return continuityPromptView{Reason: "radio"}
	case !newest.Resumable:
		return continuityPromptView{Reason: "unresolvable"}
	}
	return continuityPromptView{Reason: "no_candidate"}
}

// ---------------------------------------------------------------------------
// Continue
// ---------------------------------------------------------------------------

// handleContinuityContinue resolves the selected device's state into a paused
// session. It performs no network search, opens no stream and never contacts the
// other device beyond reading the latest state.
func (r *Router) handleContinuityContinue(ctx context.Context, client *daemon.Client, settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if !continuityEnabled(settingsStore) {
		return EncodeErrorCode("disabled", errors.New("Cross-device continuity is off in Settings."))
	}
	var req continuityContinueRequest
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid continuity.continue request."))
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" {
		return EncodeErrorCode("invalid_argument", errors.New("device_id is required."))
	}
	if client == nil || !client.IsConnected() {
		return EncodeErrorCode("not_connected", errors.New(continuityConnectMessage))
	}
	if !client.SupportsContinuity() {
		return EncodeErrorCode("unsupported", errors.New(daemon.FeatureMessageForVersion(daemon.FeatureContinuity, client.Status().Version)))
	}
	callCtx, cancel := context.WithTimeout(ctx, continuityContinueTimeout)
	defer cancel()
	states, err := client.GetContinuity(callCtx, continuityDefaultMaxAgeDays)
	if err != nil {
		return encodeContinuityCommandError(err, "continue")
	}
	var state *pbv1.ContinuityStateV1
	for _, candidate := range states {
		if candidate == nil {
			continue
		}
		if strings.TrimSpace(candidate.GetDeviceId()) == deviceID {
			if state == nil || continuityNewer(candidate, state) {
				state = candidate
			}
		}
	}
	if state == nil {
		return EncodeErrorCode("not_found", errors.New("That device's playback is no longer available."))
	}
	resolved, resolution, err := resolveContinuityCurrent(callCtx, client, state)
	if err != nil {
		return encodeContinuityCommandError(err, "continue")
	}
	response := continuityContinueResponse{
		DeviceID:   strings.TrimSpace(state.GetDeviceId()),
		DeviceName: strings.TrimSpace(state.GetDeviceName()),
		Resolution: resolution,
	}
	switch resolution {
	case continuityResolutionNone:
		response.Notice = "This device did not share any track details."
		return EncodeOK(response)
	case continuityResolutionDisplay:
		query := strings.TrimSpace(strings.Join([]string{resolved.Title, resolved.Artist}, " "))
		response.DeferredSearch = true
		response.SearchQuery = strings.TrimSpace(query)
		response.Notice = "Track identity was not shared; search by title and artist instead."
		return EncodeOK(response)
	}
	if strings.TrimSpace(state.GetQueueKind()) == continuityQueueKindRadio {
		return EncodeErrorCode("not_found", errors.New("Live radio can't be continued."))
	}
	session := buildContinuitySession(state, resolved)
	response.Session = session
	return EncodeOK(response)
}

// resolveContinuityCurrent applies the ordered fallback content_id ->
// pieces_root -> recording_mbid -> display metadata, with at most two local
// library lookups and abs_path deliberately discarded.
func resolveContinuityCurrent(ctx context.Context, client *daemon.Client, state *pbv1.ContinuityStateV1) (continuityResolvedTrack, string, error) {
	track := continuityResolvedTrack{
		Title:         strings.TrimSpace(state.GetTitle()),
		Artist:        strings.TrimSpace(state.GetArtist()),
		RecordingMBID: strings.TrimSpace(state.GetRecordingMbid()),
	}
	track.TrackKey = library.CanonicalTrackKey(track.RecordingMBID, track.Artist, track.Title)
	if client != nil && client.SupportsLibrary() {
		if contentID := strings.TrimSpace(state.GetContentId()); contentID != "" {
			if item, ok := continuityResolveLibraryItem(ctx, client, &pbv1.LibraryKey{ContentId: contentID}); ok {
				return mergeContinuityItem(track, state, item), continuityResolutionContentID, nil
			}
		}
		if len(state.GetPiecesRoot()) == 32 {
			key := &pbv1.LibraryKey{PiecesRoot: append([]byte(nil), state.GetPiecesRoot()...)}
			if item, ok := continuityResolveLibraryItem(ctx, client, key); ok {
				return mergeContinuityItem(track, state, item), continuityResolutionPieces, nil
			}
		}
	}
	if track.RecordingMBID != "" && track.Title != "" {
		return track, continuityResolutionMBID, nil
	}
	if track.Title != "" {
		return track, continuityResolutionDisplay, nil
	}
	return continuityResolvedTrack{}, continuityResolutionNone, nil
}

func continuityResolveLibraryItem(ctx context.Context, client *daemon.Client, key *pbv1.LibraryKey) (*pbv1.LibraryItemInfo, bool) {
	lookupCtx, cancel := context.WithTimeout(ctx, continuityLibraryLookupWait)
	defer cancel()
	resp, err := client.ResolveLibraryPath(lookupCtx, key)
	if err != nil || resp == nil || !resp.GetFound() {
		return nil, false
	}
	item := resp.GetItem()
	if item == nil || strings.TrimSpace(item.GetTitle()) == "" {
		return nil, false
	}
	return item, true
}

func mergeContinuityItem(track continuityResolvedTrack, state *pbv1.ContinuityStateV1, item *pbv1.LibraryItemInfo) continuityResolvedTrack {
	if title := strings.TrimSpace(item.GetTitle()); title != "" {
		track.Title = title
	}
	if artist := strings.TrimSpace(item.GetArtist()); artist != "" {
		track.Artist = artist
	}
	if album := strings.TrimSpace(item.GetAlbum()); album != "" {
		track.Album = album
	}
	if state != nil && track.DurationMS == 0 {
		track.DurationMS = continuityQueueDuration(state)
	}
	track.TrackKey = library.CanonicalTrackKey(track.RecordingMBID, track.Artist, track.Title)
	return track
}

// buildContinuitySession maps the state queue into the M56 nine-key track maps,
// deduping by identity, skipping unresolvable entries and keeping the resolved
// current track present. Counts describe the restored session, not the payload.
func buildContinuitySession(state *pbv1.ContinuityStateV1, current continuityResolvedTrack) *continuitySession {
	session := &continuitySession{QueueKind: continuityQueueKindContext}
	seen := make(map[string]bool, len(state.GetQueue()))
	for _, item := range state.GetQueue() {
		if item == nil {
			session.SkippedCount++
			continue
		}
		title := strings.TrimSpace(item.GetTitle())
		if title == "" {
			session.SkippedCount++
			continue
		}
		mbid := strings.TrimSpace(item.GetRecordingMbid())
		artist := strings.TrimSpace(item.GetArtist())
		key := library.CanonicalTrackKey(mbid, artist, title)
		if seen[key] {
			session.DedupedCount++
			continue
		}
		track, ok := library.NormalizePlaybackTrack(map[string]any{
			"track_key":      key,
			"recording_mbid": mbid,
			"title":          title,
			"artist_name":    artist,
			"album_title":    strings.TrimSpace(item.GetAlbum()),
			"duration_ms":    item.GetDurationMs(),
		})
		if !ok {
			session.SkippedCount++
			continue
		}
		seen[key] = true
		session.ContextTracks = append(session.ContextTracks, track)
	}
	index := -1
	for i, track := range session.ContextTracks {
		if continuityTrackMatches(track, current) {
			index = i
			break
		}
	}
	if index < 0 {
		track, ok := library.NormalizePlaybackTrack(map[string]any{
			"track_key":      current.TrackKey,
			"recording_mbid": current.RecordingMBID,
			"title":          current.Title,
			"artist_name":    current.Artist,
			"album_title":    current.Album,
			"duration_ms":    current.DurationMS,
		})
		if ok {
			position := int(state.GetContextIndex())
			if position < 0 {
				position = 0
			}
			if position > len(session.ContextTracks) {
				position = len(session.ContextTracks)
			}
			next := make([]library.PlaybackTrack, 0, len(session.ContextTracks)+1)
			next = append(next, session.ContextTracks[:position]...)
			next = append(next, track)
			next = append(next, session.ContextTracks[position:]...)
			session.ContextTracks = next
			index = position
		}
	}
	if index < 0 {
		return session
	}
	session.CurrentIndex = index
	session.TotalCount = len(session.ContextTracks)
	position := state.GetPositionMs()
	if position < 0 {
		position = 0
	}
	if position > continuityMaxPositionMS {
		position = continuityMaxPositionMS
	}
	if current.DurationMS > 0 && position > current.DurationMS {
		position = current.DurationMS
	}
	if duration, ok := session.ContextTracks[index]["duration_ms"].(int64); ok && duration > 0 && position > duration {
		position = duration
	}
	session.PositionMS = position
	return session
}

func continuityTrackMatches(track library.PlaybackTrack, current continuityResolvedTrack) bool {
	trackMBID := strings.ToLower(strings.TrimSpace(playbackTrackString(track, "recording_mbid")))
	currentMBID := strings.ToLower(strings.TrimSpace(current.RecordingMBID))
	if trackMBID != "" && currentMBID != "" {
		return trackMBID == currentMBID
	}
	artist := strings.ToLower(strings.TrimSpace(playbackTrackString(track, "artist_name")))
	title := strings.ToLower(strings.TrimSpace(playbackTrackString(track, "title")))
	return artist == strings.ToLower(strings.TrimSpace(current.Artist)) &&
		title == strings.ToLower(strings.TrimSpace(current.Title))
}

func playbackTrackString(track library.PlaybackTrack, key string) string {
	value, ok := track[key]
	if !ok {
		return ""
	}
	text, _ := value.(string)
	return text
}

// ---------------------------------------------------------------------------
// Never ask
// ---------------------------------------------------------------------------

// handleContinuitySetNeverAsk persists the per-device prompt suppression. It is
// the only writer of the list, so it can never be reconstructed from UI state.
func (r *Router) handleContinuitySetNeverAsk(settingsStore *config.SettingsStore, reqJSON []byte) []byte {
	if settingsStore == nil {
		return EncodeError(errors.New("settings store is not initialized"))
	}
	var req struct {
		DeviceID string `json:"device_id"`
		Never    *bool  `json:"never"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(reqJSON), &req); err != nil {
		return EncodeErrorCode("invalid_argument", errors.New("Invalid continuity.setNeverAsk request."))
	}
	deviceID := strings.TrimSpace(req.DeviceID)
	if deviceID == "" || len(deviceID) > config.ContinuityMaxNeverAskIDLen {
		return EncodeErrorCode("invalid_argument", errors.New("device_id is required."))
	}
	never := true
	if req.Never != nil {
		never = *req.Never
	}
	updated, err := settingsStore.Mutate(func(settings *config.Settings) error {
		next := make([]string, 0, len(settings.Continuity.NeverAskDeviceIDs)+1)
		for _, id := range settings.Continuity.NeverAskDeviceIDs {
			if id == deviceID {
				continue
			}
			next = append(next, id)
		}
		if never {
			next = append(next, deviceID)
		}
		settings.Continuity.NeverAskDeviceIDs = config.NormalizeContinuityNeverAsk(next)
		return nil
	})
	if err != nil {
		return EncodeErrorCode("daemon_error", errors.New("Could not save the device preference."))
	}
	ids := updated.Continuity.NeverAskDeviceIDs
	if ids == nil {
		ids = []string{}
	}
	return EncodeOK(map[string]any{"never_ask_device_ids": ids})
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

const continuityConnectMessage = "Connect to PeerPolis Core to see your devices."

func continuitySettings(store *config.SettingsStore) config.ContinuitySettings {
	if store == nil {
		return config.ContinuitySettings{Enabled: true, PromptOnLaunch: true, NeverAskDeviceIDs: []string{}}
	}
	return store.Get().Continuity
}

func continuityEnabled(store *config.SettingsStore) bool {
	return continuitySettings(store).Enabled
}

// isContinuityUnsupported reports the capability gap in either its typed form
// (the probe already marked the feature missing) or its wire form (the daemon
// answered Unimplemented).
func isContinuityUnsupported(err error) bool {
	if err == nil {
		return false
	}
	if feature, ok := daemon.IsFeatureUnsupported(err); ok {
		return feature == daemon.FeatureContinuity
	}
	return status.Code(err) == codes.Unimplemented
}

func encodeContinuityCommandError(err error, action string) []byte {
	if err == nil {
		return EncodeErrorCode("daemon_error", errors.New("Could not read your devices."))
	}
	if isContinuityUnsupported(err) {
		return EncodeErrorCode("unsupported", errors.New(daemon.FeatureDisabledMessage(daemon.FeatureContinuity)))
	}
	if errors.Is(err, daemon.ErrNotConnected) {
		return EncodeErrorCode("not_connected", errors.New(continuityConnectMessage))
	}
	if status.Code(err) == codes.DeadlineExceeded {
		return EncodeErrorCode("daemon_error", errors.New("The daemon did not answer in time."))
	}
	if action == "continue" {
		return EncodeErrorCode("daemon_error", errors.New("Could not load that device's playback."))
	}
	return EncodeErrorCode("daemon_error", errors.New("Could not load your devices."))
}

func continuityResolution(contentID, rootHex, mbid, title string) string {
	switch {
	case strings.TrimSpace(contentID) != "":
		return continuityResolutionContentID
	case rootHex != "":
		return continuityResolutionPieces
	case strings.TrimSpace(mbid) != "" && strings.TrimSpace(title) != "":
		return continuityResolutionMBID
	case strings.TrimSpace(title) != "":
		return continuityResolutionDisplay
	default:
		return continuityResolutionNone
	}
}

func continuityNewer(a, b *pbv1.ContinuityStateV1) bool {
	if a.GetUpdatedAtMs() != b.GetUpdatedAtMs() {
		return a.GetUpdatedAtMs() > b.GetUpdatedAtMs()
	}
	return a.GetRevision() > b.GetRevision()
}

func continuityNameMatchesSelf(name, selfName string) bool {
	name = strings.TrimSpace(name)
	selfName = strings.TrimSpace(selfName)
	return name != "" && selfName != "" && strings.EqualFold(name, selfName)
}

func normalizeContinuityQueueKind(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case continuityQueueKindRadio, "restored_radio":
		return continuityQueueKindRadio
	default:
		return continuityQueueKindContext
	}
}

func normalizePiecesRootHex(raw string) string {
	value := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "sha256:"))
	if len(value) != 64 {
		return ""
	}
	if _, err := hex.DecodeString(value); err != nil {
		return ""
	}
	return value
}

func normalizeContinuityContentID(raw string) string {
	value := strings.TrimSpace(raw)
	if !validContinuityContentID(value) {
		return ""
	}
	return value
}

func validContinuityContentID(value string) bool {
	if !strings.HasPrefix(value, "sha256:") {
		return false
	}
	raw := strings.TrimPrefix(value, "sha256:")
	if len(raw) != 64 {
		return false
	}
	_, err := hex.DecodeString(raw)
	return err == nil
}

// boundContinuityText trims control characters and bounds the value to the
// daemon's 256-byte display limit (the same bound ValidateContinuityState
// enforces), so Go never sends a state the daemon would reject.
func boundContinuityText(raw string) string {
	trimmed := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == 0 || r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, raw))
	if len(trimmed) <= continuityMaxTextBytes {
		return trimmed
	}
	cut := trimmed[:continuityMaxTextBytes]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return strings.TrimSpace(cut)
}

func clampContinuityDuration(value int64) int64 {
	if value < 0 {
		return 0
	}
	if value > continuityMaxPositionMS {
		return continuityMaxPositionMS
	}
	return value
}
