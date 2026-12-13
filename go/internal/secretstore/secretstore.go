// Package secretstore keeps user credentials (session keys, tokens) out of the
// settings file, the C-ABI payload, logs and diagnostics.
//
// The package is pure Go and has no knowledge of scrobbling: callers pass a
// stable key name and get a string back. Backends are selected at runtime
// (OS keyring first, an explicit-consent file fallback second) and are
// injectable so tests never touch the real keyring.
package secretstore

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
)

// Service is the keyring service name shared by every stored secret.
const Service = "org.peerpolis.music.scrobble"

// Stable secret keys. Callers must use these constants so a rename can never
// silently orphan an existing credential.
const (
	KeyLastFMSession       = "lastfm.session"
	KeyLastFMUserAPIKey    = "lastfm.user_api_key"
	KeyLastFMUserAPISecret = "lastfm.user_api_secret"
	KeyLastFMUserAccount   = "lastfm.user_account"
	KeyListenBrainzToken   = "listenbrainz.token"
)

// Errors are part of the contract: callers branch on them to pick UI states.
var (
	// ErrNotFound reports that no secret is stored under the key.
	ErrNotFound = errors.New("secret not found")
	// ErrUnavailable reports that no usable backend can persist a secret.
	ErrUnavailable = errors.New("secret store unavailable")
	// ErrNoConsent reports that the fallback needs explicit user consent.
	ErrNoConsent = errors.New("secret store file fallback requires consent")
	// ErrInsecureMode reports a fallback file readable by group/others.
	ErrInsecureMode = errors.New("secret store file permissions are too wide")
)

// Backend names reported to the UI. They are intentionally coarse: they never
// reveal a path or a secret value.
const (
	BackendSecretService = "secret_service"
	BackendWindowsCred   = "windows_credential_manager"
	BackendMacOSKeychain = "macos_keychain"
	BackendFile          = "file"
	BackendMemory        = "memory"
	BackendUnsupported   = "unsupported"
)

// Store is the minimal surface every backend implements.
type Store interface {
	Get(ctx context.Context, key string) (string, error)
	Put(ctx context.Context, key, value string) error
	Delete(ctx context.Context, key string) error
	// Backend reports a Backend* constant.
	Backend() string
	// Available reports whether the backend can currently serve Get/Put.
	Available(ctx context.Context) bool
}

// NormalizeKey trims and validates a key name so an empty or adversarial key
// can never reach a backend.
func NormalizeKey(key string) (string, error) {
	key = strings.TrimSpace(key)
	if key == "" {
		return "", errors.New("secret key must not be empty")
	}
	if len(key) > 96 {
		return "", errors.New("secret key is too long")
	}
	for _, r := range key {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
		default:
			return "", fmt.Errorf("secret key %q contains an unsupported character", key)
		}
	}
	return key, nil
}

// Memory is an in-memory Store for tests and for the "no backend at all" path.
// It never writes to disk.
type Memory struct {
	mu      sync.Mutex
	values  map[string]string
	unavail bool
	failGet error
	failPut error
	gets    int
	puts    int
	deletes int
}

// NewMemory returns an empty in-memory store.
func NewMemory() *Memory {
	return &Memory{values: make(map[string]string)}
}

// SetUnavailable forces Available to report false and every operation to fail.
func (m *Memory) SetUnavailable(v bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unavail = v
}

// FailGet forces Get to return err (nil clears the injection).
func (m *Memory) FailGet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failGet = err
}

// FailPut forces Put to return err (nil clears the injection).
func (m *Memory) FailPut(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.failPut = err
}

// Counts returns how many Get/Put/Delete calls were served.
func (m *Memory) Counts() (gets, puts, deletes int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.gets, m.puts, m.deletes
}

// Keys returns the stored keys in deterministic order.
func (m *Memory) Keys() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.values))
	for k := range m.values {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Get implements Store.
func (m *Memory) Get(ctx context.Context, key string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.gets++
	if m.unavail {
		return "", ErrUnavailable
	}
	if m.failGet != nil {
		return "", m.failGet
	}
	v, ok := m.values[key]
	if !ok {
		return "", ErrNotFound
	}
	return v, nil
}

// Put implements Store.
func (m *Memory) Put(ctx context.Context, key, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.puts++
	if m.unavail {
		return ErrUnavailable
	}
	if m.failPut != nil {
		return m.failPut
	}
	m.values[key] = value
	return nil
}

// Delete implements Store.
func (m *Memory) Delete(ctx context.Context, key string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deletes++
	if m.unavail {
		return ErrUnavailable
	}
	delete(m.values, key)
	return nil
}

// Backend implements Store.
func (m *Memory) Backend() string { return BackendMemory }

// Available implements Store.
func (m *Memory) Available(ctx context.Context) bool {
	if err := ctxErr(ctx); err != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return !m.unavail
}

func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}
