package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image/png"
	"log/slog"
	"net"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/proto"
)

type mockM8RouterDaemon struct {
	pbv1.UnimplementedDaemonServiceServer

	mu         sync.Mutex
	sessions   map[string]*pbv1.PairingSessionInfo
	devices    []*pbv1.DeviceRecord
	policy     *pbv1.BandwidthPolicy
	setBwCalls int
	mnemonic   string
}

func newMockM8RouterDaemon() *mockM8RouterDaemon {
	return &mockM8RouterDaemon{
		sessions: make(map[string]*pbv1.PairingSessionInfo),
		devices: []*pbv1.DeviceRecord{
			{
				DeviceId:   "dev-workstation-1",
				UserId:     "user-alice",
				DeviceName: "Workstation",
				Status:     pbv1.DeviceStatus_DEVICE_STATUS_ACTIVE,
				IssuedAt:   1700000100,
			},
			{
				DeviceId:   "dev-laptop-2",
				UserId:     "user-alice",
				DeviceName: "Old Laptop",
				Status:     pbv1.DeviceStatus_DEVICE_STATUS_REVOKED,
				IssuedAt:   1695000000,
				RevokedAt:  1700000200,
			},
		},
		policy: &pbv1.BandwidthPolicy{
			UploadBps:            65536,
			DownloadBps:          0,
			EffectiveUploadBps:   65536,
			EffectiveDownloadBps: 0,
			ActiveWindowLabel:    "global",
			UpdatedAt:            1700030000,
		},
		mnemonic: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art",
	}
}

func (m *mockM8RouterDaemon) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.8.0-router-m8",
		UserId:            "user-alice",
		NodePeerId:        "dev-workstation-1",
		DeviceName:        "Workstation",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockM8RouterDaemon) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockM8RouterDaemon) CreatePairingSession(_ context.Context, req *pbv1.CreatePairingSessionRequest) (*pbv1.CreatePairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess := &pbv1.PairingSessionInfo{
		SessionId:       "sess-m8-1",
		Role:            "host",
		State:           pbv1.PairingSessionState_PAIRING_STATE_AWAITING_SAS_CONFIRM,
		PairingUri:      "peerpolis://pair?v=1&d=SECRET_ROUTER_PAIRING_URI_TOKEN_001",
		QrAscii:         "██",
		SasNumeric:      "731-409",
		SasWords:        "echo foxtrot golf hotel",
		LocalDeviceName: req.GetDeviceName(),
		PeerDeviceName:  "Pixel 9",
		PeerDeviceId:    "dev-pixel-9",
		ExpiresAt:       time.Now().Add(5 * time.Minute).Unix(),
	}
	m.sessions[sess.SessionId] = sess
	return &pbv1.CreatePairingSessionResponse{Session: sess}, nil
}

func (m *mockM8RouterDaemon) JoinPairingSession(_ context.Context, req *pbv1.JoinPairingSessionRequest) (*pbv1.JoinPairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess := &pbv1.PairingSessionInfo{
		SessionId:       "sess-join-m8",
		Role:            "joiner",
		State:           pbv1.PairingSessionState_PAIRING_STATE_AWAITING_SAS_CONFIRM,
		SasNumeric:      "731-409",
		SasWords:        "echo foxtrot golf hotel",
		LocalDeviceName: req.GetDeviceName(),
		PeerDeviceName:  "Workstation",
		ExpiresAt:       time.Now().Add(5 * time.Minute).Unix(),
	}
	m.sessions[sess.SessionId] = sess
	return &pbv1.JoinPairingSessionResponse{Session: sess}, nil
}

func (m *mockM8RouterDaemon) ConfirmPairingSAS(_ context.Context, req *pbv1.ConfirmPairingSASRequest) (*pbv1.ConfirmPairingSASResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess := m.sessions[req.GetSessionId()]
	if req.GetAccept() {
		sess.State = pbv1.PairingSessionState_PAIRING_STATE_COMPLETED
		sess.IssuedCertificate = &pbv1.DeviceCertificate{
			DeviceId:   "dev-pixel-9",
			DeviceName: "Pixel 9",
			IssuedAt:   1700030100,
		}
	} else {
		sess.State = pbv1.PairingSessionState_PAIRING_STATE_REJECTED
	}
	return &pbv1.ConfirmPairingSASResponse{Session: sess}, nil
}

