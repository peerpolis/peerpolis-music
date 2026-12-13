package metadata

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/secretstore"
)

// ErrSecretsUnavailable reports that no secret backend could answer. Callers map
// it to the keyring_unavailable UI state instead of retrying blindly.
var ErrSecretsUnavailable = errors.New("scrobbling secret store is unavailable")

// LastFMCredentials is everything needed to sign a Last.fm call. Session is the
// user's session key; UserAPIKey/UserAPISecret are set only when the user supplied
// their own application credential instead of using the shipped one.
type LastFMCredentials struct {
	Session       string
	UserAPIKey    string
	UserAPISecret string
}

// Empty reports whether no Last.fm session is available.
func (c LastFMCredentials) Empty() bool { return strings.TrimSpace(c.Session) == "" }

// SigningCredential resolves which api_key/api_secret signs a call: the user's own
// credential wins over the shipped application credential for this installation.
func (c LastFMCredentials) SigningCredential(app AppCredential) (key, secret, source string) {
	if strings.TrimSpace(c.UserAPIKey) != "" && strings.TrimSpace(c.UserAPISecret) != "" {
		return strings.TrimSpace(c.UserAPIKey), strings.TrimSpace(c.UserAPISecret), AppCredentialSourceUser
	}
	return strings.TrimSpace(app.APIKey), strings.TrimSpace(app.APISecret), app.SourceOrNone()
}

// ScrobbleSecrets is the narrow read view the scrobbler and the auth flow need.
// Nothing else in the client can read a scrobbling credential.
type ScrobbleSecrets interface {
	LastFM(ctx context.Context) (LastFMCredentials, error)
	ListenBrainz(ctx context.Context) (string, error)
	// Invalidate drops any cached value; called after connect, disconnect or rotate.
	Invalidate()
}

// secretCacheTTL bounds how long a credential is cached in memory. A flush of 50
// rows must not perform 50 keyring round-trips, and a disconnect must be visible
// quickly even without an explicit Invalidate.
const secretCacheTTL = 60 * time.Second

// CachedSecrets wraps a secretstore.Store with a short-lived cache.
type CachedSecrets struct {
	store secretstore.Store
	ttl   time.Duration
	now   func() time.Time

	mu       sync.Mutex
	loadedAt time.Time
	loaded   bool
	lastFM   LastFMCredentials
	lbToken  string
}

// NewCachedSecrets returns a caching view over store.
func NewCachedSecrets(store secretstore.Store) *CachedSecrets {
	return &CachedSecrets{store: store, ttl: secretCacheTTL, now: time.Now}
}

// WithTTL overrides the cache lifetime (tests use a long or zero TTL).
func (c *CachedSecrets) WithTTL(ttl time.Duration) *CachedSecrets {
	if c == nil {
		return c
	}
	c.ttl = ttl
	return c
}

// WithClock overrides the clock (tests).
func (c *CachedSecrets) WithClock(now func() time.Time) *CachedSecrets {
	if c == nil || now == nil {
		return c
	}
	c.now = now
	return c
}

// Invalidate implements ScrobbleSecrets.
func (c *CachedSecrets) Invalidate() {
	if c == nil {
		return
	}
	c.mu.Lock()
	c.loaded = false
	c.lastFM = LastFMCredentials{}
	c.lbToken = ""
	c.mu.Unlock()
}

func (c *CachedSecrets) fresh(now time.Time) bool {
	return c.loaded && c.ttl > 0 && now.Sub(c.loadedAt) < c.ttl
}

