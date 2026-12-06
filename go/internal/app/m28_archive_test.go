package app

import (
	"context"
	"encoding/json"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
)

type m28ArchiveMock struct {
	pbv1.UnimplementedDaemonServiceServer
	setConfig *pbv1.ArchiveConfig
}

func (m *m28ArchiveMock) Ping(context.Context, *pbv1.PingRequest) (*pbv1.PingResponse, error) {
	return &pbv1.PingResponse{Version: "0.25.0"}, nil
}

func (m *m28ArchiveMock) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{Version: "0.25.0", UserId: "user", HttpStreamBaseUrl: "http://127.0.0.1:17420"}, nil
}

func (m *m28ArchiveMock) GetArchiveConfig(context.Context, *pbv1.GetArchiveConfigRequest) (*pbv1.GetArchiveConfigResponse, error) {
	return &pbv1.GetArchiveConfigResponse{Config: defaultArchiveConfig(), ConfigPath: "/tmp/config.toml"}, nil
}

func (m *m28ArchiveMock) SetArchiveConfig(_ context.Context, req *pbv1.SetArchiveConfigRequest) (*pbv1.SetArchiveConfigResponse, error) {
	m.setConfig = req.GetConfig()
	return &pbv1.SetArchiveConfigResponse{Config: req.GetConfig()}, nil
}

func (m *m28ArchiveMock) SearchArchive(context.Context, *pbv1.SearchArchiveRequest) (*pbv1.SearchArchiveResponse, error) {
	return &pbv1.SearchArchiveResponse{
		Items:      []*pbv1.ArchiveSearchItem{{Identifier: "item-1", Title: "Album", Creator: "Artist", HasTorrent: true}},
		NextCursor: "2", Total: 1,
	}, nil
}

func (m *m28ArchiveMock) GetArchiveItem(context.Context, *pbv1.GetArchiveItemRequest) (*pbv1.GetArchiveItemResponse, error) {
	return &pbv1.GetArchiveItemResponse{
		Item:  &pbv1.ArchiveItem{Identifier: "item-1", Title: "Album", Creator: "Artist", Torrent: &pbv1.ArchiveTorrentInfo{Valid: true}},
		Files: []*pbv1.ArchiveFile{{Name: "track.flac", Format: "Flac", SizeBytes: 10, Seedable: true, TorrentFileIndex: 0}},
	}, nil
}

func (m *m28ArchiveMock) PlanArchiveItem(context.Context, *pbv1.PlanArchiveItemRequest) (*pbv1.PlanArchiveItemResponse, error) {
	return &pbv1.PlanArchiveItemResponse{
		Recommended: &pbv1.ArchiveTransportOption{Kind: pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_TORRENT, Seedable: true, Recommended: true},
		Options: []*pbv1.ArchiveTransportOption{
			{Kind: pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_TORRENT, Seedable: true, Recommended: true},
			{Kind: pbv1.ArchiveTransportKind_ARCHIVE_TRANSPORT_KIND_HTTP_FILE, Fallback: true},
		},
	}, nil
}

func (m *m28ArchiveMock) StartArchiveDownload(context.Context, *pbv1.StartArchiveDownloadRequest) (*pbv1.StartArchiveDownloadResponse, error) {
	return &pbv1.StartArchiveDownloadResponse{JobId: "job-1", Job: archiveTestJob()}, nil
}

func (m *m28ArchiveMock) ListArchiveJobs(context.Context, *pbv1.ListArchiveJobsRequest) (*pbv1.ListArchiveJobsResponse, error) {
	return &pbv1.ListArchiveJobsResponse{Jobs: []*pbv1.ArchiveJob{archiveTestJob()}, Total: 1}, nil
}

func (m *m28ArchiveMock) GetArchiveJob(context.Context, *pbv1.GetArchiveJobRequest) (*pbv1.GetArchiveJobResponse, error) {
	return &pbv1.GetArchiveJobResponse{Job: archiveTestJob(), Files: []*pbv1.ArchiveJobFile{{FileName: "track.flac", State: "imported", SizeBytes: 10}}}, nil
}

