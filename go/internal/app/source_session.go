package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

const (
	albumSourceSessionTTL        = 30 * time.Minute
	albumSourceSessionMax        = 16
	albumSourceSessionCandidates = 8192
	albumSourceSessionPerAlbum   = 2048
	albumSourceResultTTL         = 5 * time.Minute
	albumSourceResultMax         = 2
)

var (
	errSourceSessionExpired  = errors.New("source selection expired")
	errSourceSessionMissing  = errors.New("source selection not found")
	errSourceSessionMismatch = errors.New("source belongs to another album")
)

type sourceSession struct {
	ID          string
	AlbumKey    string
	AlbumMBID   string
	ArtistMBID  string
	ArtistName  string
	ClientToken string
	Tracks      []metadata.TrackMeta
	Result      resolvers.AlbumSourcesResult
	CreatedAt   time.Time
	ExpiresAt   time.Time
	LastUsedAt  time.Time
}

type cachedAlbumSources struct {
	result    resolvers.AlbumSourcesResult
	expiresAt time.Time
}

type sourceSessionStore struct {
	mu       sync.Mutex
	sessions map[string]*sourceSession
	byAlbum  map[string]string
	cached   map[string]cachedAlbumSources
	now      func() time.Time
	seq      uint64
}

func newSourceSessionStore() *sourceSessionStore {
	return &sourceSessionStore{
		sessions: make(map[string]*sourceSession),
		byAlbum:  make(map[string]string),
		cached:   make(map[string]cachedAlbumSources),
		now:      func() time.Time { return time.Now().UTC() },
	}
}

func (s *sourceSessionStore) WithClock(fn func() time.Time) *sourceSessionStore {
	if s != nil && fn != nil {
		s.now = fn
	}
	return s
}

func newSourceSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "as_fallback"
	}
	return "as_" + hex.EncodeToString(b[:])
}