func (m *mockM8RouterDaemon) GetPairingSession(_ context.Context, req *pbv1.GetPairingSessionRequest) (*pbv1.GetPairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetPairingSessionResponse{Session: m.sessions[req.GetSessionId()]}, nil
}

func (m *mockM8RouterDaemon) ListDevices(_ context.Context, req *pbv1.ListDevicesRequest) (*pbv1.ListDevicesResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*pbv1.DeviceRecord
	for _, d := range m.devices {
		if !req.GetIncludeRevoked() && d.GetStatus() == pbv1.DeviceStatus_DEVICE_STATUS_REVOKED {
			continue
		}
		out = append(out, d)
	}
	return &pbv1.ListDevicesResponse{Devices: out}, nil
}

func (m *mockM8RouterDaemon) RevokeDevice(_ context.Context, req *pbv1.RevokeDeviceRequest) (*pbv1.RevokeDeviceResponse, error) {
	return &pbv1.RevokeDeviceResponse{
		Revocation: &pbv1.DeviceRevocationEvent{
			RevocationId:    "rev-m8-1",
			RevokedDeviceId: req.GetDeviceId(),
			Reason:          req.GetReason(),
			RevokedAt:       1700030500,
		},
		GroupsNotified: 4,
		GroupsRotated:  3,
	}, nil
}

func (m *mockM8RouterDaemon) ExportMnemonic(context.Context, *pbv1.ExportMnemonicRequest) (*pbv1.ExportMnemonicResponse, error) {
	return &pbv1.ExportMnemonicResponse{
		UserId:   "user-alice",
		Mnemonic: m.mnemonic,
	}, nil
}

func (m *mockM8RouterDaemon) RecoverFromMnemonic(_ context.Context, req *pbv1.RecoverFromMnemonicRequest) (*pbv1.RecoverFromMnemonicResponse, error) {
	return &pbv1.RecoverFromMnemonicResponse{
		UserId:   "user-alice",
		DeviceId: "dev-rec-mn-1",
		DeviceCertificate: &pbv1.DeviceCertificate{
			DeviceId:   "dev-rec-mn-1",
			DeviceName: req.GetDeviceName(),
			IssuedAt:   1700030600,
		},
	}, nil
}

func (m *mockM8RouterDaemon) CreateSocialRecoveryShares(_ context.Context, req *pbv1.CreateSocialRecoverySharesRequest) (*pbv1.CreateSocialRecoverySharesResponse, error) {
	shares := make([]*pbv1.SocialRecoveryShare, 0, len(req.GetCustodianUserIds()))
	for i, cid := range req.GetCustodianUserIds() {
		shares = append(shares, &pbv1.SocialRecoveryShare{
			RecoveryId:      "rec-m8-social",
			OwnerUserId:     "user-alice",
			CustodianUserId: cid,
			ShareIndex:      uint32(i + 1),
			Threshold:       req.GetThreshold(),
			TotalShares:     uint32(len(req.GetCustodianUserIds())),
			CreatedAt:       1700030700,
		})
	}
	return &pbv1.CreateSocialRecoverySharesResponse{
		RecoveryId:          "rec-m8-social",
		OwnerUserId:         "user-alice",
		Threshold:           req.GetThreshold(),
		TotalShares:         uint32(len(shares)),
		DeliveredCustodians: req.GetCustodianUserIds(),
		Shares:              shares,
	}, nil
}

