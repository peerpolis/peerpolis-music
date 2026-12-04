package daemon

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

func TestTrackerGroupMergeGuardStatus(t *testing.T) {
	t.Parallel()

	sockPath := filepath.Join(t.TempDir(), "peerpolis-guard.sock")
	mock := &mockDaemonServer{version: "0.10.0-test", guard: true}
	gSrv, _ := startMockGRPC(t, "unix", sockPath, mock)
	defer gSrv.Stop()

	var mu sync.Mutex
	var statuses []DaemonStatus
	client := NewClient(ClientOptions{
		GRPCAddr:       "unix://" + sockPath,
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		OnEvent: func(eventType string, payload any) {
			if eventType != "daemon.status" {
				return
			}
			if st, ok := payload.(DaemonStatus); ok {
				mu.Lock()
				statuses = append(statuses, st)
				mu.Unlock()
			}
		},
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	client.Start(ctx)
	defer func() { _ = client.Close() }()

	waitForCondition(t, 5*time.Second, "daemon connection with merge guard", func() bool {
		st := client.Status()
		return st.Connected && st.TrackerGroupMergeGuard
	})
	if !client.TrackerGroupMergeGuard() {
		t.Fatal("TrackerGroupMergeGuard() = false for a guard-capable daemon")
	}

	waitForCondition(t, 5*time.Second, "daemon.status event with guard", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, st := range statuses {
			if st.Connected && st.TrackerGroupMergeGuard {
				return true
			}
		}
		return false
	})

	// A subsequent GetNodeStatus with the guard disabled clears the cached flag.
	mock.mu.Lock()
	mock.guard = false
	mock.mu.Unlock()
	if _, err := client.GetNodeStatus(context.Background()); err != nil {
		t.Fatalf("GetNodeStatus: %v", err)
	}
	if client.Status().TrackerGroupMergeGuard {
		t.Fatal("GetNodeStatus must refresh the tracker group merge guard flag")
	}
	if client.TrackerGroupMergeGuard() {
		t.Fatal("TrackerGroupMergeGuard() = true after the daemon dropped the guard")
	}

	// Disconnect clears both connected and guard state.
	client.setDisconnectedStatus(StateDisconnected, sockPath, "")
	st := client.Status()
	if st.Connected || st.TrackerGroupMergeGuard {
		t.Fatalf("disconnected status must clear guard: %+v", st)
	}
}

func TestApplyNodeStatusSetsGuardWithoutConnection(t *testing.T) {
	t.Parallel()

	client := NewClient(ClientOptions{})
	client.applyNodeStatus(&pbv1.GetNodeStatusResponse{TrackerGroupMergeGuard: true})
	if !client.Status().TrackerGroupMergeGuard {
		t.Fatal("applyNodeStatus must cache tracker_group_merge_guard")
	}
	if client.TrackerGroupMergeGuard() {
		t.Fatal("guard must not be reported while disconnected")
	}
}
