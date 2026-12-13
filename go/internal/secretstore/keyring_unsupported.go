//go:build !linux && !darwin && !windows && !freebsd && !openbsd && !netbsd && !dragonfly

package secretstore

import (
	"context"
	"runtime"
)

// Unsupported is the adapter used on platforms with no keyring integration yet
// (notably Android, where the OS Keystore exists but is not wired to the Go
// core). It never stores anything, so callers must fall back explicitly.
type Unsupported struct{}

// NewOSKeyring returns the unavailable adapter on unsupported platforms.
func NewOSKeyring() *Unsupported { return &Unsupported{} }

// Backend implements Store.
func (u *Unsupported) Backend() string { return BackendUnsupported }

// Available implements Store.
func (u *Unsupported) Available(ctx context.Context) bool { return false }

// Get implements Store.
func (u *Unsupported) Get(ctx context.Context, key string) (string, error) {
	return "", ErrUnavailable
}

// Put implements Store.
func (u *Unsupported) Put(ctx context.Context, key, value string) error {
	return ErrUnavailable
}

// Delete implements Store.
func (u *Unsupported) Delete(ctx context.Context, key string) error {
	return ErrUnavailable
}

// UnsupportedPlatform reports the GOOS so callers can explain the limitation.
func UnsupportedPlatform() string { return runtime.GOOS }
