package app

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// TestM26_1LifecycleCancelabilityProbe verifies the status projection reports
// whether the connected daemon exposes Core M18.1 cancellation.
func TestM26_1LifecycleCancelabilityProbe(t *testing.T) {
	t.Parallel()
	supported := &m26SourceMockServer{}
	mgr, _, _ := newM26SourceTestManager(t, supported)
	if !mgr.status(context.Background()).RequestsCancelable {
		t.Fatal("daemon exposing ListDebridSourceRequests must be cancelable")
	}

	unsupported := &m26SourceMockServer{listErr: status.Error(codes.Unimplemented, "not implemented")}
	mgr2, _, _ := newM26SourceTestManager(t, unsupported)
	if mgr2.status(context.Background()).RequestsCancelable {
		t.Fatal("legacy daemon must keep the local-only stop-waiting action")
	}
}

// TestM26_1HydrationRestoresRequestsAndOwnerActivity proves a client restart
// rehydrates the persisted lifecycle instead of losing it.
func TestM26_1HydrationRestoresRequestsAndOwnerActivity(t *testing.T) {
	t.Parallel()
	now := time.Now().UTC()
	mock := &m26SourceMockServer{
		status: &pbv1.GetDebridSourceStatusResponse{
			RequestId: "sr-done", State: pbv1.DebridSourceState_DEBRID_SOURCE_STATE_VERIFIED,
			VerifiedBytes: 500, UpdatedAtMs: now.UnixMilli(),
		},
		listResp: &pbv1.ListDebridSourceRequestsResponse{
			Requests: []*pbv1.DebridSourceRequestInfo{
				{
					RequestId: "sr-done", Role: pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
					State:    pbv1.DebridSourceState_DEBRID_SOURCE_STATE_VERIFIED,
					InfoHash: strings.Repeat("a", 40), FileIndex: 1, VerifiedBytes: 500,
					PeerId: "12D3KooWpeer", CreatedAtMs: now.Add(-time.Minute).UnixMilli(),
					UpdatedAtMs: now.UnixMilli(), Terminal: false,
				},
				{
					RequestId: "sr-failed", Role: pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
					State: pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED, ErrorCode: "METAINFO_UNAVAILABLE",
					InfoHash: strings.Repeat("b", 40), FileIndex: 0,
					CreatedAtMs: now.Add(-2 * time.Minute).UnixMilli(), UpdatedAtMs: now.Add(-time.Minute).UnixMilli(), Terminal: true,
				},
				{
					RequestId: "fill-1", Role: pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_OWNER,
					State: pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FAILED, ErrorCode: "UNVERIFIED",
					InfoHash: strings.Repeat("c", 40), FileIndex: 2,
					RequesterUserId: "u-owner", RequesterPeerId: "peer-owner",
					CreatedAtMs: now.Add(-3 * time.Minute).UnixMilli(), UpdatedAtMs: now.Add(-2 * time.Minute).UnixMilli(), Terminal: true,
				},
			},
		},
	}
	mgr, _, _ := newM26SourceTestManager(t, mock)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	mgr.Start(ctx)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		mgr.mu.Lock()
		loaded := len(mgr.requests) >= 2 && len(mgr.activity) == 1
		mgr.mu.Unlock()
		if loaded {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	requests := mgr.requestsDTO()
	if len(requests) != 2 {
		t.Fatalf("hydrated requests = %d, want 2 (%+v)", len(requests), requests)
	}
	byID := map[string]debridSourceRequestDTO{}
	for _, r := range requests {
		byID[r.RequestID] = r
	}
	if got := byID["sr-done"]; got.State != "VERIFIED" || got.Terminal {
		t.Fatalf("sr-done = %+v", got)
	}
	if got := byID["sr-failed"]; got.State != "FAILED" || !got.Terminal || got.Copy == "" {
		t.Fatalf("sr-failed = %+v", got)
	}
	activity := mgr.activityDTO()
	if len(activity) != 1 || activity[0].RequestID != "fill-1" || activity[0].RequesterUserID != "u-owner" {
		t.Fatalf("hydrated owner activity = %+v", activity)
	}
}

// TestM26_1RequestCancelProjectsHonestOutcome covers the cancel command.
func TestM26_1RequestCancelProjectsHonestOutcome(t *testing.T) {
	t.Parallel()
	mock := &m26SourceMockServer{
		cancelResp: &pbv1.CancelDebridSourceResponse{Outcomes: []*pbv1.DebridSourceCancelOutcome{
			{
				RequestId: "sr-cancel", Role: pbv1.DebridSourceRole_DEBRID_SOURCE_ROLE_REQUESTER,
				PreviousState:   pbv1.DebridSourceState_DEBRID_SOURCE_STATE_FETCHING,
				State:           pbv1.DebridSourceState_DEBRID_SOURCE_STATE_CANCELLED,
				CancelConfirmed: true, ProviderSpendStopped: true,
			},
		}},
	}
	mgr, store, _ := newM26SourceTestManager(t, mock)
	now := time.Now().UTC()
	mgr.mu.Lock()
	mgr.requests["sr-cancel"] = &debridSourceRequest{
		RequestID: "sr-cancel", InfoHash: strings.Repeat("a", 40), State: "FETCHING",
		CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
	}
	mgr.requestIDs = []string{"sr-cancel"}
	mgr.mu.Unlock()
	router := m26RouterFor(mgr, store)
	body, _ := json.Marshal(map[string]any{"request_id": "sr-cancel"})
	raw := router.handleDebridSourceRequestCancel(context.Background(), body)
	var env struct {
		OK   bool `json:"ok"`
		Data struct {
			Request  debridSourceRequestDTO   `json:"request"`
			Requests []debridSourceRequestDTO `json:"requests"`
		} `json:"data"`
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
		t.Fatalf("cancel failed: %s", string(raw))
	}
	if env.Data.Request.State != "CANCELLED" || !env.Data.Request.CancelConfirmed ||
		env.Data.Request.OwnerFillMayContinue {
		t.Fatalf("cancel DTO = %+v", env.Data.Request)
	}
	if len(mock.cancelReqs) != 1 || mock.cancelReqs[0].GetRequestId() != "sr-cancel" {
		t.Fatalf("cancel RPC calls = %+v", mock.cancelReqs)
	}
	// A daemon that does not implement the RPC must produce a truthful
	// unsupported result instead of a silent local success.
	legacy := &m26SourceMockServer{cancelErr: status.Error(codes.Unimplemented, "not implemented")}
	mgr2, store2, _ := newM26SourceTestManager(t, legacy)
	mgr2.mu.Lock()
	mgr2.requests["sr-cancel"] = &debridSourceRequest{RequestID: "sr-cancel", InfoHash: strings.Repeat("a", 40), State: "QUEUED"}
	mgr2.requestIDs = []string{"sr-cancel"}
	mgr2.mu.Unlock()
	raw = m26RouterFor(mgr2, store2).handleDebridSourceRequestCancel(context.Background(), body)
	var failed struct {
		OK   bool   `json:"ok"`
		Code string `json:"code"`
	}
	if err := json.Unmarshal(raw, &failed); err != nil || failed.OK || failed.Code != "unsupported" {
		t.Fatalf("legacy cancel = %s", string(raw))
	}
}

// TestM26_1VerifiedRevocationIsSurfaced ensures a retained message that the
// owner revokes is shown as a revocation, not a silent state downgrade.
func TestM26_1VerifiedRevocationIsSurfaced(t *testing.T) {
	t.Parallel()
	mgr, _, _ := newM26SourceTestManager(t, &m26SourceMockServer{})
	now := time.Now().UTC()
	mgr.mu.Lock()
	mgr.requests["sr-rev"] = &debridSourceRequest{
		RequestID: "sr-rev", InfoHash: strings.Repeat("a", 40), State: "VERIFIED",
		CreatedAt: now.Add(-time.Minute), UpdatedAt: now,
	}
	mgr.mu.Unlock()
	mgr.applyStatus("sr-rev", pbv1.DebridSourceState_DEBRID_SOURCE_STATE_CANCELLED, 500, nil, "", true, "STOPPED")
	mgr.mu.Lock()
	req := mgr.requests["sr-rev"]
	mgr.mu.Unlock()
	dto := mgr.requestDTO(req)
	if dto.State != "CANCELLED" || !dto.RevokedAfterVerified || !strings.Contains(dto.Copy, "revoked") {
		t.Fatalf("revoked DTO = %+v", dto)
	}
}

// TestM26_1CategoryCopy covers the new Core M18.1 category vocabulary.
func TestM26_1CategoryCopy(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"METAINFO_UNAVAILABLE": "metadata",
		"UNVERIFIED":           "verify",
		"INTERRUPTED":          "restarted",
	}
	for category, want := range cases {
		if got := strings.ToLower(sourceCategoryCopy(category)); !strings.Contains(got, want) {
			t.Fatalf("copy(%s) = %q, want substring %q", category, got, want)
		}
	}
	code, copyText := debridSourceRequestError(status.Error(codes.InvalidArgument, "request debrid source: METAINFO_UNAVAILABLE"))
	if code != "metainfo_unavailable" || copyText == "" {
		t.Fatalf("request error mapping = %q, %q", code, copyText)
	}
}
