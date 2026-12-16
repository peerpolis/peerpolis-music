package resolvers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// doJSONRaw performs a JSON (or empty-body) request and returns the HTTP status and body.
// Returned errors are categories only: they never contain the URL, token, headers, or body.
func (h *debridHTTP) doJSONRaw(ctx context.Context, method, path string, body any) (int, []byte, error) {
	started := time.Now()
	status, data, err := h.doJSONOnce(ctx, method, path, body)
	if h.metrics != nil {
		h.metrics.RecordAPI(h.providerID, time.Since(started), err)
	}
	return status, data, err
}

func (h *debridHTTP) doJSONOnce(ctx context.Context, method, path string, body any) (int, []byte, error) {
	if err := h.limiter.wait(ctx); err != nil {
		return 0, nil, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return 0, nil, ErrDebridUnavailable
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+path, reader)
	if err != nil {
		return 0, nil, ErrDebridUnavailable
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", h.agent)
	if h.token != "" {
		req.Header.Set("Authorization", "Bearer "+h.token)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := h.client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return 0, nil, ctx.Err()
		}
		return 0, nil, ErrDebridUnavailable
	}
	defer func() { _ = resp.Body.Close() }()
	data, readErr := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return resp.StatusCode, nil, ErrDebridAuth
	case resp.StatusCode == http.StatusTooManyRequests:
		after := int64(0)
		if raw := strings.TrimSpace(resp.Header.Get("Retry-After")); raw != "" {
			if secs, convErr := strconv.ParseInt(raw, 10, 64); convErr == nil && secs > 0 {
				after = secs
			}
		}
		return resp.StatusCode, nil, &DebridRateLimitError{RetryAfter: after, Err: ErrDebridRateLimited}
	case resp.StatusCode == http.StatusNotFound:
		return resp.StatusCode, data, ErrDebridCloudNotFound
	case resp.StatusCode >= 500:
		return resp.StatusCode, nil, ErrDebridUnavailable
	case resp.StatusCode == http.StatusBadRequest || resp.StatusCode == http.StatusUnprocessableEntity:
		return resp.StatusCode, data, &DebridRejectedError{Reason: "request_rejected"}
	}
	if readErr != nil {
		return resp.StatusCode, nil, ErrDebridUnavailable
	}
	return resp.StatusCode, data, nil
}

func (h *debridHTTP) doJSON(ctx context.Context, method, path string, body any, out any) error {
	status, data, err := h.doJSONRaw(ctx, method, path, body)
	if err != nil {
		return err
	}
	if status < 200 || status >= 300 {
		return ErrDebridUnavailable
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return ErrDebridUnavailable
	}
	return nil
}

// ---------------------------------------------------------------------------
// Real-Debrid cloud methods
// ---------------------------------------------------------------------------

type rdCloudFile struct {
	ID       int32  `json:"id"`
	Path     string `json:"path"`
	Bytes    uint64 `json:"bytes"`
	Selected int    `json:"selected"`
}

var _ DebridCloudFileSelector = (*realDebridProvider)(nil)

type rdCloudInfo struct {
	ID       string        `json:"id"`
	Hash     string        `json:"hash"`
	Status   string        `json:"status"`
	Progress float64       `json:"progress"`
	Speed    int64         `json:"speed"`
	Seeders  int           `json:"seeders"`
	Files    []rdCloudFile `json:"files"`
	Links    []string      `json:"links"`
}

func (p *realDebridProvider) SupportsCloudCache() bool { return true }

func (p *realDebridProvider) SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" {
		return CloudTorrentStatus{}, &DebridRejectedError{Reason: "missing_magnet"}
	}
	data, err := p.http.do(ctx, http.MethodPost, "/torrents/addMagnet", url.Values{"magnet": {magnet}})
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	var added struct {
		ID string `json:"id"`
	}
	if err := decodeJSON(data, &added); err != nil || strings.TrimSpace(added.ID) == "" {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	return CloudTorrentStatus{
		ProviderID: p.ID(), TorrentID: added.ID, InfoHash: req.InfoHashV1,
		Phase: CloudPhaseQueued, Files: req.AudioFiles,
	}, nil
}

