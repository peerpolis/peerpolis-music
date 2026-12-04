package resolvers

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// DebridCounters is one set of lifetime or session counters.
type DebridCounters struct {
	AvailabilityChecks      int64
	AvailabilityHits        int64
	AvailabilityMisses      int64
	AvailabilityCacheMemory int64
	AvailabilityCacheSQLite int64
	AvailabilityErrors      int64
	APICalls                int64
	APIFailures             int64
	LatencyMSSum            int64
	LatencySamples          int64
	ErrAuth                 int64
	ErrRateLimited          int64
	ErrUnavailable          int64
	ErrNoCache              int64
	ErrOther                int64
	CloudSubmitted          int64
	CloudReady              int64
	CloudFailed             int64
	CloudCanceled           int64
	CloudDeleted            int64
	StreamsOpened           int64
	HandoffFailures         int64
	BytesIngested           int64
	BytesSeededEstimated    int64
}

func (c *DebridCounters) add(other DebridCounters) {
	c.AvailabilityChecks += other.AvailabilityChecks
	c.AvailabilityHits += other.AvailabilityHits
	c.AvailabilityMisses += other.AvailabilityMisses
	c.AvailabilityCacheMemory += other.AvailabilityCacheMemory
	c.AvailabilityCacheSQLite += other.AvailabilityCacheSQLite
	c.AvailabilityErrors += other.AvailabilityErrors
	c.APICalls += other.APICalls
	c.APIFailures += other.APIFailures
	c.LatencyMSSum += other.LatencyMSSum
	c.LatencySamples += other.LatencySamples
	c.ErrAuth += other.ErrAuth
	c.ErrRateLimited += other.ErrRateLimited
	c.ErrUnavailable += other.ErrUnavailable
	c.ErrNoCache += other.ErrNoCache
	c.ErrOther += other.ErrOther
	c.CloudSubmitted += other.CloudSubmitted
	c.CloudReady += other.CloudReady
	c.CloudFailed += other.CloudFailed
	c.CloudCanceled += other.CloudCanceled
	c.CloudDeleted += other.CloudDeleted
	c.StreamsOpened += other.StreamsOpened
	c.HandoffFailures += other.HandoffFailures
	c.BytesIngested += other.BytesIngested
	c.BytesSeededEstimated += other.BytesSeededEstimated
}

// trackedTransfer holds the live/terminal accounting for one known transfer id.
type trackedTransfer struct {
	providerID      string
	maxDownloaded   int64
	finalized       bool
	lastUploadBPS   int64
	lastSampleAt    time.Time
	seededEstimated int64
}

// DebridMetricsSnapshot is the immutable view used by diagnostics and tests.
type DebridMetricsSnapshot struct {
	Global            DebridCounters
	Providers         map[string]DebridCounters
	SessionGlobal     DebridCounters
	SessionProviders  map[string]DebridCounters
	LatencyMSLast     map[string]int64
	LatencyMSRolling  map[string]float64
	RateLimitedUntil  map[string]int64
	LastAPIAt         map[string]int64
	LastAPIErr        map[string]string
	BytesIngestedLive int64
	OpenTransferIDs   map[string]bool
}

// DebridMetricsPersister persists lifetime counter deltas.
type DebridMetricsPersister interface {
	AddDebridStats(ctx context.Context, rows []library.DebridStatsRow) error
	LoadDebridStats(ctx context.Context) ([]library.DebridStatsRow, error)
}

const debridLatencyRingSize = 32

// DebridMetrics collects Debrid counters in memory and flushes deltas to SQLite.
type DebridMetrics struct {
	mu sync.Mutex

	now func() time.Time

	global    DebridCounters
	providers map[string]*DebridCounters

	pendingGlobal    DebridCounters
	pendingProviders map[string]*DebridCounters

	sessionGlobal    DebridCounters
	sessionProviders map[string]*DebridCounters

	latencyLast   map[string]int64
	latencyRing   map[string][]int64
	rateLimited   map[string]time.Time
	lastAPIAt     map[string]time.Time
	lastAPIErr    map[string]string
	transfers     map[string]*trackedTransfer
	flushFailures int64
}

// NewDebridMetrics creates an empty collector.
func NewDebridMetrics() *DebridMetrics {
	return &DebridMetrics{
		now:              func() time.Time { return time.Now().UTC() },
		providers:        make(map[string]*DebridCounters),
		pendingProviders: make(map[string]*DebridCounters),
		sessionProviders: make(map[string]*DebridCounters),
		latencyLast:      make(map[string]int64),
		latencyRing:      make(map[string][]int64),
		rateLimited:      make(map[string]time.Time),
		lastAPIAt:        make(map[string]time.Time),
		lastAPIErr:       make(map[string]string),
		transfers:        make(map[string]*trackedTransfer),
	}
}

