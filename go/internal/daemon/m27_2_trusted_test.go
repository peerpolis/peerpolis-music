package daemon

import (
	"context"
	"net"
	"strings"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m27_2MockDaemon struct {
	pbv1.UnimplementedDaemonServiceServer
	streamBaseURL string
}

func (m *m27_2MockDaemon) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.31.0"}, nil
}

func (m *m27_2MockDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.31.0",
		UserId:            "remote-user",
		HttpStreamBaseUrl: m.streamBaseURL,
	}, nil
}

func (m *m27_2MockDaemon) GetLibraryConfig(context.Context, *pbv1.GetLibraryConfigRequest) (*pbv1.GetLibraryConfigResponse, error) {
	return &pbv1.GetLibraryConfigResponse{LibraryDir: "/remote/server/library", ActiveLibraryDir: "/remote/server/library"}, nil
}

func (m *m27_2MockDaemon) PinLibraryItems(_ context.Context, req *pbv1.PinLibraryItemsRequest) (*pbv1.PinLibraryItemsResponse, error) {
	return &pbv1.PinLibraryItemsResponse{
		Results: []*pbv1.PinLibraryItem{{
			Ok:      true,
			PinId:   "remote-pin-1",
			AbsPath: "/remote/server/library/Artist/Album/01.flac",
			Action:  "existing",
			Item: &pbv1.LibraryItemInfo{
				ItemId:    "remote-itm-1",
				ContentId: "sha256:" + strings.Repeat("a", 64),
				RelPath:   "Artist/Album/01.flac",
				SizeBytes: 1234,
				State:     "present",
				Artist:    "Artist",
				Album:     "Album",
				Title:     "Track",
				TrackNo:   1,
			},
		}},
	}, nil
}

func (m *m27_2MockDaemon) ResolveLibraryPath(_ context.Context, req *pbv1.ResolveLibraryPathRequest) (*pbv1.ResolveLibraryPathResponse, error) {
	return &pbv1.ResolveLibraryPathResponse{
		Found:   true,
		AbsPath: "/remote/server/library/Artist/Album/01.flac",
		Item: &pbv1.LibraryItemInfo{
			ContentId: req.GetKey().GetContentId(),
			RelPath:   "Artist/Album/01.flac",
			SizeBytes: 1234,
			State:     "present",
		},
	}, nil
}

func (m *m27_2MockDaemon) ListLibraryPins(context.Context, *pbv1.ListLibraryPinsRequest) (*pbv1.ListLibraryPinsResponse, error) {
	return &pbv1.ListLibraryPinsResponse{
		Pins: []*pbv1.LibraryPinInfo{{
			PinId:     "remote-pin-1",
			ContentId: "sha256:" + strings.Repeat("a", 64),
			PinKind:   "deliberate",
			Item:      &pbv1.LibraryItemInfo{RelPath: "Artist/Album/01.flac", State: "present", SizeBytes: 1234},
		}},
	}, nil
}