func (p *realDebridProvider) GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return CloudTorrentStatus{}, ErrDebridCloudNotFound
	}
	info, err := p.rdCloudInfo(ctx, ref.TorrentID)
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	providerFiles := providerEntriesFromRD(info.Files)
	if strings.EqualFold(info.Status, "waiting_files_selection") && len(ref.AudioFiles) > 0 {
		ids, selErr := rdSelectionIDs(info.Files, ref.AudioFiles)
		if selErr != nil {
			return CloudTorrentStatus{}, selErr
		}
		if err := p.postRDSelectFiles(ctx, ref.TorrentID, ids); err != nil {
			return CloudTorrentStatus{}, err
		}
		// Re-read once: an instant-cached torrent transitions straight to "downloaded".
		if refreshed, rerr := p.rdCloudInfo(ctx, ref.TorrentID); rerr == nil {
			info = refreshed
			providerFiles = providerEntriesFromRD(info.Files)
		}
	}
	phase := CloudPhaseQueued
	switch strings.ToLower(strings.TrimSpace(info.Status)) {
	case "downloading":
		phase = CloudPhaseDownloading
	case "downloaded":
		phase = CloudPhaseReady
	case "error", "dead", "virus":
		phase = CloudPhaseError
	}
	out := CloudTorrentStatus{
		ProviderID: p.ID(), TorrentID: ref.TorrentID, InfoHash: ref.InfoHash,
		Phase: phase, ProgressPercent: clampCloudPercent(int(info.Progress)),
		Seeders: info.Seeders, SpeedBps: uint64(max64(info.Speed, 0)),
		Files: ref.AudioFiles, ProviderFiles: providerFiles,
		NeedsSelection: strings.EqualFold(info.Status, "waiting_files_selection"),
	}
	if phase == CloudPhaseError {
		out.ErrorCode = "provider_rejected"
	}
	return out, nil
}

// SelectCloudTorrentFiles implements DebridCloudFileSelector for Real-Debrid.
// It selects exactly the requested provider files using their provider ids when
// already known (ProviderFileID), else the three-tier file matcher.
func (p *realDebridProvider) SelectCloudTorrentFiles(ctx context.Context, ref CloudTorrentRef, files []DebridFileEntry) error {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return ErrDebridCloudNotFound
	}
	info, err := p.rdCloudInfo(ctx, ref.TorrentID)
	if err != nil {
		return err
	}
	ids, err := rdSelectionIDs(info.Files, files)
	if err != nil {
		return err
	}
	return p.postRDSelectFiles(ctx, ref.TorrentID, ids)
}

func (p *realDebridProvider) rdCloudInfo(ctx context.Context, torrentID string) (rdCloudInfo, error) {
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/torrents/info/"+escapePathSegment(torrentID), nil)
	if err != nil {
		return rdCloudInfo{}, err
	}
	if status < 200 || status >= 300 {
		return rdCloudInfo{}, ErrDebridUnavailable
	}
	var info rdCloudInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return rdCloudInfo{}, ErrDebridUnavailable
	}
	return info, nil
}

func (p *realDebridProvider) postRDSelectFiles(ctx context.Context, torrentID string, ids []string) error {
	if len(ids) == 0 {
		return &DebridRejectedError{Reason: "no_audio_files"}
	}
	form := url.Values{"files": {strings.Join(ids, ",")}}
	_, err := p.http.do(ctx, http.MethodPost, "/torrents/selectFiles/"+escapePathSegment(torrentID), form)
	return err
}

