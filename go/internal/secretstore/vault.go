package secretstore

import (
	"context"
	"errors"
	"strings"
)

// Status is the safe, secret-free projection reported to the UI.
type Status struct {
	Backend             string `json:"backend"`
	Available           bool   `json:"available"`
	FileFallbackConsent bool   `json:"file_fallback_consent"`
}

// Vault picks the effective backend for every operation:
//
//  1. the OS keyring when it answers;
//  2. the 0600 file when the user explicitly consented to it;
//  3. otherwise every write fails with ErrNoConsent / ErrUnavailable so the
//     caller can explain the situation instead of dropping a credential.
//
// Reads fall through to the file even when the keyring is available, so a
// credential stored before a desktop upgrade is never lost.
type Vault struct {
	primary  Store
	fallback Store
	consent  func() bool
}

// VaultOptions wires the backends. Primary is normally NewOSKeyring and
// Fallback is NewFileBackend; both are injectable for tests.
type VaultOptions struct {
	Primary  Store
	Fallback Store
	Consent  func() bool
}

// NewVault returns a Vault with the provided backends.
func NewVault(opts VaultOptions) *Vault {
	if opts.Primary == nil {
		opts.Primary = NewOSKeyring()
	}
	if opts.Consent == nil {
		opts.Consent = func() bool { return false }
	}
	return &Vault{primary: opts.Primary, fallback: opts.Fallback, consent: opts.Consent}
}

func (v *Vault) consented() bool {
	if v == nil || v.consent == nil {
		return false
	}
	return v.consent()
}

func (v *Vault) primaryAvailable(ctx context.Context) bool {
	return v != nil && v.primary != nil && v.primary.Available(ctx)
}

// Get implements Store.
func (v *Vault) Get(ctx context.Context, key string) (string, error) {
	if v == nil {
		return "", ErrUnavailable
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return "", err
	}
	if v.primaryAvailable(ctx) {
		value, getErr := v.primary.Get(ctx, key)
		if getErr == nil {
			return value, nil
		}
		if !errors.Is(getErr, ErrNotFound) && !errors.Is(getErr, ErrUnavailable) {
			return "", getErr
		}
	}
	if v.fallback != nil && v.consented() {
		value, getErr := v.fallback.Get(ctx, key)
		if getErr == nil {
			// Promote to the keyring when it came back to life, so the weaker
			// backend stops being the copy of record.
			if v.primaryAvailable(ctx) {
				if putErr := v.primary.Put(ctx, key, value); putErr == nil {
					_ = v.fallback.Delete(ctx, key)
				}
			}
			return value, nil
		}
		if !errors.Is(getErr, ErrNotFound) {
			return "", getErr
		}
	}
	return "", ErrNotFound
}

// Put implements Store.
func (v *Vault) Put(ctx context.Context, key, value string) error {
	if v == nil {
		return ErrUnavailable
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	if v.primaryAvailable(ctx) {
		if putErr := v.primary.Put(ctx, key, value); putErr == nil {
			if v.fallback != nil {
				_ = v.fallback.Delete(ctx, key)
			}
			return nil
		} else if !errors.Is(putErr, ErrUnavailable) && !errors.Is(putErr, ErrNotFound) {
			return putErr
		}
		// The keyring answered a probe but failed the write: fall through to the
		// consented file backend instead of losing the credential.
	}
	if v.fallback != nil && v.consented() {
		return v.fallback.Put(ctx, key, value)
	}
	if strings.TrimSpace(v.fallbackPathHint()) != "" && v.fallback != nil {
		return ErrNoConsent
	}
	return ErrUnavailable
}

// Delete implements Store.
func (v *Vault) Delete(ctx context.Context, key string) error {
	if v == nil {
		return ErrUnavailable
	}
	key, err := NormalizeKey(key)
	if err != nil {
		return err
	}
	var firstErr error
	succeeded := false
	attempted := false
	if v.primary != nil {
		if delErr := v.primary.Delete(ctx, key); delErr == nil || errors.Is(delErr, ErrNotFound) {
			succeeded = true
			attempted = true
		} else if !errors.Is(delErr, ErrUnavailable) {
			attempted = true
			if firstErr == nil {
				firstErr = delErr
			}
		}
	}
	if v.fallback != nil && v.consented() {
		attempted = true
		if delErr := v.fallback.Delete(ctx, key); delErr == nil || errors.Is(delErr, ErrNotFound) {
			succeeded = true
		} else if firstErr == nil {
			firstErr = delErr
		}
	}
	if succeeded {
		return nil
	}
	if !attempted {
		return ErrUnavailable
	}
	return firstErr
}

// DeleteAll removes every scrobbling secret this client owns.
func (v *Vault) DeleteAll(ctx context.Context) error {
	keys := []string{
		KeyLastFMSession,
		KeyLastFMUserAPIKey,
		KeyLastFMUserAPISecret,
		KeyLastFMUserAccount,
		KeyListenBrainzToken,
	}
	var firstErr error
	for _, key := range keys {
		if err := v.Delete(ctx, key); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Backend implements Store. It reports the backend that would serve a write.
func (v *Vault) Backend() string {
	ctx := context.Background()
	if v.primaryAvailable(ctx) {
		return v.primary.Backend()
	}
	if v.fallback != nil && v.consented() {
		return v.fallback.Backend()
	}
	if v.primary != nil {
		return v.primary.Backend()
	}
	return BackendUnsupported
}

// Available implements Store.
func (v *Vault) Available(ctx context.Context) bool {
	if v == nil {
		return false
	}
	return v.primaryAvailable(ctx) || (v.fallback != nil && v.consented())
}

// Status returns the safe projection used by scrobble.status.
func (v *Vault) Status(ctx context.Context) Status {
	if v == nil {
		return Status{Backend: BackendUnsupported}
	}
	return Status{
		Backend:             v.Backend(),
		Available:           v.Available(ctx),
		FileFallbackConsent: v.consented(),
	}
}

func (v *Vault) fallbackPathHint() string {
	if v == nil || v.fallback == nil {
		return ""
	}
	return v.fallback.Backend()
}

// Resolve builds the production vault for a config directory.
func Resolve(configDir string, consent func() bool) *Vault {
	return NewVault(VaultOptions{
		Primary:  NewOSKeyring(),
		Fallback: NewFileBackend(configDir),
		Consent:  consent,
	})
}