func TestTrustedStreamOriginsAndIsTrustedStreamURL(t *testing.T) {
	c := NewClient(ClientOptions{
		GRPCAddr:              "192.0.2.10:17421",
		StreamBaseURLOverride: "HTTPS://NAS.Example.com:443/prefix/",
	})
	if c.LocalDaemon() {
		t.Fatal("expected non-loopback GRPCAddr to report LocalDaemon() == false")
	}

	origins := c.TrustedStreamOrigins()
	if len(origins) != 1 || origins[0] != "https://nas.example.com" {
		t.Fatalf("unexpected disconnected override origins: %+v", origins)
	}
	if !c.IsTrustedStreamURL("https://nas.example.com/stream/g1/abc") {
		t.Fatal("expected override origin URL to be trusted")
	}
	if !c.IsTrustedStreamURL("https://nas.example.com:443/stream/g1/abc") {
		t.Fatal("expected default-port https override URL to be trusted")
	}
	if !c.IsTrustedStreamURL("http://127.0.0.1:17420/stream/g1/abc") {
		t.Fatal("expected loopback URL to be trusted")
	}
	if !c.IsTrustedStreamURL("file:///tmp/track.flac") {
		t.Fatal("expected file:// URL to be trusted")
	}
	if c.IsTrustedStreamURL("http://nas.example.com/stream/g1/abc") {
		t.Fatal("wrong scheme on trusted host must be rejected")
	}
	if c.IsTrustedStreamURL("https://evil.example.com/stream/g1/abc") {
		t.Fatal("untrusted origin must be rejected")
	}

	// Simulate connected daemon with both discovered StreamBaseURL and override (including dedupe).
	c.mu.Lock()
	c.status.Connected = true
	c.status.StreamBaseURL = "http://192.0.2.10:17420/"
	c.mu.Unlock()

	origins = c.TrustedStreamOrigins()
	if len(origins) != 2 || origins[0] != "https://nas.example.com" || origins[1] != "http://192.0.2.10:17420" {
		t.Fatalf("unexpected connected origins: %+v", origins)
	}
	if !c.IsTrustedStreamURL("http://192.0.2.10:17420/stream/g1/abc") {
		t.Fatal("expected discovered remote StreamBaseURL origin to be trusted")
	}
	if c.IsTrustedStreamURL("http://192.0.2.10:9999/stream/g1/abc") {
		t.Fatal("wrong port on discovered host must be rejected")
	}

	// Duplicate override == discovered deduplicates cleanly.
	c.UpdateConfig("192.0.2.10:17421", "http://192.0.2.10:17420")
	origins = c.TrustedStreamOrigins()
	if len(origins) != 1 || origins[0] != "http://192.0.2.10:17420" {
		t.Fatalf("expected deduplicated origins, got %+v", origins)
	}
}

func TestRemoteDaemonLibraryRPCs(t *testing.T) {
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(srv, &m27_2MockDaemon{streamBaseURL: "http://192.0.2.10:17420"})
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	client := NewClient(ClientOptions{
		GRPCAddr: "192.0.2.10:17421",
		ContextDialer: func(ctx context.Context, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "tcp", lis.Addr().String())
		},
		InitialBackoff:   20 * time.Millisecond,
		DialCheckTimeout: time.Second,
	})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !client.IsConnected() || !client.Capabilities().Probed {
		t.Fatal("remote mock daemon client never connected/probed")
	}
	if client.LocalDaemon() {
		t.Fatal("expected LocalDaemon() == false for remote GRPCAddr")
	}
	if !client.SupportsLibrary() {
		t.Fatal("expected remote daemon to support library")
	}
	if !client.IsTrustedStreamURL("http://192.0.2.10:17420/stream/g1/p1") {
		t.Fatal("expected connected remote StreamBaseURL to be trusted")
	}

	pinResp, err := client.PinLibraryItems(ctx, &pbv1.PinLibraryItemsRequest{
		Keys:    []*pbv1.LibraryKey{{InfoHash: strings.Repeat("b", 64), FileIndex: 0}},
		PinKind: "deliberate",
	})
	if err != nil || len(pinResp.GetResults()) != 1 || !pinResp.GetResults()[0].GetOk() {
		t.Fatalf("remote PinLibraryItems failed: resp=%+v err=%v", pinResp, err)
	}
	resResp, err := client.ResolveLibraryPath(ctx, &pbv1.LibraryKey{ContentId: "sha256:" + strings.Repeat("a", 64)})
	if err != nil || !resResp.GetFound() || resResp.GetItem().GetRelPath() != "Artist/Album/01.flac" {
		t.Fatalf("remote ResolveLibraryPath failed: resp=%+v err=%v", resResp, err)
	}
	listResp, err := client.ListLibraryPins(ctx, "", "", 10)
	if err != nil || len(listResp.GetPins()) != 1 {
		t.Fatalf("remote ListLibraryPins failed: resp=%+v err=%v", listResp, err)
	}
}