// rdSelectionIDs resolves the Real-Debrid 1-based file ids for the requested
// entries: ProviderFileID wins when it still exists in the torrent, else the
// three-tier matcher maps the entry onto the already-fetched file list.
func rdSelectionIDs(files []rdCloudFile, want []DebridFileEntry) ([]string, error) {
	providerFiles := providerEntriesFromRD(files)
	validIDs := make(map[int64]bool, len(files))
	for _, f := range files {
		if f.ID > 0 {
			validIDs[int64(f.ID)] = true
		}
	}
	ids := make([]string, 0, len(want))
	seen := make(map[int64]bool, len(want))
	for _, w := range want {
		fileID := w.ProviderFileID
		if fileID <= 0 || !validIDs[fileID] {
			pos, ok := matchProviderFile(w, providerFiles)
			if !ok {
				return nil, ErrDebridCloudFileUnmapped
			}
			fileID = int64(files[pos].ID)
		}
		if fileID <= 0 {
			return nil, ErrDebridCloudFileUnmapped
		}
		if seen[fileID] {
			continue
		}
		seen[fileID] = true
		ids = append(ids, strconv.FormatInt(fileID, 10))
	}
	if len(ids) == 0 {
		return nil, &DebridRejectedError{Reason: "no_audio_files"}
	}
	return ids, nil
}

func providerEntriesFromRD(files []rdCloudFile) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for i, f := range files {
		out = append(out, DebridFileEntry{
			Index: int32(i), ProviderFileID: int64(f.ID), Path: f.Path, SizeBytes: f.Bytes,
		})
	}
	return out
}

func (p *realDebridProvider) ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error) {
	out := make([]CloudTorrentStatus, 0, 16)
	for page := 1; page <= 5; page++ {
		path := "/torrents?limit=100&page=" + strconv.Itoa(page)
		status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 {
			return nil, ErrDebridUnavailable
		}
		var rows []rdCloudInfo
		if err := json.Unmarshal(data, &rows); err != nil {
			return nil, ErrDebridUnavailable
		}
		for _, r := range rows {
			phase := CloudPhaseQueued
			switch strings.ToLower(strings.TrimSpace(r.Status)) {
			case "downloading":
				phase = CloudPhaseDownloading
			case "downloaded":
				phase = CloudPhaseReady
			case "error", "dead", "virus":
				phase = CloudPhaseError
			}
			out = append(out, CloudTorrentStatus{
				ProviderID: p.ID(), TorrentID: r.ID, InfoHash: strings.ToLower(r.Hash),
				Phase: phase, ProgressPercent: clampCloudPercent(int(r.Progress)),
			})
		}
		if len(rows) < 100 {
			break
		}
	}
	return out, nil
}

func (p *realDebridProvider) DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return nil
	}
	_, _, err := p.http.doJSONRaw(ctx, http.MethodDelete, "/torrents/delete/"+escapePathSegment(ref.TorrentID), nil)
	if errors.Is(err, ErrDebridCloudNotFound) {
		return nil
	}
	return err
}

func (p *realDebridProvider) ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	ref := req.Ref
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/torrents/info/"+escapePathSegment(ref.TorrentID), nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var info rdCloudInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return nil, ErrDebridUnavailable
	}
	allFiles := providerEntriesFromRD(info.Files)
	selected := make([]DebridFileEntry, 0, len(info.Files))
	for i, f := range info.Files {
		if f.Selected != 0 {
			selected = append(selected, allFiles[i])
		}
	}
	if len(selected) == 0 {
		selected = allFiles
	}
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, want := range req.Files {
		pos, ok := matchProviderFile(want, selected)
		if !ok || pos >= len(info.Links) {
			return nil, ErrDebridCloudFileUnmapped
		}
		link := strings.TrimSpace(info.Links[pos])
		if link == "" {
			return nil, ErrDebridCloudFileUnmapped
		}
		unlocked, err := p.unrestrictCloudLink(ctx, link, want)
		if err != nil {
			return nil, err
		}
		out = append(out, unlocked)
	}
	return out, nil
}

