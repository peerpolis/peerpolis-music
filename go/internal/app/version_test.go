package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/peerpolis/peerpolis-music/go/internal/metadata"
	"github.com/peerpolis/peerpolis-music/go/internal/version"
)

func TestVersionSurfacesAndABIIndependence(t *testing.T) {
	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)
	startRes, err := router.Start(context.Background())
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	if startRes.Version != version.Version {
		t.Fatalf("StartResult.Version = %q, want %q", startRes.Version, version.Version)
	}
	if startRes.ABIVersion != 1 || ABIVersion != 1 {
		t.Fatalf("ABIVersion must stay 1 independent of program version, got start=%d const=%d", startRes.ABIVersion, ABIVersion)
	}

	rawPing := router.Call(context.Background(), "core.ping", []byte(`{"message":"ver-check"}`))
	var pingEnv struct {
		OK   bool       `json:"ok"`
		Data PingResult `json:"data"`
	}
	if err := json.Unmarshal(rawPing, &pingEnv); err != nil || !pingEnv.OK {
		t.Fatalf("core.ping failed: err=%v raw=%s", err, string(rawPing))
	}
	if pingEnv.Data.Version != version.Version {
		t.Fatalf("PingResult.Version = %q, want %q", pingEnv.Data.Version, version.Version)
	}

	rawVer := router.Call(context.Background(), "core.version", nil)
	var verEnv struct {
		OK   bool          `json:"ok"`
		Data VersionResult `json:"data"`
	}
	if err := json.Unmarshal(rawVer, &verEnv); err != nil || !verEnv.OK {
		t.Fatalf("core.version failed: err=%v raw=%s", err, string(rawVer))
	}
	if verEnv.Data.Version != version.Version {
		t.Fatalf("VersionResult.Version = %q, want %q", verEnv.Data.Version, version.Version)
	}
	if verEnv.Data.ABIVersion != 1 {
		t.Fatalf("VersionResult.ABIVersion = %d, want 1", verEnv.Data.ABIVersion)
	}
	if verEnv.Data.Version == fmt.Sprintf("%d", verEnv.Data.ABIVersion) {
		t.Fatalf("program version must not be conflated with ABIVersion")
	}
}

func TestRouterAddonInstallSendsBareUserAgent(t *testing.T) {
	var (
		mu sync.Mutex
		ua string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		ua = r.Header.Get("User-Agent")
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"org.example.ua","name":"UA Test","version":"1.0.0","resources":["stream"],"types":["track"]}`))
	}))
	defer srv.Close()

	router := NewRouter(isolatedConfig(t, metadata.Endpoints{}), nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("Start failed: %v", err)
	}
	defer router.Stop()

	reqBody := fmt.Sprintf(`{"manifest_url":%q}`, srv.URL+"/manifest.json")
	raw := router.Call(context.Background(), "addons.http.install", []byte(reqBody))
	var env Envelope
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("addons.http.install failed: err=%v raw=%s", err, string(raw))
	}

	mu.Lock()
	gotUA := ua
	mu.Unlock()

	wantUA := metadata.DefaultUserAgent(version.Release())
	if gotUA != wantUA {
		t.Fatalf("User-Agent = %q, want %q", gotUA, wantUA)
	}
	if strings.Contains(gotUA, "+dev") || strings.Contains(gotUA, "-dev") {
		t.Fatalf("User-Agent must never carry dev suffix, got %q", gotUA)
	}
}
