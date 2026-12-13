//go:build linux || darwin || windows || freebsd || openbsd || netbsd || dragonfly

package secretstore

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"sync"
	"time"

	keyring "github.com/zalando/go-keyring"
)

// keyringTimeout bounds a single keyring operation. The Secret Service daemon
// can block indefinitely (locked collection, unanswered prompt); a UI command
// must never hang on it.
const keyringTimeout = 5 * time.Second

// probeTTL is how long an availability probe result is reused.
const probeTTL = 30 * time.Second

// OSKeyring stores secrets in the platform keyring:
//   - Linux/BSD: Secret Service (GNOME Keyring / KWallet) over D-Bus.
//   - Windows: Credential Manager.
//   - macOS: the system Keychain.
//
// The adapter is pure Go (no CGo) so it builds under CGO_ENABLED=0.
type OSKeyring struct {
	mu        sync.Mutex
	probed    bool
	probedAt  time.Time
	available bool
}

// NewOSKeyring returns the platform keyring adapter.
func NewOSKeyring() *OSKeyring { return &OSKeyring{} }

func (k *OSKeyring) name() string {
	switch runtime.GOOS {
	case "windows":
		return BackendWindowsCred
	case "darwin":
		return BackendMacOSKeychain
	default:
		return BackendSecretService
	}
}

// Backend implements Store.
func (k *OSKeyring) Backend() string { return k.name() }

// Available implements Store. It probes with a read of a sentinel key and
// treats "not found" as success, because that is a reachable, empty store.
func (k *OSKeyring) Available(ctx context.Context) bool {
	if err := ctxErr(ctx); err != nil {
		return false
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.probed && time.Since(k.probedAt) < probeTTL {
		return k.available
	}
	_, err := k.withTimeout(func() (string, error) {
		return keyring.Get(Service, "__availability__")
	})
	k.probed = true
	k.probedAt = time.Now()
	k.available = err == nil || errors.Is(err, keyring.ErrNotFound)
	return k.available
}

// Get implements Store.
func (k *OSKeyring) Get(ctx context.Context, key string) (string, error) {
	if err := ctxErr(ctx); err != nil {
		return "", err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return "", err
	}
	value, err := k.withTimeout(func() (string, error) {
		return keyring.Get(Service, key)
	})
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return value, nil
}

// Put implements Store.
func (k *OSKeyring) Put(ctx context.Context, key, value string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	if strings.TrimSpace(value) == "" {
		return errors.New("secret value must not be empty")
	}
	if _, err := k.withTimeout(func() (string, error) {
		return "", keyring.Set(Service, key, value)
	}); err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	k.markAvailable(true)
	return nil
}

// Delete implements Store.
func (k *OSKeyring) Delete(ctx context.Context, key string) error {
	if err := ctxErr(ctx); err != nil {
		return err
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	if _, err := k.withTimeout(func() (string, error) {
		return "", keyring.Delete(Service, key)
	}); err != nil {
		if errors.Is(err, keyring.ErrNotFound) {
			return nil
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return nil
}

func (k *OSKeyring) markAvailable(v bool) {
	k.mu.Lock()
	k.probed = true
	k.probedAt = time.Now()
	k.available = v
	k.mu.Unlock()
}

// withTimeout runs op on its own goroutine so a wedged D-Bus connection cannot
// block a core command. A wedged call leaks one goroutine until the keyring
// responds; that is preferable to freezing the settings screen.
func (k *OSKeyring) withTimeout(op func() (string, error)) (string, error) {
	type result struct {
		value string
		err   error
	}
	done := make(chan result, 1)
	go func() {
		v, err := op()
		done <- result{value: v, err: err}
	}()
	select {
	case r := <-done:
		return r.value, r.err
	case <-time.After(keyringTimeout):
		return "", errors.New("keyring operation timed out")
	}
}