func (p *realDebridProvider) unrestrictCloudLink(ctx context.Context, link string, want DebridFileEntry) (CloudFileLink, error) {
	data, err := p.http.do(ctx, http.MethodPost, "/unrestrict/link", url.Values{"link": {link}})
	if err != nil {
		return CloudFileLink{}, err
	}
	var out struct {
		Download string `json:"download"`
		MimeType string `json:"mimeType"`
		FileSize uint64 `json:"filesize"`
		Filename string `json:"filename"`
	}
	if err := decodeJSON(data, &out); err != nil || strings.TrimSpace(out.Download) == "" {
		return CloudFileLink{}, ErrDebridUnavailable
	}
	if err := validateCloudLinkURL(out.Download); err != nil {
		return CloudFileLink{}, err
	}
	link2 := CloudFileLink{
		FileIndex: want.Index, Path: want.Path, URL: out.Download,
		SizeBytes: out.FileSize, MimeType: strings.TrimSpace(out.MimeType),
	}
	if link2.SizeBytes == 0 {
		link2.SizeBytes = want.SizeBytes
	}
	return link2, nil
}

// ---------------------------------------------------------------------------
// TorBox cloud methods
// ---------------------------------------------------------------------------

type tbCloudFile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	Size uint64 `json:"size"`
}

type tbCloudTorrent struct {
	ID              int64         `json:"id"`
	Hash            string        `json:"hash"`
	Name            string        `json:"name"`
	DownloadState   string        `json:"download_state"`
	DownloadFinish  bool          `json:"download_finished"`
	DownloadPresent bool          `json:"download_present"`
	Progress        float64       `json:"progress"`
	DownloadSpeed   int64         `json:"download_speed"`
	Seeds           int           `json:"seeds"`
	Files           []tbCloudFile `json:"files"`
}

func (p *torBoxProvider) SupportsCloudCache() bool { return true }