func archiveTestJob() *pbv1.ArchiveJob {
	return &pbv1.ArchiveJob{JobId: "job-1", Identifier: "item-1", State: pbv1.ArchiveJobState_ARCHIVE_JOB_STATE_COMPLETED, TotalBytes: 10, BytesDone: 10, FileCount: 1, CompletedCount: 1}
}

func defaultArchiveConfig() *pbv1.ArchiveConfig {
	return &pbv1.ArchiveConfig{Enabled: true, DefaultTransport: "torrent", HttpFallback: true, SeedTorrentDefault: true, SeedHttpMatched: true, AutoCacheEnabled: false}
}

func startM28Mock(t *testing.T) (*daemon.Client, *m28ArchiveMock) {
	t.Helper()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	mock := &m28ArchiveMock{}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mock)
	go func() { _ = gSrv.Serve(lis) }()
	t.Cleanup(gSrv.Stop)
	client := daemon.NewClient(daemon.ClientOptions{GRPCAddr: lis.Addr().String(), InitialBackoff: 20 * time.Millisecond, DialCheckTimeout: time.Second})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	client.Start(ctx)
	t.Cleanup(func() { _ = client.Close() })
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if client.IsConnected() && client.Capabilities().Probed {
			return client, mock
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("client never connected/probed")
	return nil, nil
}

func TestM28ArchiveCommandsProxyCore(t *testing.T) {
	client, mock := startM28Mock(t)
	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel: "warn", ConfigDir: filepath.Join(base, "config"), CacheDir: filepath.Join(base, "cache"),
		OfflineMode: true, DaemonAddr: client.Status().GRPCAddr,
	}, nil)
	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router start: %v", err)
	}
	defer router.Stop()

	check := func(method, body string) map[string]any {
		raw := router.Call(context.Background(), method, []byte(body))
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil {
			t.Fatalf("%s: decode %s: %v", method, raw, err)
		}
		if !env.OK {
			t.Fatalf("%s failed: %s", method, env.Error)
		}
		return env.Data
	}

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw := router.Call(context.Background(), "archive.status", []byte(`{}`))
		var env struct {
			OK   bool           `json:"ok"`
			Data map[string]any `json:"data"`
		}
		if json.Unmarshal(raw, &env) == nil && env.OK && env.Data["supported"] == true {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	status := check("archive.status", `{}`)
	if !status["supported"].(bool) {
		t.Fatalf("archive not supported: %+v", status)
	}
	search := check("archive.search", `{"query":"album","limit":10}`)
	if len(search["items"].([]any)) != 1 {
		t.Fatalf("search = %+v", search)
	}
	item := check("archive.item", `{"identifier":"item-1"}`)
	if len(item["files"].([]any)) != 1 {
		t.Fatalf("item = %+v", item)
	}
	plan := check("archive.plan", `{"identifier":"item-1"}`)
	if plan["recommended"] == nil || len(plan["options"].([]any)) != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	dl := check("archive.download", `{"identifier":"item-1","file_names":["track.flac"],"seed":true}`)
	if dl["job_id"] != "job-1" {
		t.Fatalf("download = %+v", dl)
	}
	jobs := check("archive.jobs", `{}`)
	if len(jobs["jobs"].([]any)) != 1 {
		t.Fatalf("jobs = %+v", jobs)
	}
	job := check("archive.job", `{"job_id":"job-1"}`)
	if len(job["files"].([]any)) != 1 {
		t.Fatalf("job = %+v", job)
	}
	cfg := check("archive.config.get", `{}`)
	if cfg["config"] == nil {
		t.Fatalf("config = %+v", cfg)
	}
	updated := check("archive.config.set", `{"config":{"enabled":true,"default_transport":"http_file","seed_http_matched":true}}`)
	if updated["config"] == nil || mock.setConfig == nil || mock.setConfig.GetDefaultTransport() != "http_file" {
		t.Fatalf("config set = %+v mock=%+v", updated, mock.setConfig)
	}
}
