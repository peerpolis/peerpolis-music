package app

import (
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/resolvers"
)

var (
	errCandidateExpired  = errors.New("candidate selection expired")
	errCandidateMismatch = errors.New("candidate belongs to another track")
)

type cachedCandidate struct {
	candidate resolvers.StreamCandidate
	trackKey  string
	expiresAt time.Time
}

type candidateCache struct {
	mu      sync.Mutex
	entries map[string]cachedCandidate
	now     func() time.Time
	ttl     time.Duration
	max     int
}

func newCandidateCache() *candidateCache {
	return &candidateCache{
		entries: make(map[string]cachedCandidate),
		now:     func() time.Time { return time.Now().UTC() },
		ttl:     10 * time.Minute,
		max:     128,
	}
}

func (c *candidateCache) WithClock(fn func() time.Time) *candidateCache {
	if c != nil && fn != nil {
		c.now = fn
	}
	return c
}

func (c *candidateCache) Put(candidate resolvers.StreamCandidate, trackKey string) {
	if c == nil || strings.TrimSpace(candidate.CandidateID) == "" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	now := c.now()
	for id, entry := range c.entries {
		if !entry.expiresAt.After(now) {
			delete(c.entries, id)
		}
	}
	if len(c.entries) >= c.max {
		var oldestID string
		var oldest time.Time
		for id, entry := range c.entries {
			if oldestID == "" || entry.expiresAt.Before(oldest) {
				oldestID, oldest = id, entry.expiresAt
			}
		}
		if oldestID != "" {
			delete(c.entries, oldestID)
		}
	}
	c.entries[candidate.CandidateID] = cachedCandidate{
		candidate: candidate,
		trackKey:  strings.TrimSpace(trackKey),
		expiresAt: now.Add(c.ttl),
	}
}

func (c *candidateCache) Get(candidateID, trackKey string) (resolvers.StreamCandidate, error) {
	if c == nil {
		return resolvers.StreamCandidate{}, errCandidateExpired
	}
	c.mu.Lock()
	entry, ok := c.entries[strings.TrimSpace(candidateID)]
	if ok && !entry.expiresAt.After(c.now()) {
		delete(c.entries, strings.TrimSpace(candidateID))
		ok = false
	}
	c.mu.Unlock()
	if !ok {
		return resolvers.StreamCandidate{}, errCandidateExpired
	}
	if strings.TrimSpace(trackKey) != "" && entry.trackKey != "" && entry.trackKey != strings.TrimSpace(trackKey) {
		return resolvers.StreamCandidate{}, errCandidateMismatch
	}
	return entry.candidate, nil
}

func (c *candidateCache) Clear() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.entries = make(map[string]cachedCandidate)
	c.mu.Unlock()
}
