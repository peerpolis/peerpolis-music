# Scrobbling credential runbook (UI Milestone 79)

This runbook is for whoever **distributes** PeerPolis Music (release manager, packager,
self-hoster). It covers provisioning the Last.fm application credential, rotating it,
reacting to a suspension, and proving that no credential leaks.

The user-facing flow is documented in `SPEC.md` §8 (UI M79). This file is the operator
side of it.

---

## 1. What the credential is (and is not)

* It is the `api_key` + `api_secret` pair of a **Last.fm API account** registered at
  <https://www.last.fm/api/account/create>.
* It is a **public-client identifier**. Last.fm's desktop authorization flow signs
  `auth.getToken` and `auth.getSession` with `api_secret`, so every installation must
  hold the secret to connect a user at all. Its secrecy is therefore not a security
  boundary; the per-user `session_key` is. A leaked credential does **not** expose any
  user's account or listening history — it allows impersonating the application,
  spending the shared request budget, and getting the application suspended.
* It is **scrobbling-only**. Do not route the `metadata.lastfm` provider through it:
  non-scrobbling API use is a separate question in the Last.fm terms.

## 2. Provisioning

Two supported paths, resolved at startup in this order:

### 2.1 Release injection (official builds)

```bash
export PEERPOLIS_LASTFM_API_KEY=<32 hex>
export PEERPOLIS_LASTFM_API_SECRET=<32 hex>
make core-lib      # passes -ldflags "-X .../metadata.appCredentialAPIKey=... ..."
```

Values are never written to the repository, `settings.json`, CI logs or the changelog.
The release notes must state that the build carries a Last.fm application credential and
name its owner.

### 2.2 Operator file (self-hosted builds, distributors)

```bash
install -d -m 0700 ~/.config/org.peerpolis.music
install -m 0600 /dev/stdin ~/.config/org.peerpolis.music/scrobble-app-credential.json <<'JSON'
{
  "api_key": "<32 hex>",
  "api_secret": "<32 hex>",
  "owner": "who owns the Last.fm API account",
  "issued_at": "2026-12-12"
}
JSON
```

The client **refuses** the file when its mode is wider than `0600` and reports
`lastfm.credential.state = invalid`; that is deliberate so a mis-packaged credential
fails during provisioning instead of in the field.

### 2.3 No credential (source builds, forks)

Nothing to do. `scrobble.status` reports `lastfm.state = credential_missing`, the UI
explains it, and users can either paste their own API key (stored in the keyring) or use
ListenBrainz, which needs no application credential.

## 3. Health checks

From Debug Mode (`settings.get` / any console that can call the core):

| Command | Look for |
| --- | --- |
| `scrobble.status` | `lastfm.state`, `lastfm.credential.source` (`build`/`operator_file`/`user`), `lastfm.credential.state` (`ok`/`invalid`/`suspended`/`missing`), `keyring.backend`, `request_budget.requests` |
| `scrobble.flush` | `batches`, `sent`, `retried`, `ignored`, `deferred_reason` |
| `diagnostics.bundle.preview` | `scrobble_auth` block: state, credential source/state, secret backend — **never** a credential value or the account name |

Budget: the Last.fm terms cap an API account at **2 req/s averaged over 5 minutes and
50,000 requests per calendar month**, aggregated across every key the owner controls. A
batch of up to 50 scrobbles costs one request, so normal listening is a few requests per
hour, not one per track.

## 4. Rotation

Rotation is an incident action, not routine, because **every user must re-authorize**.

1. Register a new Last.fm API account (or ask Last.fm to restore the suspended one).
2. Provision the new pair (release injection or operator file) and ship a release.
3. On the next start, `auth.getSession` answers error `9` for every stored session
   (sessions are account-specific), so `scrobble.status` moves to `expired`, retries stop
   and the queue is kept.
4. Users reconnect with one click. Their queued plays are delivered afterwards.

## 5. Suspension or revocation by Last.fm (errors 10/13/26)

1. **Detect:** `lastfm.state` becomes `suspended` (error 26) or `invalid` (errors
   10/13), the panel shows a terminal banner, and Last.fm flushing stops without a retry
   storm. Library, playback, history, ListenBrainz and the queue are unaffected.
2. **Contain:** do not ship a build that keeps retrying. The state is terminal by design.
3. **Recover:** prescribe a new credential per §4, or ship a build with **no** credential
   so the panel degrades to the user-key/ListenBrainz path instead of stranding users.
4. **Communicate:** the copy must say the application credential is unavailable — never
   that the user's account was compromised.

## 6. What must never appear in a log or artifact

* `api_secret`, a session key, a ListenBrainz user token, or an authorization token
  (`auth_url` contains one; it is never logged).
* The Last.fm username is not a credential but is PII: the diagnostics bundle intentionally
  omits it.

`TestM79ScrobbleRedaction`, `TestM79FlushResultJSONHasNoSecrets` and the diagnostics
assertions in `TestM79ScrobbleAuthCommandsWithoutCredential` fail the build if a
credential value reaches a payload.

## 7. Terms checklist before shipping a credentialed build

* [ ] The API account owner is a named person/entity that accepts the terms.
* [ ] Written clarification is on file about the Pro-account requirement for scrobbling
      (the terms exempt scrobbling in the introduction and appear to require Pro in the
      summary — resolve this with `partners@last.fm` before general distribution).
* [ ] The build attributes Last.fm where the API is used ("Scrobbled with Last.fm").
* [ ] The release notes mention the credential and the revocation path
      (<https://www.last.fm/settings/applications>).
* [ ] The monthly request budget is monitored; the trigger list in `SPEC.md` (UI M79) is
      re-read when usage grows.