func (c *CachedSecrets) load(ctx context.Context) error {
	if c == nil || c.store == nil {
		return ErrSecretsUnavailable
	}
	session, err := c.store.Get(ctx, secretstore.KeyLastFMSession)
	if err != nil && !errors.Is(err, secretstore.ErrNotFound) {
		if errors.Is(err, secretstore.ErrNoConsent) || errors.Is(err, secretstore.ErrUnavailable) ||
			errors.Is(err, secretstore.ErrInsecureMode) {
			return fmt.Errorf("%w: %v", ErrSecretsUnavailable, err)
		}
		return err
	}
	userKey, keyErr := c.store.Get(ctx, secretstore.KeyLastFMUserAPIKey)
	if keyErr != nil && !errors.Is(keyErr, secretstore.ErrNotFound) && !errors.Is(keyErr, secretstore.ErrNoConsent) {
		return keyErr
	}
	userSecret, secretErr := c.store.Get(ctx, secretstore.KeyLastFMUserAPISecret)
	if secretErr != nil && !errors.Is(secretErr, secretstore.ErrNotFound) && !errors.Is(secretErr, secretstore.ErrNoConsent) {
		return secretErr
	}
	token, lbErr := c.store.Get(ctx, secretstore.KeyListenBrainzToken)
	if lbErr != nil && !errors.Is(lbErr, secretstore.ErrNotFound) && !errors.Is(lbErr, secretstore.ErrNoConsent) &&
		!errors.Is(lbErr, secretstore.ErrUnavailable) && !errors.Is(lbErr, secretstore.ErrInsecureMode) {
		return lbErr
	}

	c.mu.Lock()
	c.lastFM = LastFMCredentials{
		Session:       strings.TrimSpace(session),
		UserAPIKey:    strings.TrimSpace(userKey),
		UserAPISecret: strings.TrimSpace(userSecret),
	}
	c.lbToken = strings.TrimSpace(token)
	c.loadedAt = c.now()
	c.loaded = true
	c.mu.Unlock()
	return nil
}

// LastFM implements ScrobbleSecrets.
func (c *CachedSecrets) LastFM(ctx context.Context) (LastFMCredentials, error) {
	if c == nil {
		return LastFMCredentials{}, ErrSecretsUnavailable
	}
	c.mu.Lock()
	if c.fresh(c.now()) {
		creds := c.lastFM
		c.mu.Unlock()
		return creds, nil
	}
	c.mu.Unlock()
	if err := c.load(ctx); err != nil {
		return LastFMCredentials{}, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lastFM, nil
}

// ListenBrainz implements ScrobbleSecrets.
func (c *CachedSecrets) ListenBrainz(ctx context.Context) (string, error) {
	if c == nil {
		return "", ErrSecretsUnavailable
	}
	c.mu.Lock()
	if c.fresh(c.now()) {
		token := c.lbToken
		c.mu.Unlock()
		return token, nil
	}
	c.mu.Unlock()
	if err := c.load(ctx); err != nil {
		return "", err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.lbToken, nil
}

// StaticSecrets is a fixed in-memory ScrobbleSecrets used by tests and by callers
// that already hold a credential in memory (for example a migration in progress).
type StaticSecrets struct {
	mu     sync.Mutex
	lastFM LastFMCredentials
	lb     string
	err    error
}

// NewStaticSecrets returns a StaticSecrets with the provided values.
func NewStaticSecrets(lastFM LastFMCredentials, listenBrainzToken string) *StaticSecrets {
	return &StaticSecrets{lastFM: lastFM, lb: listenBrainzToken}
}

// WithError makes every read fail with err.
func (s *StaticSecrets) WithError(err error) *StaticSecrets {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.err = err
	return s
}

// SetLastFM replaces the stored Last.fm credentials.
func (s *StaticSecrets) SetLastFM(creds LastFMCredentials) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lastFM = creds
}

// SetListenBrainz replaces the stored ListenBrainz token.
func (s *StaticSecrets) SetListenBrainz(token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lb = token
}

// LastFM implements ScrobbleSecrets.
func (s *StaticSecrets) LastFM(ctx context.Context) (LastFMCredentials, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return LastFMCredentials{}, s.err
	}
	return s.lastFM, nil
}

// ListenBrainz implements ScrobbleSecrets.
func (s *StaticSecrets) ListenBrainz(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return "", s.err
	}
	return s.lb, nil
}

// Invalidate implements ScrobbleSecrets (no-op: values are set explicitly).
func (s *StaticSecrets) Invalidate() {}
