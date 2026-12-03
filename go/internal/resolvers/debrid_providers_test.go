package resolvers

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGenericDebridAdapterAccountAvailabilityAndResolve(t *testing.T) {
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	var availabilityCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer test-token" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/account":
			_ = json.NewEncoder(w).Encode(map[string]any{"label": "user@example", "plan": "premium", "expires_at_unix": 123})
		case "/availability":
			availabilityCalls++
			hashes := strings.Split(r.URL.Query().Get("hashes"), ",")
			results := map[string]any{}
			for _, h := range hashes {
				results[h] = map[string]any{"cached": true, "files": []map[string]any{{"index": 0, "path": "Album/01 - Track.flac", "size": 1000}}}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"results": results})
		case "/resolve":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"url":        "https://cdn.example/d/secret/file.flac",
				"size_bytes": 1000,
				"mime_type":  "audio/flac",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	p, err := NewDebridProvider(DebridProviderConfig{ID: "gen", Kind: "generic", Name: "Generic", BaseURL: srv.URL, Token: "test-token"})
	if err != nil || p == nil {
		t.Fatalf("provider: %v", err)
	}
	account, err := p.TestAccount(context.Background())
	if err != nil || account.Label != "user@example" || account.Plan != "premium" {
		t.Fatalf("account = %+v err=%v", account, err)
	}
	h1 := strings.Repeat("a", 40)
	h2 := strings.Repeat("b", 40)
	av, err := p.CheckAvailability(context.Background(), []string{h1, h2})
	if err != nil {
		t.Fatalf("availability: %v", err)
	}
	if len(av) != 2 || !av[h1].Cached || !av[h2].Cached {
		t.Fatalf("availability = %+v", av)
	}
	if availabilityCalls != 1 {
		t.Fatalf("expected one batched availability call, got %d", availabilityCalls)
	}
	link, err := p.ResolveLink(context.Background(), DebridLinkRequest{
		InfoHashV1: h1, FilePath: "Album/01 - Track.flac", SizeBytes: 1000, FileIndex: 0,
	})
	if err != nil || !strings.Contains(link.URL, "cdn.example") {
		t.Fatalf("link = %+v err=%v", link, err)
	}
}

func TestDebridProviderAuthAndURLValidation(t *testing.T) {
	t.Setenv("PEERPOLIS_MUSIC_ALLOW_LOOPBACK_DEBRID", "1")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer srv.Close()
	p, err := NewDebridProvider(DebridProviderConfig{ID: "gen", Kind: "generic", BaseURL: srv.URL, Token: "bad"})
	if err != nil || p == nil {
		t.Fatalf("provider: %v", err)
	}
	if _, err := p.TestAccount(context.Background()); err != ErrDebridAuth {
		t.Fatalf("expected ErrDebridAuth, got %v", err)
	}
	if err := ValidateProviderBaseURL("http://provider.example/api"); err == nil {
		t.Fatal("plain http to a non-loopback host must be rejected")
	}
	if err := ValidateProviderBaseURL("https://user:pass@provider.example/api"); err == nil {
		t.Fatal("credentials in base_url must be rejected")
	}
	if err := ValidateProviderBaseURL("https://provider.example/api?token=x"); err == nil {
		t.Fatal("query strings in base_url must be rejected")
	}
}

type fakeDebridProvider struct {
	cached bool
}

func (f *fakeDebridProvider) ID() string                 { return "fake-rd" }
func (f *fakeDebridProvider) Kind() string               { return "realdebrid" }
func (f *fakeDebridProvider) Name() string               { return "Fake RD" }
func (f *fakeDebridProvider) Priority() int              { return 10 }
func (f *fakeDebridProvider) SupportsInstantCheck() bool { return true }
func (f *fakeDebridProvider) SupportsPerFileLink() bool  { return true }
func (f *fakeDebridProvider) CheckAvailability(_ context.Context, hashes []string) (map[string]DebridAvailability, error) {
	out := map[string]DebridAvailability{}
	for _, h := range hashes {
		out[h] = DebridAvailability{Cached: f.cached}
	}
	return out, nil
}
func (f *fakeDebridProvider) ResolveLink(context.Context, DebridLinkRequest) (DebridLink, error) {
	return DebridLink{}, ErrDebridNoCache
}
func (f *fakeDebridProvider) TestAccount(context.Context) (DebridAccount, error) {
	return DebridAccount{Label: "ok"}, nil
}

func TestDebridEnrichMarksAndPromotesCachedCandidates(t *testing.T) {
	reg, err := NewDebridProviderRegistry(nil)
	if err != nil {
		t.Fatalf("registry: %v", err)
	}
	reg = &DebridProviderRegistry{providers: []DebridProvider{&fakeDebridProvider{cached: true}}}
	svc := NewDebridService(nil, NewTrackMatcher())
	svc.SetRegistry(reg)

	hash := strings.Repeat("c", 40)
	candidates := []StreamCandidate{
		{Tier: TierExternal, CandidateID: "swarm", InfoHash: hash, RelevanceTier: 2, Score: 90},
		{Tier: TierExternal, CandidateID: "other", InfoHash: strings.Repeat("d", 40), RelevanceTier: 2, Score: 80},
	}
	enriched := svc.Enrich(context.Background(), candidates)
	if enriched[0].Delivery != DeliveryDebrid || enriched[0].DebridStatus != DebridStatusCached {
		t.Fatalf("cached candidate not marked: %+v", enriched[0])
	}
	if enriched[0].DebridProviderID != "fake-rd" {
		t.Fatalf("provider id = %q", enriched[0].DebridProviderID)
	}

	ranked := []StreamCandidate{
		{Tier: TierExternal, Delivery: DeliverySwarm, RelevanceTier: 2, Score: 100},
		{Tier: TierExternal, Delivery: DeliveryDebrid, RelevanceTier: 2, Score: 50},
	}
	rankCandidates(ranked, true, true)
	if ranked[0].Delivery != DeliveryDebrid {
		t.Fatalf("debrid candidate should rank first at equal relevance: %+v", ranked)
	}
	rankCandidates(ranked, true, false)
	if ranked[0].Delivery != DeliverySwarm {
		t.Fatalf("with promotion disabled, score should win: %+v", ranked)
	}
}