func (m *mockM8RouterDaemon) RecoverFromSocialShares(_ context.Context, req *pbv1.RecoverFromSocialSharesRequest) (*pbv1.RecoverFromSocialSharesResponse, error) {
	return &pbv1.RecoverFromSocialSharesResponse{
		UserId:   "user-alice",
		DeviceId: "dev-rec-soc-1",
		DeviceCertificate: &pbv1.DeviceCertificate{
			DeviceId:   "dev-rec-soc-1",
			DeviceName: req.GetDeviceName(),
		},
		SharesUsed: uint32(len(req.GetSharePayloads()) + len(req.GetCustodianAddrs())),
	}, nil
}

func (m *mockM8RouterDaemon) GetBandwidthPolicy(context.Context, *pbv1.GetBandwidthPolicyRequest) (*pbv1.GetBandwidthPolicyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.GetBandwidthPolicyResponse{Policy: proto.Clone(m.policy).(*pbv1.BandwidthPolicy)}, nil
}

func (m *mockM8RouterDaemon) SetBandwidthPolicy(_ context.Context, req *pbv1.SetBandwidthPolicyRequest) (*pbv1.SetBandwidthPolicyResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setBwCalls++
	pol := proto.Clone(req.GetPolicy()).(*pbv1.BandwidthPolicy)
	pol.EffectiveUploadBps = pol.GetUploadBps()
	pol.EffectiveDownloadBps = pol.GetDownloadBps()
	pol.ActiveWindowLabel = "global"
	if len(pol.GetSchedules()) > 0 {
		pol.ActiveWindowLabel = pol.GetSchedules()[0].GetLabel()
	}
	pol.UpdatedAt = 1700030900
	m.policy = pol
	return &pbv1.SetBandwidthPolicyResponse{Policy: proto.Clone(pol).(*pbv1.BandwidthPolicy)}, nil
}

func (m *mockM8RouterDaemon) GetDiagnostics(context.Context, *pbv1.GetDiagnosticsRequest) (*pbv1.GetDiagnosticsResponse, error) {
	m.mu.Lock()
	pol := proto.Clone(m.policy).(*pbv1.BandwidthPolicy)
	m.mu.Unlock()
	return &pbv1.GetDiagnosticsResponse{
		NatReachability:          pbv1.NATReachability_NAT_REACHABILITY_PUBLIC,
		ActiveRelayAddrs:         []string{"/ip4/198.51.100.1/tcp/4001/p2p/12D3KooWRelay"},
		DcutrUpgradesTotal:       12,
		DhtRoutingTableSize:      64,
		DhtAvgLookupMs:           41.2,
		UltrapeerHitRate:         0.92,
		StreamCacheBytes:         64 * 1024 * 1024,
		GroupPoolBytes:           512 * 1024 * 1024,
		LastGcAt:                 1700030800,
		LastGcReclaimedBytes:     12 * 1024 * 1024,
		LastAuditAt:              1700030850,
		LastAuditCorruptedChunks: 0,
		LastAuditRepairedChunks:  0,
		ActiveSwarms: []*pbv1.SwarmBottleneckSummary{
			{
				GroupId:          "grp-jazz",
				InfoHashV2Hex:    "00112233445566778899aabbccddeeff",
				SwarmVisibility:  pbv1.SwarmVisibility_SWARM_VISIBILITY_HYBRID_RECIPROCAL,
				ClientPlane:      "public",
				ActivePeers:      9,
				ConnectedSeeders: 5,
				UploadRateBps:    128000,
				DownloadRateBps:  384000,
				TotalBytes:       40000000,
				CompletedBytes:   40000000,
				Bottleneck:       "healthy",
			},
		},
		BandwidthPolicy: pol,
	}, nil
}

func (m *mockM8RouterDaemon) RunStorageGC(context.Context, *pbv1.RunStorageGCRequest) (*pbv1.RunStorageGCResponse, error) {
	return &pbv1.RunStorageGCResponse{
		CompletedAt:      1700031000,
		ReclaimedBytes:   8 * 1024 * 1024,
		ReclaimedFiles:   3,
		StreamCacheBytes: 56 * 1024 * 1024,
		GroupPoolBytes:   512 * 1024 * 1024,
	}, nil
}