func (p *torBoxProvider) SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" {
		return CloudTorrentStatus{}, &DebridRejectedError{Reason: "missing_magnet"}
	}
	form := url.Values{"magnet": {magnet}, "seed": {"1"}, "allow_zip": {"0"}}
	data, err := p.http.do(ctx, http.MethodPost, "/torrents/createtorrent", form)
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	var created struct {
		Data struct {
			TorrentID int64 `json:"torrent_id"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &created); err != nil || created.Data.TorrentID == 0 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	return CloudTorrentStatus{
		ProviderID: p.ID(), TorrentID: strconv.FormatInt(created.Data.TorrentID, 10),
		InfoHash: req.InfoHashV1, Phase: CloudPhaseQueued, Files: req.AudioFiles,
	}, nil
}

func (p *torBoxProvider) GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return CloudTorrentStatus{}, ErrDebridCloudNotFound
	}
	path := "/torrents/mylist?id=" + url.QueryEscape(ref.TorrentID) + "&bypass_cache=true"
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, path, nil)
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	if status < 200 || status >= 300 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var torrent tbCloudTorrent
	if err := json.Unmarshal(envelope.Data, &torrent); err != nil {
		var list []tbCloudTorrent
		if err2 := json.Unmarshal(envelope.Data, &list); err2 != nil || len(list) == 0 {
			return CloudTorrentStatus{}, ErrDebridCloudNotFound
		}
		torrent = list[0]
	}
	return tbCloudStatus(p.ID(), ref, torrent), nil
}

func tbCloudStatus(providerID string, ref CloudTorrentRef, t tbCloudTorrent) CloudTorrentStatus {
	phase := cloudStatusPhase(t.DownloadState)
	if t.DownloadPresent && t.DownloadFinish {
		phase = CloudPhaseReady
	}
	progress := int(t.Progress * 100)
	if phase == CloudPhaseReady {
		progress = 100
	}
	out := CloudTorrentStatus{
		ProviderID: providerID, TorrentID: ref.TorrentID, InfoHash: ref.InfoHash,
		Name: t.Name, Phase: phase, ProgressPercent: clampCloudPercent(progress),
		Seeders: t.Seeds, SpeedBps: uint64(max64(t.DownloadSpeed, 0)),
		Files: ref.AudioFiles, ProviderFiles: tbProviderFiles(t.Files),
	}
	if phase == CloudPhaseError {
		out.ErrorCode = "provider_rejected"
	}
	return out
}

func tbProviderFiles(files []tbCloudFile) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for i, f := range files {
		out = append(out, DebridFileEntry{Index: int32(i), ProviderFileID: f.ID, Path: f.Name, SizeBytes: f.Size})
	}
	return out
}

func (p *torBoxProvider) ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error) {
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/torrents/mylist?bypass_cache=true", nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	var list []tbCloudTorrent
	if err := json.Unmarshal(envelope.Data, &list); err != nil {
		return nil, ErrDebridUnavailable
	}
	out := make([]CloudTorrentStatus, 0, len(list))
	for _, t := range list {
		out = append(out, tbCloudStatus(p.ID(), CloudTorrentRef{TorrentID: strconv.FormatInt(t.ID, 10), InfoHash: strings.ToLower(t.Hash)}, t))
	}
	return out, nil
}

func (p *torBoxProvider) DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return nil
	}
	form := url.Values{"torrent_id": {ref.TorrentID}, "operation": {"delete"}}
	_, err := p.http.do(ctx, http.MethodPost, "/torrents/controltorrent", form)
	if errors.Is(err, ErrDebridNoCache) {
		return nil
	}
	return err
}

func (p *torBoxProvider) ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	ref := req.Ref
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet,
		"/torrents/mylist?id="+url.QueryEscape(ref.TorrentID)+"&bypass_cache=true", nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Data tbCloudTorrent `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	providerFiles := make([]DebridFileEntry, 0, len(envelope.Data.Files))
	ids := make([]int64, 0, len(envelope.Data.Files))
	for _, f := range envelope.Data.Files {
		providerFiles = append(providerFiles, DebridFileEntry{Path: f.Name, SizeBytes: f.Size})
		ids = append(ids, f.ID)
	}
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, want := range req.Files {
		pos, ok := matchProviderFile(want, providerFiles)
		if !ok {
			return nil, ErrDebridCloudFileUnmapped
		}
		path := "/torrents/requestdl?token=" + url.QueryEscape(p.cfg.Token) +
			"&torrent_id=" + url.QueryEscape(ref.TorrentID) +
			"&file_id=" + strconv.FormatInt(ids[pos], 10)
		status, raw, err := p.http.doJSONRaw(ctx, http.MethodGet, path, nil)
		if err != nil {
			return nil, err
		}
		if status < 200 || status >= 300 {
			return nil, ErrDebridUnavailable
		}
		link := strings.TrimSpace(string(raw))
		if strings.HasPrefix(link, "{") {
			var env struct {
				Data string `json:"data"`
			}
			if err := json.Unmarshal(raw, &env); err == nil && strings.TrimSpace(env.Data) != "" {
				link = strings.TrimSpace(env.Data)
			}
		}
		if err := validateCloudLinkURL(link); err != nil {
			return nil, err
		}
		out = append(out, CloudFileLink{
			FileIndex: want.Index, Path: want.Path, SizeBytes: want.SizeBytes,
			URL: link, MimeType: "",
		})
	}
	return out, nil
}

// ---------------------------------------------------------------------------
// AllDebrid cloud methods
// ---------------------------------------------------------------------------

type adCloudFile struct {
	Name string `json:"n"`
	Size uint64 `json:"s"`
	Link string `json:"l"`
}

type adCloudMagnet struct {
	ID            int64         `json:"id"`
	Hash          string        `json:"hash"`
	Name          string        `json:"name"`
	Status        string        `json:"status"`
	Size          int64         `json:"size"`
	Downloaded    int64         `json:"downloaded"`
	Seeders       int           `json:"seeders"`
	DownloadSpeed int64         `json:"downloadSpeed"`
	Files         []adCloudFile `json:"files"`
}

func (p *allDebridProvider) SupportsCloudCache() bool { return true }

func (p *allDebridProvider) SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	magnet := strings.TrimSpace(req.MagnetURI)
	if magnet == "" {
		return CloudTorrentStatus{}, &DebridRejectedError{Reason: "missing_magnet"}
	}
	data, err := p.http.do(ctx, http.MethodPost, "/magnet/upload", url.Values{"magnets[]": {magnet}})
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	var uploaded struct {
		Data struct {
			Magnets []struct {
				ID int64 `json:"id"`
			} `json:"magnets"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &uploaded); err != nil || len(uploaded.Data.Magnets) == 0 || uploaded.Data.Magnets[0].ID == 0 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	return CloudTorrentStatus{
		ProviderID: p.ID(), TorrentID: strconv.FormatInt(uploaded.Data.Magnets[0].ID, 10),
		InfoHash: req.InfoHashV1, Phase: CloudPhaseQueued, Files: req.AudioFiles,
	}, nil
}

func (p *allDebridProvider) GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return CloudTorrentStatus{}, ErrDebridCloudNotFound
	}
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/magnet/status?id="+url.QueryEscape(ref.TorrentID), nil)
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	if status < 200 || status >= 300 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var envelope struct {
		Data struct {
			Magnets json.RawMessage `json:"magnets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var magnet adCloudMagnet
	if err := json.Unmarshal(envelope.Data.Magnets, &magnet); err != nil {
		var list []adCloudMagnet
		if err2 := json.Unmarshal(envelope.Data.Magnets, &list); err2 != nil || len(list) == 0 {
			return CloudTorrentStatus{}, ErrDebridCloudNotFound
		}
		magnet = list[0]
	}
	return adCloudStatus(p.ID(), ref, magnet), nil
}

func adCloudStatus(providerID string, ref CloudTorrentRef, m adCloudMagnet) CloudTorrentStatus {
	phase := cloudStatusPhase(m.Status)
	if m.Size > 0 && m.Downloaded >= m.Size && phase != CloudPhaseError {
		phase = CloudPhaseReady
	}
	progress := 0
	if m.Size > 0 {
		progress = int(m.Downloaded * 100 / m.Size)
	}
	if phase == CloudPhaseReady {
		progress = 100
	}
	out := CloudTorrentStatus{
		ProviderID: providerID, TorrentID: ref.TorrentID, InfoHash: ref.InfoHash,
		Name: m.Name, Phase: phase, ProgressPercent: clampCloudPercent(progress),
		Seeders: m.Seeders, SpeedBps: uint64(max64(m.DownloadSpeed, 0)),
		Files: ref.AudioFiles, ProviderFiles: adProviderFiles(m.Files),
	}
	if phase == CloudPhaseError {
		out.ErrorCode = "provider_rejected"
	}
	return out
}

func adProviderFiles(files []adCloudFile) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for i, f := range files {
		out = append(out, DebridFileEntry{Index: int32(i), Path: f.Name, SizeBytes: f.Size})
	}
	return out
}

func (p *allDebridProvider) ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error) {
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/magnet/status", nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Data struct {
			Magnets []adCloudMagnet `json:"magnets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	out := make([]CloudTorrentStatus, 0, len(envelope.Data.Magnets))
	for _, m := range envelope.Data.Magnets {
		out = append(out, adCloudStatus(p.ID(), CloudTorrentRef{
			TorrentID: strconv.FormatInt(m.ID, 10), InfoHash: strings.ToLower(m.Hash),
		}, m))
	}
	return out, nil
}

func (p *allDebridProvider) DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return nil
	}
	_, err := p.http.do(ctx, http.MethodPost, "/magnet/delete", url.Values{"id": {ref.TorrentID}})
	if errors.Is(err, ErrDebridNoCache) {
		return nil
	}
	return err
}

func (p *allDebridProvider) ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	ref := req.Ref
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/magnet/status?id="+url.QueryEscape(ref.TorrentID), nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Data struct {
			Magnets adCloudMagnet `json:"magnets"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	providerFiles := make([]DebridFileEntry, 0, len(envelope.Data.Magnets.Files))
	links := make([]string, 0, len(envelope.Data.Magnets.Files))
	for _, f := range envelope.Data.Magnets.Files {
		providerFiles = append(providerFiles, DebridFileEntry{Path: f.Name, SizeBytes: f.Size})
		links = append(links, strings.TrimSpace(f.Link))
	}
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, want := range req.Files {
		pos, ok := matchProviderFile(want, providerFiles)
		if !ok || pos >= len(links) || links[pos] == "" {
			return nil, ErrDebridCloudFileUnmapped
		}
		unlocked, err := p.unlockCloudLink(ctx, links[pos], want)
		if err != nil {
			return nil, err
		}
		out = append(out, unlocked)
	}
	return out, nil
}

