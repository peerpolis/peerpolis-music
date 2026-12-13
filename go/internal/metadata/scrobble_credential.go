package metadata

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Credential sources reported by scrobble.status. Every value is safe to show:
// it names where the application credential came from, never the credential.
const (
	AppCredentialSourceBuild        = "build"
	AppCredentialSourceOperatorFile = "operator_file"
	AppCredentialSourceUser         = "user"
	AppCredentialSourceNone         = "none"
)

// appCredentialFileName is the operator-provisioned credential document. It lives
// next to settings.json so a self-hoster, a distributor or a packaging post-install
// hook can provision the application credential without patching the binary.
const appCredentialFileName = "scrobble-app-credential.json"

// The build-injected credential. Both variables stay empty in any plain
// `go build`/`go test`; release tooling injects them with
//
//	-ldflags "-X .../metadata.appCredentialAPIKey=$PEERPOLIS_LASTFM_API_KEY \
//	          -X .../metadata.appCredentialAPISecret=$PEERPOLIS_LASTFM_API_SECRET"
//
// The value is a *public client identifier*: Last.fm's desktop flow requires the
// application secret in every installation to sign auth.getToken/auth.getSession,
// so its secrecy is not a security boundary. It is still never committed, logged
// or returned through the ABI (see docs/scrobbling-credential-runbook.md).
var (
	appCredentialAPIKey    string
	appCredentialAPISecret string
)

// AppCredential is the Last.fm application credential used to sign API calls.
type AppCredential struct {
	APIKey    string
	APISecret string
	Source    string
}

// Present reports whether a usable credential is configured.
func (c AppCredential) Present() bool {
	return strings.TrimSpace(c.APIKey) != "" && strings.TrimSpace(c.APISecret) != ""
}

// SourceOrNone normalizes the source for the status payload.
func (c AppCredential) SourceOrNone() string {
	if !c.Present() {
		return AppCredentialSourceNone
	}
	if strings.TrimSpace(c.Source) == "" {
		return AppCredentialSourceBuild
	}
	return c.Source
}

// KeyHint returns the last four characters of the API key. The API key is sent in
// the authorization URL and is not secret; the secret is never hinted.
func (c AppCredential) KeyHint() string {
	key := strings.TrimSpace(c.APIKey)
	if len(key) < 8 {
		return ""
	}
	return key[len(key)-4:]
}

type appCredentialFile struct {
	APIKey    string `json:"api_key"`
	APISecret string `json:"api_secret"`
	Owner     string `json:"owner,omitempty"`
	IssuedAt  string `json:"issued_at,omitempty"`
}

// ResolveAppCredential resolves the application credential used to sign Last.fm
// calls. Precedence: build-injected variables, then the operator file, then none.
// A malformed or too-permissive operator file is an error, never a silent skip:
// a mis-packaged credential must fail loudly during provisioning, not as an
// "Invalid API key" (error 10) on every scrobble.
func ResolveAppCredential(configDir string) (AppCredential, error) {
	if key, secret := strings.TrimSpace(appCredentialAPIKey), strings.TrimSpace(appCredentialAPISecret); key != "" || secret != "" {
		if !isLastFMHex32(key) || !isLastFMHex32(secret) {
			return AppCredential{}, errors.New("build-injected Last.fm credential is not 32 hex characters")
		}
		return AppCredential{APIKey: key, APISecret: secret, Source: AppCredentialSourceBuild}, nil
	}

	dir := strings.TrimSpace(configDir)
	if dir == "" {
		return AppCredential{Source: AppCredentialSourceNone}, nil
	}
	path := filepath.Join(dir, appCredentialFileName)
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return AppCredential{Source: AppCredentialSourceNone}, nil
		}
		return AppCredential{}, fmt.Errorf("stat %s: %w", appCredentialFileName, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return AppCredential{}, fmt.Errorf("%s must be mode 0600 (found %o)", appCredentialFileName, info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return AppCredential{}, fmt.Errorf("read %s: %w", appCredentialFileName, err)
	}
	var doc appCredentialFile
	if err := json.Unmarshal(raw, &doc); err != nil {
		return AppCredential{}, fmt.Errorf("parse %s: %w", appCredentialFileName, err)
	}
	key, secret := strings.TrimSpace(doc.APIKey), strings.TrimSpace(doc.APISecret)
	if !isLastFMHex32(key) || !isLastFMHex32(secret) {
		return AppCredential{}, fmt.Errorf("%s must contain 32-hex api_key and api_secret", appCredentialFileName)
	}
	return AppCredential{APIKey: key, APISecret: secret, Source: AppCredentialSourceOperatorFile}, nil
}

// isLastFMHex32 reports whether v is the 32-character lowercase/uppercase hex
// shape Last.fm uses for API keys, secrets, tokens and session keys.
func isLastFMHex32(v string) bool {
	v = strings.TrimSpace(v)
	if len(v) != 32 {
		return false
	}
	for _, r := range v {
		switch {
		case r >= '0' && r <= '9', r >= 'a' && r <= 'f', r >= 'A' && r <= 'F':
		default:
			return false
		}
	}
	return true
}