func (m *mockM8RouterDaemon) RunIntegrityAudit(context.Context, *pbv1.RunIntegrityAuditRequest) (*pbv1.RunIntegrityAuditResponse, error) {
	return &pbv1.RunIntegrityAuditResponse{
		CompletedAt:        1700031100,
		FilesChecked:       25,
		ChunksChecked:      800,
		CorruptedChunks:    1,
		RepairedChunks:     1,
		UnrepairableChunks: 0,
	}, nil
}

func TestRouterMilestone8AllCommandsValidationAndSecretHygiene(t *testing.T) {
	t.Parallel()

	mockD := newMockM8RouterDaemon()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, mockD)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	var (
		logBuf   bytes.Buffer
		eventsMu sync.Mutex
		events   []string
	)
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	base := t.TempDir()
	router := NewRouter(Config{
		LogLevel:    "debug",
		ConfigDir:   filepath.Join(base, "config"),
		CacheDir:    filepath.Join(base, "cache"),
		DataDir:     filepath.Join(base, "data"),
		OfflineMode: true,
		DaemonAddr:  lis.Addr().String(),
	}, func(eventType, payloadJSON string) {
		eventsMu.Lock()
		events = append(events, eventType+":"+payloadJSON)
		eventsMu.Unlock()
	})
	router.logger = logger

	if _, err := router.Start(context.Background()); err != nil {
		t.Fatalf("router.Start: %v", err)
	}
	defer router.Stop()

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if strings.Contains(string(router.Call(context.Background(), "daemon.status", nil)), `"connected":true`) {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}

	ctx := context.Background()
	mustOK := func(method string, payload any) map[string]any {
		t.Helper()
		var reqBytes []byte
		if payload != nil {
			var err error
			reqBytes, err = json.Marshal(payload)
			if err != nil {
				t.Fatalf("marshal %s: %v", method, err)
			}
		}
		raw := router.Call(ctx, method, reqBytes)
		var env struct {
			OK    bool           `json:"ok"`
			Data  map[string]any `json:"data"`
			Error string         `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil || !env.OK {
			t.Fatalf("%s expected ok=true, got: %s", method, string(raw))
		}
		return env.Data
	}
	mustFail := func(method string, payload any) string {
		t.Helper()
		reqBytes, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal %s: %v", method, err)
		}
		raw := router.Call(ctx, method, reqBytes)
		var env struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal(raw, &env); err != nil || env.OK {
			t.Fatalf("%s expected ok=false, got: %s", method, string(raw))
		}
		return env.Error
	}

	// 1. Pairing commands + QR PNG verification
	pairCreate := mustOK("identity.pairing.create", map[string]any{"ttl_seconds": 300, "device_name": "Workstation"})
	sessMap := pairCreate["session"].(map[string]any)
	qrDataURI, _ := sessMap["qr_png_data_uri"].(string)
	if !strings.HasPrefix(qrDataURI, "data:image/png;base64,") {
		t.Fatalf("expected valid PNG data URI in identity.pairing.create, got %q", qrDataURI)
	}
	rawPNG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(qrDataURI, "data:image/png;base64,"))
	if err != nil {
		t.Fatalf("base64 decode qr_png_data_uri: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(rawPNG))
	if err != nil || img.Bounds().Dx() <= 0 || img.Bounds().Dx() != img.Bounds().Dy() {
		t.Fatalf("invalid QR PNG from identity.pairing.create: err=%v bounds=%v", err, img)
	}

	pairStatus := mustOK("identity.pairing.status", map[string]any{"session_id": "sess-m8-1"})
	if pairStatus["session"].(map[string]any)["sas_numeric"] != "731-409" {
		t.Fatalf("unexpected identity.pairing.status: %+v", pairStatus)
	}
	pairConfirm := mustOK("identity.pairing.confirm", map[string]any{"session_id": "sess-m8-1", "accept": true, "expected_sas": "731-409"})
	if pairConfirm["session"].(map[string]any)["state"] != "COMPLETED" {
		t.Fatalf("unexpected identity.pairing.confirm: %+v", pairConfirm)
	}
	pairJoin := mustOK("identity.pairing.join", map[string]any{
		"pairing_uri": "peerpolis://pair?v=1&d=SECRET_JOIN_URI_M8_TEST",
		"device_name": "Travel Laptop",
	})
	if pairJoin["session"].(map[string]any)["role"] != "joiner" {
		t.Fatalf("unexpected identity.pairing.join: %+v", pairJoin)
	}

	// 2. Devices list & revoke
	devActive := mustOK("identity.devices.list", map[string]any{"include_revoked": false})
	if len(devActive["devices"].([]any)) != 1 {
		t.Fatalf("expected 1 active device, got %+v", devActive)
	}
	devAll := mustOK("identity.devices.list", map[string]any{"include_revoked": true})
	if len(devAll["devices"].([]any)) != 2 {
		t.Fatalf("expected 2 total devices, got %+v", devAll)
	}
	revRes := mustOK("identity.devices.revoke", map[string]any{"device_id": "dev-laptop-2", "reason": "decommissioned"})
	if revRes["groups_rotated"].(float64) != 3 {
		t.Fatalf("unexpected identity.devices.revoke: %+v", revRes)
	}

	// 3. Recovery: BIP-39 export, validation error without secret echo, valid recover
	expMn := mustOK("identity.recovery.exportMnemonic", nil)
	if expMn["word_count"].(float64) != 24 {
		t.Fatalf("unexpected exportMnemonic word_count: %+v", expMn)
	}
	badMnemonicWord := "secretbadwordxyz"
	mnErr := mustFail("identity.recovery.recoverMnemonic", map[string]any{"mnemonic": badMnemonicWord + " two three"})
	if strings.Contains(mnErr, badMnemonicWord) {
		t.Fatalf("CRITICAL: raw mnemonic word echoed in validation error: %q", mnErr)
	}
	recMn := mustOK("identity.recovery.recoverMnemonic", map[string]any{
		"mnemonic":    expMn["mnemonic"],
		"device_name": "Recovered Box",
	})
	if recMn["device_id"] != "dev-rec-mn-1" {
		t.Fatalf("unexpected recoverMnemonic: %+v", recMn)
	}

	// 4. Recovery: Shamir social shares validation (M < 2, M > N) & round-trip
	_ = mustFail("identity.recovery.createSocialShares", map[string]any{
		"threshold":          1,
		"custodian_user_ids": []string{"u1", "u2"},
	})
	_ = mustFail("identity.recovery.createSocialShares", map[string]any{
		"threshold":          4,
		"custodian_user_ids": []string{"u1", "u2", "u3"},
	})
	secretPass := "ULTRA_SECRET_SHAMIR_PASS_42"
	socCreated := mustOK("identity.recovery.createSocialShares", map[string]any{
		"threshold":           2,
		"custodian_user_ids":  []string{"cust-1", "cust-2", "cust-3"},
		"recovery_passphrase": secretPass,
	})
	if socCreated["recovery_id"] != "rec-m8-social" || socCreated["total_shares"].(float64) != 3 {
		t.Fatalf("unexpected createSocialShares: %+v", socCreated)
	}

	badShareErr := mustFail("identity.recovery.recoverSocialShares", map[string]any{
		"share_payloads": []string{"!!!NOT_VALID_BASE64_SECRET_PAYLOAD!!!"},
	})
	if strings.Contains(badShareErr, "NOT_VALID_BASE64_SECRET_PAYLOAD") {
		t.Fatalf("CRITICAL: raw share payload echoed in error: %q", badShareErr)
	}

	rawJSONShare := `{"owner_user_id":"user-alice","share_index":1,"data_b64":"SECRET_JSON_SHARE_1"}`
	b64Share := base64.StdEncoding.EncodeToString([]byte(`{"owner_user_id":"user-alice","share_index":2,"data_b64":"SECRET_B64_SHARE_2"}`))
	socRecovered := mustOK("identity.recovery.recoverSocialShares", map[string]any{
		"owner_user_id":       "user-alice",
		"share_payloads":      []string{rawJSONShare, b64Share},
		"recovery_passphrase": secretPass,
		"device_name":         "Social Recovered",
	})
	if socRecovered["shares_used"].(float64) != 2 {
		t.Fatalf("unexpected recoverSocialShares: %+v", socRecovered)
	}

	// 5. Bandwidth Governance get/set + input validation (below-floor upload, bad schedule minutes, start==end)
	bwGet := mustOK("network.bandwidth.get", nil)
	if bwGet["min_upload_floor_bps"].(float64) != 16384 {
		t.Fatalf("unexpected network.bandwidth.get: %+v", bwGet)
	}
	_ = mustFail("network.bandwidth.set", map[string]any{
		"policy": map[string]any{"upload_bps": 8192, "download_bps": 0},
	})
	_ = mustFail("network.bandwidth.set", map[string]any{
		"policy": map[string]any{
			"upload_bps": 0,
			"schedules": []map[string]any{
				{"start_minute": 1440, "end_minute": 360, "upload_bps": 0},
			},
		},
	})
	_ = mustFail("network.bandwidth.set", map[string]any{
		"policy": map[string]any{
			"upload_bps": 0,
			"schedules": []map[string]any{
				{"start_minute": 600, "end_minute": 600, "upload_bps": 0},
			},
		},
	})
	mockD.mu.Lock()
	if mockD.setBwCalls != 0 {
		t.Fatalf("expected 0 daemon SetBandwidthPolicy calls for invalid payloads, got %d", mockD.setBwCalls)
	}
	mockD.mu.Unlock()

	bwSet := mustOK("network.bandwidth.set", map[string]any{
		"policy": map[string]any{
			"upload_bps":   32768,
			"download_bps": 262144,
			"schedules": []map[string]any{
				{
					"label":        "overnight",
					"days_of_week": []int{0, 6},
					"start_hhmm":   "23:00",
					"end_hhmm":     "06:00",
					"upload_bps":   0,
					"download_bps": 0,
				},
			},
		},
	})
	polMap := bwSet["policy"].(map[string]any)
	scheds := polMap["schedules"].([]any)
	if len(scheds) != 1 || scheds[0].(map[string]any)["overnight"] != true {
		t.Fatalf("expected overnight schedule in response, got %+v", bwSet)
	}

	// 6. Diagnostics get, runGC, runAudit
	diagGet := mustOK("diagnostics.get", nil)
	if diagGet["nat_reachability"] != "PUBLIC" || diagGet["dcutr_upgrades_total"].(float64) != 12 {
		t.Fatalf("unexpected diagnostics.get: %+v", diagGet)
	}
	gcRes := mustOK("diagnostics.runGC", map[string]any{"dry_run": false})
	if gcRes["reclaimed_files"].(float64) != 3 {
		t.Fatalf("unexpected diagnostics.runGC: %+v", gcRes)
	}
	auditRes := mustOK("diagnostics.runAudit", map[string]any{"group_id": "grp-jazz", "skip_repair": false})
	if auditRes["repaired_chunks"].(float64) != 1 || auditRes["files_checked"].(float64) != 25 {
		t.Fatalf("unexpected diagnostics.runAudit: %+v", auditRes)
	}

	// 7. Strict secret hygiene verification across logs AND emitted push events.
	eventsMu.Lock()
	allEvents := strings.Join(events, "\n")
	eventsMu.Unlock()
	combined := logBuf.String() + "\n" + allEvents
	for _, secret := range []string{
		"abandon abandon",
		badMnemonicWord,
		"SECRET_ROUTER_PAIRING_URI_TOKEN_001",
		"SECRET_JOIN_URI_M8_TEST",
		secretPass,
		"SECRET_JSON_SHARE_1",
		"SECRET_B64_SHARE_2",
	} {
		if strings.Contains(combined, secret) {
			t.Fatalf("CRITICAL: secret %q leaked into router logs or push events", secret)
		}
	}
}
