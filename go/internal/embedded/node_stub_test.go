//go:build !android && !embedded_node

package embedded

import (
	"context"
	"errors"
	"testing"
)

func TestEmbeddedStubReportsUnsupported(t *testing.T) {
	t.Parallel()

	if Supported() {
		t.Fatal("expected Supported() == false in default desktop build")
	}

	ctrl := NewController(nil)
	st := ctrl.Status()
	if st.Supported || st.Running {
		t.Fatalf("unexpected initial stub status: %+v", st)
	}
	if ctrl.GRPCAddr() != "" || ctrl.StreamBaseURL() != "" {
		t.Fatalf("expected empty addresses from stub, got grpc=%q stream=%q", ctrl.GRPCAddr(), ctrl.StreamBaseURL())
	}

	startStatus, err := ctrl.Start(context.Background(), Config{DataDir: t.TempDir()})
	if !errors.Is(err, ErrNotSupported) {
		t.Fatalf("Start() error = %v, want ErrNotSupported", err)
	}
	if startStatus.Supported || startStatus.Running {
		t.Fatalf("unexpected stub start status: %+v", startStatus)
	}

	if err := ctrl.Stop(context.Background()); err != nil {
		t.Fatalf("Stop() on stub returned error: %v", err)
	}
}