func (p *allDebridProvider) unlockCloudLink(ctx context.Context, link string, want DebridFileEntry) (CloudFileLink, error) {
	data, err := p.http.do(ctx, http.MethodPost, "/link/unlock", url.Values{"link": {link}})
	if err != nil {
		return CloudFileLink{}, err
	}
	var unlocked struct {
		Data struct {
			Link string `json:"link"`
		} `json:"data"`
	}
	if err := decodeJSON(data, &unlocked); err != nil || strings.TrimSpace(unlocked.Data.Link) == "" {
		return CloudFileLink{}, ErrDebridUnavailable
	}
	if err := validateCloudLinkURL(unlocked.Data.Link); err != nil {
		return CloudFileLink{}, err
	}
	return CloudFileLink{FileIndex: want.Index, Path: want.Path, SizeBytes: want.SizeBytes, URL: unlocked.Data.Link}, nil
}

// ---------------------------------------------------------------------------
// Generic cloud contract
// ---------------------------------------------------------------------------

type genericCloudFile struct {
	Index int32  `json:"index"`
	Path  string `json:"path"`
	Size  uint64 `json:"size"`
}

type genericCloudTorrent struct {
	TorrentID       string             `json:"torrent_id"`
	InfoHash        string             `json:"info_hash"`
	Name            string             `json:"name"`
	Status          string             `json:"status"`
	ProgressPercent int                `json:"progress_percent"`
	Seeders         int                `json:"seeders"`
	SpeedBps        uint64             `json:"speed_bps"`
	ErrorCode       string             `json:"error_code"`
	Files           []genericCloudFile `json:"files"`
}