// WithClock overrides the clock for deterministic tests.
func (m *DebridMetrics) WithClock(fn func() time.Time) *DebridMetrics {
	if m != nil && fn != nil {
		m.now = fn
	}
	return m
}

func (m *DebridMetrics) providerCounters(id string) *DebridCounters {
	id = strings.TrimSpace(id)
	c := m.providers[id]
	if c == nil {
		c = &DebridCounters{}
		m.providers[id] = c
	}
	return c
}

func (m *DebridMetrics) pendingProvider(id string) *DebridCounters {
	id = strings.TrimSpace(id)
	c := m.pendingProviders[id]
	if c == nil {
		c = &DebridCounters{}
		m.pendingProviders[id] = c
	}
	return c
}

func (m *DebridMetrics) sessionProvider(id string) *DebridCounters {
	id = strings.TrimSpace(id)
	c := m.sessionProviders[id]
	if c == nil {
		c = &DebridCounters{}
		m.sessionProviders[id] = c
	}
	return c
}

// RecordAPI records one provider HTTP attempt.
func (m *DebridMetrics) RecordAPI(providerID string, latency time.Duration, err error) {
	if m == nil {
		return
	}
	ms := latency.Milliseconds()
	if ms < 0 {
		ms = 0
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
		c.APICalls++
		c.LatencyMSSum += ms
		c.LatencySamples++
		if err != nil {
			c.APIFailures++
		}
	}
	m.latencyLast[providerID] = ms
	ring := append(m.latencyRing[providerID], ms)
	if len(ring) > debridLatencyRingSize {
		ring = ring[len(ring)-debridLatencyRingSize:]
	}
	m.latencyRing[providerID] = ring
	m.lastAPIAt[providerID] = m.now()
	code := ""
	if err != nil {
		code = debridErrorClass(err)
		m.lastAPIErr[providerID] = code
	} else {
		m.lastAPIErr[providerID] = ""
	}
	switch code {
	case "auth":
		for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
			c.ErrAuth++
		}
	case "rate_limited":
		until := m.now().Add(30 * time.Second)
		var rl *DebridRateLimitError
		if errors.As(err, &rl) && rl.RetryAfter > 0 {
			until = m.now().Add(time.Duration(rl.RetryAfter) * time.Second)
		}
		m.rateLimited[providerID] = until
		for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
			c.ErrRateLimited++
		}
	case "unavailable":
		for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
			c.ErrUnavailable++
		}
	case "no_cache":
		for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
			c.ErrNoCache++
		}
	case "":
	default:
		for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
			c.ErrOther++
		}
	}
}

func debridErrorClass(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrDebridAuth):
		return "auth"
	case errors.Is(err, ErrDebridRateLimited):
		return "rate_limited"
	case errors.Is(err, ErrDebridNoCache), errors.Is(err, ErrDebridCloudNotFound):
		return "no_cache"
	case errors.Is(err, ErrDebridUnavailable):
		return "unavailable"
	default:
		return "other"
	}
}

// RecordAvailability records one hash evaluation. source is memory|sqlite|provider.
func (m *DebridMetrics) RecordAvailability(providerID, source string, cached bool, err error) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sets := []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)}
	for _, c := range sets {
		c.AvailabilityChecks++
		switch source {
		case "memory":
			c.AvailabilityCacheMemory++
		case "sqlite":
			c.AvailabilityCacheSQLite++
		}
		if err != nil {
			c.AvailabilityErrors++
		}
		if err == nil {
			if cached {
				c.AvailabilityHits++
			} else {
				c.AvailabilityMisses++
			}
		}
	}
}

// RecordStreamOpened registers a transfer id for later byte accounting.
func (m *DebridMetrics) RecordStreamOpened(providerID, transferID string, sizeBytes uint64) {
	if m == nil {
		return
	}
	transferID = strings.TrimSpace(transferID)
	if transferID == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.transfers[transferID]; !ok {
		m.transfers[transferID] = &trackedTransfer{providerID: strings.TrimSpace(providerID), maxDownloaded: int64(sizeBytes), lastSampleAt: m.now()}
	}
	for _, c := range []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)} {
		c.StreamsOpened++
	}
}