func (s *sourceSessionStore) GetCached(albumKey string) (resolvers.AlbumSourcesResult, bool) {
	if s == nil {
		return resolvers.AlbumSourcesResult{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ent, ok := s.cached[albumKey]
	if !ok || !ent.expiresAt.After(s.now()) {
		delete(s.cached, albumKey)
		return resolvers.AlbumSourcesResult{}, false
	}
	return ent.result, true
}

func (s *sourceSessionStore) PutCached(albumKey string, res resolvers.AlbumSourcesResult) {
	if s == nil || albumKey == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if len(s.cached) >= albumSourceResultMax {
		var oldestKey string
		var oldest time.Time
		for k, v := range s.cached {
			if oldestKey == "" || v.expiresAt.Before(oldest) {
				oldestKey, oldest = k, v.expiresAt
			}
		}
		if oldestKey != "" {
			delete(s.cached, oldestKey)
		}
	}
	s.cached[albumKey] = cachedAlbumSources{result: res, expiresAt: now.Add(albumSourceResultTTL)}
}

func (s *sourceSessionStore) Create(albumKey, albumMBID, token string, tracks []metadata.TrackMeta, res resolvers.AlbumSourcesResult) (*sourceSession, error) {
	if s == nil {
		return nil, errSourceSessionMissing
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	s.pruneLocked(now)
	// One live session per album key.
	if oldID, ok := s.byAlbum[albumKey]; ok {
		delete(s.sessions, oldID)
		delete(s.byAlbum, albumKey)
	}
	id := newSourceSessionID()
	res = normalizeAlbumSourceIDs(res)
	sess := &sourceSession{
		ID: id, AlbumKey: albumKey, AlbumMBID: albumMBID, ClientToken: token,
		Tracks: append([]metadata.TrackMeta(nil), tracks...), Result: res,
		CreatedAt: now, ExpiresAt: now.Add(albumSourceSessionTTL), LastUsedAt: now,
	}
	s.sessions[id] = sess
	s.byAlbum[albumKey] = id
	s.candidatePruneLocked()
	return sess, nil
}

// normalizeAlbumSourceIDs keeps every unique source id and reassigns only the
// duplicates produced by the legacy ordinal `toSource` ids. This preserves the
// seeded fixtures (src_local/src_grp/src_ext) while guaranteeing that a
// session can be addressed by source id.
func normalizeAlbumSourceIDs(res resolvers.AlbumSourcesResult) resolvers.AlbumSourcesResult {
	seen := make(map[string]bool, len(res.Sources))
	next := 1
	for i := range res.Sources {
		id := strings.TrimSpace(res.Sources[i].SourceID)
		if id == "" || seen[id] {
			for {
				candidate := fmt.Sprintf("src_%d", next)
				next++
				if !seen[candidate] {
					id = candidate
					break
				}
			}
			res.Sources[i].SourceID = id
		}
		seen[id] = true
	}
	return res
}

// InvalidateCached clears only the resolved album-result cache. Live source
// sessions survive, so an open dialog is not broken by a settings change.
func (s *sourceSessionStore) InvalidateCached() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.cached = make(map[string]cachedAlbumSources)
	s.mu.Unlock()
}

func (s *sourceSessionStore) Get(id string) (*sourceSession, error) {
	if s == nil || strings.TrimSpace(id) == "" {
		return nil, errSourceSessionMissing
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return nil, errSourceSessionMissing
	}
	if !sess.ExpiresAt.After(s.now()) {
		delete(s.sessions, id)
		if s.byAlbum[sess.AlbumKey] == id {
			delete(s.byAlbum, sess.AlbumKey)
		}
		return nil, errSourceSessionExpired
	}
	sess.LastUsedAt = s.now()
	return sess, nil
}

// AppendSources adds late-resolved sources (such as post-Debrid YouTube album
// rows) to a live source session while avoiding duplicate source keys.
func (s *sourceSessionStore) AppendSources(id string, extra []resolvers.AlbumSource) []resolvers.AlbumSource {
	if s == nil || strings.TrimSpace(id) == "" || len(extra) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess == nil {
		return nil
	}
	existing := make(map[string]bool, len(sess.Result.Sources))
	for _, src := range sess.Result.Sources {
		if src.SourceKey != "" {
			existing[src.SourceKey] = true
		}
	}
	added := make([]resolvers.AlbumSource, 0, len(extra))
	for _, src := range extra {
		if src.SourceKey != "" && existing[src.SourceKey] {
			continue
		}
		if src.SourceID == "" {
			src.SourceID = fmt.Sprintf("src_%d", len(sess.Result.Sources)+1)
		}
		if src.SourceKey != "" {
			existing[src.SourceKey] = true
		}
		sess.Result.Sources = append(sess.Result.Sources, src)
		added = append(added, src)
	}
	return added
}

// UpsertSources merges late-resolved sources into a live session. Existing
// sources are updated in place (SourceID preserved) and new sources receive a
// free id. It returns every changed row so the caller can emit late upserts.
func (s *sourceSessionStore) UpsertSources(id string, extra []resolvers.AlbumSource) []resolvers.AlbumSource {
	if s == nil || strings.TrimSpace(id) == "" || len(extra) == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess == nil {
		return nil
	}
	indexByKey := make(map[string]int, len(sess.Result.Sources))
	usedIDs := make(map[string]bool, len(sess.Result.Sources))
	for i, src := range sess.Result.Sources {
		if src.SourceKey != "" {
			indexByKey[src.SourceKey] = i
		}
		if src.SourceID != "" {
			usedIDs[src.SourceID] = true
		}
	}
	freeID := func() string {
		for i := 1; ; i++ {
			candidate := fmt.Sprintf("src_%d", i)
			if !usedIDs[candidate] {
				usedIDs[candidate] = true
				return candidate
			}
		}
	}
	changed := make([]resolvers.AlbumSource, 0, len(extra))
	for _, src := range extra {
		if src.SourceKey == "" {
			continue
		}
		if idx, exists := indexByKey[src.SourceKey]; exists {
			existing := sess.Result.Sources[idx]
			src.SourceID = existing.SourceID
			if src.SourceID == "" {
				src.SourceID = freeID()
			}
			sess.Result.Sources[idx] = src
			changed = append(changed, src)
			continue
		}
		src.SourceID = freeID()
		indexByKey[src.SourceKey] = len(sess.Result.Sources)
		sess.Result.Sources = append(sess.Result.Sources, src)
		changed = append(changed, src)
	}
	return changed
}

func (s *sourceSessionStore) InvalidateAlbum(albumKey string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if id, ok := s.byAlbum[albumKey]; ok {
		delete(s.sessions, id)
		delete(s.byAlbum, albumKey)
	}
	delete(s.cached, albumKey)
}

func (s *sourceSessionStore) Clear() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.sessions = make(map[string]*sourceSession)
	s.byAlbum = make(map[string]string)
	s.cached = make(map[string]cachedAlbumSources)
	s.mu.Unlock()
}

func (s *sourceSessionStore) pruneLocked(now time.Time) {
	for id, sess := range s.sessions {
		if !sess.ExpiresAt.After(now) {
			delete(s.sessions, id)
			if s.byAlbum[sess.AlbumKey] == id {
				delete(s.byAlbum, sess.AlbumKey)
			}
		}
	}
	for key, ent := range s.cached {
		if !ent.expiresAt.After(now) {
			delete(s.cached, key)
		}
	}
}

func (s *sourceSessionStore) candidateCountLocked() int {
	n := 0
	for _, sess := range s.sessions {
		for _, src := range sess.Result.Sources {
			n += len(src.TrackCandidates)
		}
	}
	for _, ent := range s.cached {
		for _, src := range ent.result.Sources {
			n += len(src.TrackCandidates)
		}
	}
	return n
}

func (s *sourceSessionStore) candidatePruneLocked() {
	for s.candidateCountLocked() > albumSourceSessionCandidates || len(s.sessions) > albumSourceSessionMax {
		var oldestID string
		var oldest time.Time
		for id, sess := range s.sessions {
			if oldestID == "" || sess.LastUsedAt.Before(oldest) {
				oldestID, oldest = id, sess.LastUsedAt
			}
		}
		if oldestID == "" {
			return
		}
		sess := s.sessions[oldestID]
		delete(s.sessions, oldestID)
		if s.byAlbum[sess.AlbumKey] == oldestID {
			delete(s.byAlbum, sess.AlbumKey)
		}
	}
}

// CandidateForTrack resolves the selected source's candidate for a track key,
// falling back to the recording MBID and normalized title forms.
func (s *sourceSession) CandidateForTrack(sourceID, trackKey string) (resolvers.StreamCandidate, bool) {
	if s == nil {
		return resolvers.StreamCandidate{}, false
	}
	for _, src := range s.Result.Sources {
		if src.SourceID != sourceID {
			continue
		}
		if c, ok := src.TrackCandidates[trackKey]; ok {
			return c, true
		}
		for _, tr := range s.Tracks {
			key := library.CanonicalTrackKey(tr.RecordingMBID, tr.ArtistName, tr.Title)
			if key == trackKey {
				if c, ok := src.TrackCandidates[key]; ok {
					return c, true
				}
			}
		}
	}
	return resolvers.StreamCandidate{}, false
}

// FallbackForTrack returns the first other source in the session that covers the
// track. Used by fill_unmatched without any provider query.
func (s *sourceSession) FallbackForTrack(excludeSourceID, trackKey string) (string, resolvers.StreamCandidate, bool) {
	if s == nil {
		return "", resolvers.StreamCandidate{}, false
	}
	for _, src := range s.Result.Sources {
		if src.SourceID == excludeSourceID {
			continue
		}
		if c, ok := src.TrackCandidates[trackKey]; ok && c.CandidateID != "" {
			return src.SourceID, c, true
		}
	}
	return "", resolvers.StreamCandidate{}, false
}

func albumKeyFor(albumMBID, artist, album string) string {
	key := library.CanonicalAlbumKey(albumMBID, artist, album)
	if key == "" {
		return "album:" + normalizeHint(album)
	}
	return key
}

func normalizeHint(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// UpdateSource replaces one stored AlbumSource in place by source id and
// returns the stored copy. SourceID/SourceKey identity is preserved.
func (s *sourceSessionStore) UpdateSource(sessionID, sourceID string, updated resolvers.AlbumSource) (resolvers.AlbumSource, error) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return resolvers.AlbumSource{}, errSourceSessionMissing
	}
	id := strings.TrimSpace(sourceID)
	if id == "" {
		return resolvers.AlbumSource{}, errSourceSessionMissing
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[sessionID]
	if !ok || sess == nil {
		return resolvers.AlbumSource{}, errSourceSessionMissing
	}
	if !sess.ExpiresAt.After(s.now()) {
		delete(s.sessions, sessionID)
		if s.byAlbum[sess.AlbumKey] == sessionID {
			delete(s.byAlbum, sess.AlbumKey)
		}
		return resolvers.AlbumSource{}, errSourceSessionExpired
	}
	for i := range sess.Result.Sources {
		existing := sess.Result.Sources[i]
		if existing.SourceID != id {
			continue
		}
		updated.SourceID = existing.SourceID
		if strings.TrimSpace(updated.SourceKey) == "" {
			updated.SourceKey = existing.SourceKey
		}
		sess.Result.Sources[i] = updated
		sess.LastUsedAt = s.now()
		return updated, nil
	}
	return resolvers.AlbumSource{}, errSourceSessionMissing
}

func (s *sourceSession) SourceByID(sourceID string) (resolvers.AlbumSource, bool) {
	if s == nil {
		return resolvers.AlbumSource{}, false
	}
	for _, src := range s.Result.Sources {
		if src.SourceID == sourceID {
			return src, true
		}
	}
	return resolvers.AlbumSource{}, false
}

// SourceByHash returns the session source carrying the requested v1 info hash.
// UI M92.1: it resolves a partial-merge source-id collision (a reused id like
// "src_54" pointing at another release) without weakening unknown-id rejection.
func (s *sourceSession) SourceByHash(infoHash string) (resolvers.AlbumSource, bool) {
	if s == nil {
		return resolvers.AlbumSource{}, false
	}
	want := strings.ToLower(strings.TrimSpace(infoHash))
	if len(want) != 40 {
		return resolvers.AlbumSource{}, false
	}
	for _, src := range s.Result.Sources {
		if strings.EqualFold(strings.TrimSpace(src.InfoHash), want) {
			return src, true
		}
	}
	return resolvers.AlbumSource{}, false
}
