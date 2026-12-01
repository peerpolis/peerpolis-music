//go:build android || embedded_node

package embedded

import (
	"context"
	"io"
	"log/slog"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
)

func TestEmbeddedNodeLifecycleAndDaemonClient(t *testing.T) {
	ctx := context.Background()

	if !Supported() {
		t.Fatal("expected Supported() == true under embedded_node tag")
	}

	discardLogger := slog.New(slog.NewTextHandler(io.Discard, nil))
	ctrl := NewController(discardLogger)

	st, err := ctrl.Start(ctx, Config{
		DataDir:        t.TempDir(),
		GRPCAddr:       "127.0.0.1:0",
		HTTPStreamAddr: "127.0.0.1:0",
		DeviceName:     "music-embedded-test",
		Passphrase:     "embedded-test-passphrase",
		DisableNetwork: true,
		Logger:         discardLogger,
	})
	if err != nil {
		t.Fatalf("ctrl.Start: %v", err)
	}
	if !st.Supported || !st.Running {
		t.Fatalf("expected supported+running status, got %+v", st)
	}
	if ctrl.GRPCAddr() == "" || !strings.HasPrefix(ctrl.GRPCAddr(), "127.0.0.1:") {
		t.Fatalf("unexpected loopback GRPCAddr: %q", ctrl.GRPCAddr())
	}
	if ctrl.StreamBaseURL() == "" || !strings.HasPrefix(ctrl.StreamBaseURL(), "http://127.0.0.1:") {
		t.Fatalf("unexpected loopback StreamBaseURL: %q", ctrl.StreamBaseURL())
	}
	if st.UserID == "" || st.PeerID == "" {
		t.Fatalf("expected populated UserID and PeerID, got %+v", st)
	}

	// Idempotent second Start returns active status cleanly.
	st2, err := ctrl.Start(ctx, Config{DataDir: t.TempDir()})
	if err != nil {
		t.Fatalf("second ctrl.Start: %v", err)
	}
	if st2.GRPCAddr != st.GRPCAddr || st2.StreamBaseURL != st.StreamBaseURL {
		t.Fatalf("idempotent Start changed endpoints: %+v vs %+v", st2, st)
	}

	// Connect peerpolis-music's pure-Go daemon.Client directly to the embedded node.
	client := daemon.NewClient(daemon.ClientOptions{
		GRPCAddr:       ctrl.GRPCAddr(),
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     200 * time.Millisecond,
		Logger:         discardLogger,
	})
	client.Start(ctx)

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !client.IsConnected() {
		_ = client.Close()
		_ = ctrl.Stop(ctx)
		t.Fatalf("daemon.Client failed to connect to embedded node at %q (status=%+v)", ctrl.GRPCAddr(), client.Status())
	}

	rpcCtx, rpcCancel := context.WithTimeout(ctx, 5*time.Second)
	nodeStatus, err := client.GetNodeStatus(rpcCtx)
	rpcCancel()
	if err != nil {
		_ = client.Close()
		_ = ctrl.Stop(ctx)
		t.Fatalf("GetNodeStatus via embedded node: %v", err)
	}
	if nodeStatus.GetHttpStreamBaseUrl() != ctrl.StreamBaseURL() {
		t.Fatalf("GetNodeStatus.HttpStreamBaseUrl = %q, want %q", nodeStatus.GetHttpStreamBaseUrl(), ctrl.StreamBaseURL())
	}
	if nodeStatus.GetUserId() != st.UserID || nodeStatus.GetNodePeerId() != st.PeerID {
		t.Fatalf("identity mismatch between embedded status and gRPC GetNodeStatus")
	}

	// Close client first, then stop embedded node cleanly.
	if err := client.Close(); err != nil {
		t.Fatalf("client.Close: %v", err)
	}

	stopCtx, stopCancel := context.WithTimeout(ctx, 10*time.Second)
	defer stopCancel()
	if err := ctrl.Stop(stopCtx); err != nil {
		t.Fatalf("ctrl.Stop: %v", err)
	}
	// Stop must be idempotent.
	if err := ctrl.Stop(stopCtx); err != nil {
		t.Fatalf("second ctrl.Stop: %v", err)
	}
	after := ctrl.Status()
	if after.Running || ctrl.GRPCAddr() != "" || ctrl.StreamBaseURL() != "" {
		t.Fatalf("expected clean stopped status, got %+v", after)
	}

	// Verify zero lingering peerpolis/pkg/node subsystem goroutines after Stop.
	leakDeadline := time.Now().Add(5 * time.Second)
	for {
		leaked := findLeakedPeerPolisGoroutines()
		if len(leaked) == 0 {
			break
		}
		if time.Now().After(leakDeadline) {
			t.Fatalf("goroutine leak detected after embedded Stop:\n%s", strings.Join(leaked, "\n\n"))
		}
		runtime.GC()
		time.Sleep(50 * time.Millisecond)
	}
}

func findLeakedPeerPolisGoroutines() []string {
	buf := make([]byte, 1<<20)
	n := runtime.Stack(buf, true)
	stacks := strings.Split(string(buf[:n]), "\n\n")

	var leaked []string
	for _, st := range stacks {
		if strings.Contains(st, "findLeakedPeerPolisGoroutines") || strings.Contains(st, "TestEmbeddedNodeLifecycleAndDaemonClient") {
			continue
		}
		if strings.Contains(st, "github.com/peerpolis/peerpolis/pkg/node") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/control") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/contract") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/data") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/search") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/indexer") ||
			strings.Contains(st, "github.com/peerpolis/peerpolis/internal/api") {
			leaked = append(leaked, st)
		}
	}
	return leaked
}