// RecordCloud records a cloud job transition event: submitted|ready|failed|canceled|deleted.
func (m *DebridMetrics) RecordCloud(providerID, event string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sets := []*DebridCounters{m.providerCounters(providerID), m.pendingProvider(providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(providerID)}
	for _, c := range sets {
		switch event {
		case "submitted":
			c.CloudSubmitted++
		case "ready":
			c.CloudReady++
		case "failed":
			c.CloudFailed++
		case "canceled":
			c.CloudCanceled++
		case "deleted":
			c.CloudDeleted++
		case "handoff_failed":
			c.HandoffFailures++
		}
	}
}

// ObserveTransfer consumes one DEBRID_HYBRID transfer snapshot. Unknown ids are ignored.
func (m *DebridMetrics) ObserveTransfer(st *pbv1.TransferStatus) {
	if m == nil || st == nil {
		return
	}
	if st.GetSourceKind() != pbv1.TransferSourceKind_TRANSFER_SOURCE_KIND_DEBRID_HYBRID {
		return
	}
	id := strings.TrimSpace(st.GetTransferId())
	if id == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.transfers[id]
	if t == nil || t.finalized {
		return
	}
	now := m.now()
	downloaded := int64(st.GetBytesDownloaded())
	if downloaded > t.maxDownloaded {
		t.maxDownloaded = downloaded
	}
	uploadBPS := int64(st.GetUploadBps())
	if !t.lastSampleAt.IsZero() && uploadBPS > 0 {
		dt := now.Sub(t.lastSampleAt).Seconds()
		if dt > 0 && dt < 60 {
			delta := int64(float64(uploadBPS) * dt)
			if delta > 0 {
				t.seededEstimated += delta
			}
		}
	}
	t.lastUploadBPS = uploadBPS
	t.lastSampleAt = now
	switch st.GetState() {
	case pbv1.TransferState_TRANSFER_STATE_COMPLETED,
		pbv1.TransferState_TRANSFER_STATE_ERROR,
		pbv1.TransferState_TRANSFER_STATE_CANCELED:
		t.finalized = true
		sets := []*DebridCounters{m.providerCounters(t.providerID), m.pendingProvider(t.providerID), &m.global, &m.pendingGlobal, &m.sessionGlobal, m.sessionProvider(t.providerID)}
		for _, c := range sets {
			c.BytesIngested += t.maxDownloaded
			c.BytesSeededEstimated += t.seededEstimated
		}
		delete(m.transfers, id)
	}
}

// UnregisterTransfer drops a transfer id (e.g. after CloseTransfer).
func (m *DebridMetrics) UnregisterTransfer(transferID string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	delete(m.transfers, strings.TrimSpace(transferID))
	m.mu.Unlock()
}

// HitRatePct returns hits/checks * 100, or 0 when no checks happened.
func HitRatePct(hits, checks int64) float64 {
	if checks <= 0 {
		return 0
	}
	return float64(hits) * 100 / float64(checks)
}

// Snapshot returns the current immutable view.
func (m *DebridMetrics) Snapshot() DebridMetricsSnapshot {
	if m == nil {
		return DebridMetricsSnapshot{Providers: map[string]DebridCounters{}}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out := DebridMetricsSnapshot{
		Global:           m.global,
		Providers:        make(map[string]DebridCounters, len(m.providers)),
		SessionGlobal:    m.sessionGlobal,
		SessionProviders: make(map[string]DebridCounters, len(m.sessionProviders)),
		LatencyMSLast:    make(map[string]int64, len(m.latencyLast)),
		LatencyMSRolling: make(map[string]float64, len(m.latencyRing)),
		RateLimitedUntil: make(map[string]int64, len(m.rateLimited)),
		LastAPIAt:        make(map[string]int64, len(m.lastAPIAt)),
		LastAPIErr:       make(map[string]string, len(m.lastAPIErr)),
		OpenTransferIDs:  make(map[string]bool, len(m.transfers)),
	}
	for k, v := range m.providers {
		out.Providers[k] = *v
	}
	for k, v := range m.sessionProviders {
		out.SessionProviders[k] = *v
	}
	for k, v := range m.latencyLast {
		out.LatencyMSLast[k] = v
	}
	for k, ring := range m.latencyRing {
		if len(ring) == 0 {
			continue
		}
		var sum int64
		for _, v := range ring {
			sum += v
		}
		out.LatencyMSRolling[k] = float64(sum) / float64(len(ring))
	}
	for k, v := range m.rateLimited {
		if v.After(m.now()) {
			out.RateLimitedUntil[k] = v.Unix()
		}
	}
	for k, v := range m.lastAPIAt {
		out.LastAPIAt[k] = v.Unix()
	}
	for k, v := range m.lastAPIErr {
		out.LastAPIErr[k] = v
	}
	for id, t := range m.transfers {
		out.OpenTransferIDs[id] = true
		out.BytesIngestedLive += t.maxDownloaded
	}
	return out
}

// Load merges persisted lifetime counters into the snapshot base.
func (m *DebridMetrics) Load(ctx context.Context, persister DebridMetricsPersister) error {
	if m == nil || persister == nil {
		return nil
	}
	rows, err := persister.LoadDebridStats(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, row := range rows {
		c := countersFromRow(row)
		if row.ScopeKey == "global" {
			m.global.add(c)
			continue
		}
		providerID := strings.TrimPrefix(row.ScopeKey, "provider:")
		if providerID == "" {
			providerID = row.ProviderID
		}
		m.providerCounters(providerID).add(c)
	}
	return nil
}

// Flush persists the deltas accumulated since the last flush.
func (m *DebridMetrics) Flush(ctx context.Context, persister DebridMetricsPersister) error {
	if m == nil || persister == nil {
		return nil
	}
	m.mu.Lock()
	rows := make([]library.DebridStatsRow, 0, len(m.pendingProviders)+1)
	if !countersEmpty(m.pendingGlobal) {
		rows = append(rows, rowFromCounters("global", "", m.pendingGlobal))
	}
	for id, c := range m.pendingProviders {
		if countersEmpty(*c) {
			continue
		}
		rows = append(rows, rowFromCounters("provider:"+id, id, *c))
	}
	m.pendingGlobal = DebridCounters{}
	m.pendingProviders = make(map[string]*DebridCounters)
	m.mu.Unlock()
	if len(rows) == 0 {
		return nil
	}
	if err := persister.AddDebridStats(ctx, rows); err != nil {
		m.mu.Lock()
		for _, row := range rows {
			if row.ScopeKey == "global" {
				m.pendingGlobal.add(countersFromRow(row))
				continue
			}
			m.pendingProvider(row.ProviderID).add(countersFromRow(row))
		}
		m.flushFailures++
		m.mu.Unlock()
		return err
	}
	return nil
}

func countersEmpty(c DebridCounters) bool { return c == DebridCounters{} }

func countersFromRow(r library.DebridStatsRow) DebridCounters {
	return DebridCounters{
		AvailabilityChecks: r.AvailabilityChecks, AvailabilityHits: r.AvailabilityHits,
		AvailabilityMisses: r.AvailabilityMisses, AvailabilityCacheMemory: r.AvailabilityCacheMemory,
		AvailabilityCacheSQLite: r.AvailabilityCacheSQLite, AvailabilityErrors: r.AvailabilityErrors,
		APICalls: r.APICalls, APIFailures: r.APIFailures, LatencyMSSum: r.LatencyMSSum,
		LatencySamples: r.LatencySamples, ErrAuth: r.ErrAuth, ErrRateLimited: r.ErrRateLimited,
		ErrUnavailable: r.ErrUnavailable, ErrNoCache: r.ErrNoCache, ErrOther: r.ErrOther,
		CloudSubmitted: r.CloudSubmitted, CloudReady: r.CloudReady, CloudFailed: r.CloudFailed,
		CloudCanceled: r.CloudCanceled, CloudDeleted: r.CloudDeleted, StreamsOpened: r.StreamsOpened,
		HandoffFailures: r.HandoffFailures, BytesIngested: r.BytesIngested,
		BytesSeededEstimated: r.BytesSeededEstimated,
	}
}

func rowFromCounters(scope, providerID string, c DebridCounters) library.DebridStatsRow {
	return library.DebridStatsRow{
		ScopeKey: scope, ProviderID: providerID,
		AvailabilityChecks: c.AvailabilityChecks, AvailabilityHits: c.AvailabilityHits,
		AvailabilityMisses: c.AvailabilityMisses, AvailabilityCacheMemory: c.AvailabilityCacheMemory,
		AvailabilityCacheSQLite: c.AvailabilityCacheSQLite, AvailabilityErrors: c.AvailabilityErrors,
		APICalls: c.APICalls, APIFailures: c.APIFailures, LatencyMSSum: c.LatencyMSSum,
		LatencySamples: c.LatencySamples, ErrAuth: c.ErrAuth, ErrRateLimited: c.ErrRateLimited,
		ErrUnavailable: c.ErrUnavailable, ErrNoCache: c.ErrNoCache, ErrOther: c.ErrOther,
		CloudSubmitted: c.CloudSubmitted, CloudReady: c.CloudReady, CloudFailed: c.CloudFailed,
		CloudCanceled: c.CloudCanceled, CloudDeleted: c.CloudDeleted, StreamsOpened: c.StreamsOpened,
		HandoffFailures: c.HandoffFailures, BytesIngested: c.BytesIngested,
		BytesSeededEstimated: c.BytesSeededEstimated,
	}
}

// RateLimitedUntil returns the provider cooldown deadline, if any.
func (m *DebridMetrics) RateLimitedUntil(providerID string) time.Time {
	if m == nil {
		return time.Time{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rateLimited[providerID]
}