func (p *genericDebridProvider) SupportsCloudCache() bool { return true }

func (p *genericDebridProvider) SubmitCloudTorrent(ctx context.Context, req CloudSubmitRequest) (CloudTorrentStatus, error) {
	indexes := make([]int32, 0, len(req.AudioFiles))
	for _, f := range req.AudioFiles {
		indexes = append(indexes, f.Index)
	}
	body := map[string]any{
		"info_hash":    req.InfoHashV1,
		"info_hash_v2": req.InfoHashV2,
		"magnet_uri":   req.MagnetURI,
		"file_indexes": indexes,
	}
	status, data, err := p.http.doJSONRaw(ctx, http.MethodPost, "/cloud/torrents", body)
	if err != nil {
		if errors.Is(err, ErrDebridCloudNotFound) {
			return CloudTorrentStatus{}, ErrDebridCloudUnsupported
		}
		return CloudTorrentStatus{}, err
	}
	if status == http.StatusConflict {
		var conflict genericCloudTorrent
		if json.Unmarshal(data, &conflict) == nil && strings.TrimSpace(conflict.TorrentID) != "" {
			return CloudTorrentStatus{
				ProviderID: p.ID(), TorrentID: conflict.TorrentID, InfoHash: req.InfoHashV1,
				Phase: CloudPhaseQueued, Files: req.AudioFiles,
			}, nil
		}
		return CloudTorrentStatus{}, &DebridRejectedError{Reason: "cloud_duplicate"}
	}
	if status < 200 || status >= 300 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var created genericCloudTorrent
	if err := json.Unmarshal(data, &created); err != nil || strings.TrimSpace(created.TorrentID) == "" {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	return CloudTorrentStatus{
		ProviderID: p.ID(), TorrentID: created.TorrentID, InfoHash: req.InfoHashV1,
		Phase: CloudPhaseQueued, Files: req.AudioFiles,
	}, nil
}

func (p *genericDebridProvider) GetCloudTorrentStatus(ctx context.Context, ref CloudTorrentRef) (CloudTorrentStatus, error) {
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/cloud/torrents/"+escapePathSegment(ref.TorrentID), nil)
	if err != nil {
		return CloudTorrentStatus{}, err
	}
	if status < 200 || status >= 300 {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	var t genericCloudTorrent
	if err := json.Unmarshal(data, &t); err != nil {
		return CloudTorrentStatus{}, ErrDebridUnavailable
	}
	return genericCloudStatus(p.ID(), ref, t), nil
}

func genericCloudStatus(providerID string, ref CloudTorrentRef, t genericCloudTorrent) CloudTorrentStatus {
	phase := cloudStatusPhase(t.Status)
	out := CloudTorrentStatus{
		ProviderID: providerID, TorrentID: ref.TorrentID, InfoHash: ref.InfoHash,
		Name: t.Name, Phase: phase, ProgressPercent: clampCloudPercent(t.ProgressPercent),
		Seeders: t.Seeders, SpeedBps: t.SpeedBps, ErrorCode: t.ErrorCode,
		Files: ref.AudioFiles, ProviderFiles: genericProviderFiles(t.Files),
	}
	if phase == CloudPhaseError && out.ErrorCode == "" {
		out.ErrorCode = "provider_rejected"
	}
	return out
}

func genericProviderFiles(files []genericCloudFile) []DebridFileEntry {
	out := make([]DebridFileEntry, 0, len(files))
	for i, f := range files {
		idx := f.Index
		if idx < 0 {
			idx = int32(i)
		}
		out = append(out, DebridFileEntry{Index: idx, Path: f.Path, SizeBytes: f.Size})
	}
	return out
}

func (p *genericDebridProvider) ListCloudTorrents(ctx context.Context) ([]CloudTorrentStatus, error) {
	status, data, err := p.http.doJSONRaw(ctx, http.MethodGet, "/cloud/torrents", nil)
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Torrents []genericCloudTorrent `json:"torrents"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	out := make([]CloudTorrentStatus, 0, len(envelope.Torrents))
	for _, t := range envelope.Torrents {
		out = append(out, genericCloudStatus(p.ID(), CloudTorrentRef{TorrentID: t.TorrentID, InfoHash: strings.ToLower(t.InfoHash)}, t))
	}
	return out, nil
}

func (p *genericDebridProvider) DeleteCloudTorrent(ctx context.Context, ref CloudTorrentRef) error {
	if strings.TrimSpace(ref.TorrentID) == "" {
		return nil
	}
	status, _, err := p.http.doJSONRaw(ctx, http.MethodDelete, "/cloud/torrents/"+escapePathSegment(ref.TorrentID), nil)
	if errors.Is(err, ErrDebridCloudNotFound) || status == http.StatusNotFound {
		return nil
	}
	return err
}

func (p *genericDebridProvider) ResolveCloudFileLinks(ctx context.Context, req CloudFileLinkRequest) ([]CloudFileLink, error) {
	indexes := make([]int32, 0, len(req.Files))
	for _, f := range req.Files {
		indexes = append(indexes, f.Index)
	}
	status, data, err := p.http.doJSONRaw(ctx, http.MethodPost,
		"/cloud/torrents/"+escapePathSegment(req.Ref.TorrentID)+"/links",
		map[string]any{"file_indexes": indexes})
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		return nil, ErrDebridUnavailable
	}
	var envelope struct {
		Links []struct {
			FileIndex int32             `json:"file_index"`
			URL       string            `json:"url"`
			SizeBytes uint64            `json:"size_bytes"`
			MimeType  string            `json:"mime_type"`
			Headers   map[string]string `json:"headers"`
		} `json:"links"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, ErrDebridUnavailable
	}
	wanted := make(map[int32]bool, len(req.Files))
	for _, f := range req.Files {
		wanted[f.Index] = true
	}
	out := make([]CloudFileLink, 0, len(req.Files))
	for _, l := range envelope.Links {
		if !wanted[l.FileIndex] {
			continue
		}
		if err := validateCloudLinkURL(l.URL); err != nil {
			return nil, err
		}
		out = append(out, CloudFileLink{
			FileIndex: l.FileIndex, SizeBytes: l.SizeBytes, URL: l.URL,
			MimeType: strings.TrimSpace(l.MimeType), Headers: l.Headers,
		})
	}
	if len(out) != len(req.Files) {
		return nil, ErrDebridCloudFileUnmapped
	}
	return out, nil
}

// max64 returns the larger of two int64s.
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
