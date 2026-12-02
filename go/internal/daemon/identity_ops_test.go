package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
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
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type mockIdentityDaemonServer struct {
	pbv1.UnimplementedDaemonServiceServer

	mu       sync.Mutex
	sessions map[string]*pbv1.PairingSessionInfo
	devices  []*pbv1.DeviceRecord
	mnemonic string
}

func newMockIdentityDaemonServer() *mockIdentityDaemonServer {
	return &mockIdentityDaemonServer{
		sessions: make(map[string]*pbv1.PairingSessionInfo),
		devices: []*pbv1.DeviceRecord{
			{
				DeviceId:   "dev-active-1",
				UserId:     "user-alice",
				DeviceName: "Studio Desktop",
				Status:     pbv1.DeviceStatus_DEVICE_STATUS_ACTIVE,
				IssuedAt:   1700000100,
			},
			{
				DeviceId:   "dev-revoked-2",
				UserId:     "user-alice",
				DeviceName: "Old Tablet",
				Status:     pbv1.DeviceStatus_DEVICE_STATUS_REVOKED,
				IssuedAt:   1690000000,
				RevokedAt:  1700000050,
			},
		},
		mnemonic: "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon art",
	}
}

func (m *mockIdentityDaemonServer) GetNodeStatus(context.Context, *pbv1.GetNodeStatusRequest) (*pbv1.GetNodeStatusResponse, error) {
	return &pbv1.GetNodeStatusResponse{
		Version:           "0.8.0-m7-test",
		UserId:            "user-alice",
		NodePeerId:        "dev-active-1",
		DeviceName:        "Studio Desktop",
		HttpStreamBaseUrl: "http://127.0.0.1:17420",
	}, nil
}

func (m *mockIdentityDaemonServer) WatchEvents(_ *pbv1.WatchEventsRequest, stream grpc.ServerStreamingServer[pbv1.WatchEvent]) error {
	<-stream.Context().Done()
	return stream.Context().Err()
}

func (m *mockIdentityDaemonServer) CreatePairingSession(_ context.Context, req *pbv1.CreatePairingSessionRequest) (*pbv1.CreatePairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess := &pbv1.PairingSessionInfo{
		SessionId:       "pair-sess-1",
		Role:            "host",
		State:           pbv1.PairingSessionState_PAIRING_STATE_AWAITING_SAS_CONFIRM,
		PairingUri:      "peerpolis://pair?v=1&d=SECRET_PAIRING_TOKEN_PAYLOAD_12345",
		QrAscii:         "██  ██",
		SasNumeric:      "482-915",
		SasWords:        "alpha bravo charlie delta",
		LocalDeviceName: req.GetDeviceName(),
		PeerDeviceName:  "Android Phone",
		PeerDeviceId:    "dev-phone-9",
		ExpiresAt:       time.Now().Add(time.Duration(max(req.GetTtlSeconds(), int64(300))) * time.Second).Unix(),
	}
	m.sessions[sess.SessionId] = sess
	return &pbv1.CreatePairingSessionResponse{Session: sess}, nil
}

func (m *mockIdentityDaemonServer) JoinPairingSession(_ context.Context, req *pbv1.JoinPairingSessionRequest) (*pbv1.JoinPairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess := &pbv1.PairingSessionInfo{
		SessionId:       "pair-join-1",
		Role:            "joiner",
		State:           pbv1.PairingSessionState_PAIRING_STATE_AWAITING_SAS_CONFIRM,
		SasNumeric:      "482-915",
		SasWords:        "alpha bravo charlie delta",
		LocalDeviceName: req.GetDeviceName(),
		PeerDeviceName:  "Studio Desktop",
		ExpiresAt:       time.Now().Add(5 * time.Minute).Unix(),
	}
	m.sessions[sess.SessionId] = sess
	return &pbv1.JoinPairingSessionResponse{Session: sess}, nil
}

func (m *mockIdentityDaemonServer) ConfirmPairingSAS(_ context.Context, req *pbv1.ConfirmPairingSASRequest) (*pbv1.ConfirmPairingSASResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[req.GetSessionId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "session not found")
	}
	if req.GetAccept() {
		sess.State = pbv1.PairingSessionState_PAIRING_STATE_COMPLETED
		sess.IssuedCertificate = &pbv1.DeviceCertificate{
			DeviceId:   "dev-phone-9",
			DeviceName: "Android Phone",
			IssuedAt:   1700001234,
		}
	} else {
		sess.State = pbv1.PairingSessionState_PAIRING_STATE_REJECTED
	}
	return &pbv1.ConfirmPairingSASResponse{Session: sess}, nil
}

func (m *mockIdentityDaemonServer) GetPairingSession(_ context.Context, req *pbv1.GetPairingSessionRequest) (*pbv1.GetPairingSessionResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sess, ok := m.sessions[req.GetSessionId()]
	if !ok {
		return nil, status.Error(codes.NotFound, "session not found")
	}
	return &pbv1.GetPairingSessionResponse{Session: sess}, nil
}

func (m *mockIdentityDaemonServer) ListDevices(_ context.Context, req *pbv1.ListDevicesRequest) (*pbv1.ListDevicesResponse, error) {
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

func (m *mockIdentityDaemonServer) RevokeDevice(_ context.Context, req *pbv1.RevokeDeviceRequest) (*pbv1.RevokeDeviceResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devices {
		if d.GetDeviceId() == req.GetDeviceId() {
			d.Status = pbv1.DeviceStatus_DEVICE_STATUS_REVOKED
			d.RevokedAt = 1700009999
			return &pbv1.RevokeDeviceResponse{
				Revocation: &pbv1.DeviceRevocationEvent{
					RevocationId:    "rev-001",
					RevokedDeviceId: d.GetDeviceId(),
					Reason:          req.GetReason(),
					RevokedAt:       1700009999,
				},
				GroupsNotified: 3,
				GroupsRotated:  2,
			}, nil
		}
	}
	return nil, status.Error(codes.NotFound, "device not found")
}

func (m *mockIdentityDaemonServer) ExportMnemonic(context.Context, *pbv1.ExportMnemonicRequest) (*pbv1.ExportMnemonicResponse, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return &pbv1.ExportMnemonicResponse{
		UserId:   "user-alice",
		Mnemonic: m.mnemonic,
	}, nil
}

func (m *mockIdentityDaemonServer) RecoverFromMnemonic(_ context.Context, req *pbv1.RecoverFromMnemonicRequest) (*pbv1.RecoverFromMnemonicResponse, error) {
	return &pbv1.RecoverFromMnemonicResponse{
		UserId:   "user-alice",
		DeviceId: "dev-recovered-1",
		DeviceCertificate: &pbv1.DeviceCertificate{
			DeviceId:   "dev-recovered-1",
			DeviceName: req.GetDeviceName(),
			IssuedAt:   1700010000,
		},
	}, nil
}

func (m *mockIdentityDaemonServer) CreateSocialRecoveryShares(_ context.Context, req *pbv1.CreateSocialRecoverySharesRequest) (*pbv1.CreateSocialRecoverySharesResponse, error) {
	shares := make([]*pbv1.SocialRecoveryShare, 0, len(req.GetCustodianUserIds()))
	for i, cid := range req.GetCustodianUserIds() {
		shares = append(shares, &pbv1.SocialRecoveryShare{
			Version:         1,
			RecoveryId:      "rec-social-1",
			OwnerUserId:     "user-alice",
			CustodianUserId: cid,
			ShareIndex:      uint32(i + 1),
			Threshold:       req.GetThreshold(),
			TotalShares:     uint32(len(req.GetCustodianUserIds())),
			EncryptedShare:  []byte("SUPER_SECRET_ENCRYPTED_SHARE_BYTES"),
			CreatedAt:       1700011000,
		})
	}
	return &pbv1.CreateSocialRecoverySharesResponse{
		RecoveryId:          "rec-social-1",
		OwnerUserId:         "user-alice",
		Threshold:           req.GetThreshold(),
		TotalShares:         uint32(len(shares)),
		DeliveredCustodians: append([]string(nil), req.GetCustodianUserIds()...),
		Shares:              shares,
	}, nil
}

func (m *mockIdentityDaemonServer) RecoverFromSocialShares(_ context.Context, req *pbv1.RecoverFromSocialSharesRequest) (*pbv1.RecoverFromSocialSharesResponse, error) {
	used := uint32(len(req.GetSharePayloads()) + len(req.GetCustodianAddrs()))
	return &pbv1.RecoverFromSocialSharesResponse{
		UserId:   "user-alice",
		DeviceId: "dev-social-rec-1",
		DeviceCertificate: &pbv1.DeviceCertificate{
			DeviceId:   "dev-social-rec-1",
			DeviceName: req.GetDeviceName(),
		},
		SharesUsed: used,
	}, nil
}

func TestIdentityOpsWrappersAndSecretHygiene(t *testing.T) {
	t.Parallel()

	srv := newMockIdentityDaemonServer()
	sockPath := filepath.Join(t.TempDir(), "identity.sock")
	lis, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("listen unix: %v", err)
	}
	gSrv := grpc.NewServer()
	pbv1.RegisterDaemonServiceServer(gSrv, srv)
	go func() { _ = gSrv.Serve(lis) }()
	defer gSrv.Stop()

	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, &slog.HandlerOptions{Level: slog.LevelDebug}))

	client := NewClient(ClientOptions{
		GRPCAddr:       "unix://" + sockPath,
		InitialBackoff: 20 * time.Millisecond,
		MaxBackoff:     100 * time.Millisecond,
		Logger:         logger,
	})
	client.Start(context.Background())
	defer client.Close()

	waitForCondition(t, 3*time.Second, "identity mock daemon connect", func() bool { return client.IsConnected() })
	ctx := context.Background()

	// 1. Pairing create, status, confirm (accept)
	created, err := client.CreatePairingSession(ctx, 300, "Studio Desktop")
	if err != nil || created.GetSessionId() != "pair-sess-1" || FormatPairingSessionState(created.GetState()) != "AWAITING_SAS_CONFIRM" {
		t.Fatalf("CreatePairingSession unexpected: %+v err=%v", created, err)
	}
	polled, err := client.GetPairingSession(ctx, "pair-sess-1")
	if err != nil || polled.GetSasNumeric() != "482-915" {
		t.Fatalf("GetPairingSession unexpected: %+v err=%v", polled, err)
	}
	confirmed, err := client.ConfirmPairingSAS(ctx, "pair-sess-1", true, "482-915")
	if err != nil || FormatPairingSessionState(confirmed.GetState()) != "COMPLETED" {
		t.Fatalf("ConfirmPairingSAS accept unexpected: %+v err=%v", confirmed, err)
	}

	// 2. Join pairing + reject
	joined, err := client.JoinPairingSession(ctx, "peerpolis://pair?v=1&d=SECRET_JOIN_URI_TOKEN", "Travel Laptop")
	if err != nil || joined.GetRole() != "joiner" {
		t.Fatalf("JoinPairingSession unexpected: %+v err=%v", joined, err)
	}
	rejected, err := client.ConfirmPairingSAS(ctx, joined.GetSessionId(), false, "")
	if err != nil || FormatPairingSessionState(rejected.GetState()) != "REJECTED" {
		t.Fatalf("ConfirmPairingSAS reject unexpected: %+v err=%v", rejected, err)
	}

	// 3. ListDevices active-only vs include_revoked + RevokeDevice
	activeOnly, err := client.ListDevices(ctx, false)
	if err != nil || len(activeOnly) != 1 || FormatDeviceStatus(activeOnly[0].GetStatus()) != "ACTIVE" {
		t.Fatalf("ListDevices(false) unexpected: %+v err=%v", activeOnly, err)
	}
	withRevoked, err := client.ListDevices(ctx, true)
	if err != nil || len(withRevoked) != 2 {
		t.Fatalf("ListDevices(true) unexpected: %+v err=%v", withRevoked, err)
	}
	revResp, err := client.RevokeDevice(ctx, "dev-active-1", "lost device")
	if err != nil || revResp.GetGroupsRotated() != 2 || revResp.GetGroupsNotified() != 3 {
		t.Fatalf("RevokeDevice unexpected: %+v err=%v", revResp, err)
	}

	// 4. BIP-39 ExportMnemonic & RecoverFromMnemonic
	expResp, err := client.ExportMnemonic(ctx)
	if err != nil || expResp.GetUserId() != "user-alice" || len(strings.Fields(expResp.GetMnemonic())) != 24 {
		t.Fatalf("ExportMnemonic unexpected: err=%v", err)
	}
	recResp, err := client.RecoverFromMnemonic(ctx, expResp.GetMnemonic(), "Recovered Laptop")
	if err != nil || recResp.GetDeviceId() != "dev-recovered-1" {
		t.Fatalf("RecoverFromMnemonic unexpected: %+v err=%v", recResp, err)
	}

	// 5. Shamir Social Recovery Create & Recover + validation checks
	if _, err := client.CreateSocialRecoveryShares(ctx, &pbv1.CreateSocialRecoverySharesRequest{
		Threshold:        1,
		CustodianUserIds: []string{"u1", "u2"},
	}); err == nil {
		t.Fatal("expected error for threshold < 2")
	}
	if _, err := client.CreateSocialRecoveryShares(ctx, &pbv1.CreateSocialRecoverySharesRequest{
		Threshold:        3,
		CustodianUserIds: []string{"u1", "u2"},
	}); err == nil {
		t.Fatal("expected error for threshold > custodian count")
	}
	secretPass := "SUPER_SECRET_RECOVERY_PASSPHRASE_99"
	socCreate, err := client.CreateSocialRecoveryShares(ctx, &pbv1.CreateSocialRecoverySharesRequest{
		Threshold:          2,
		CustodianUserIds:   []string{"cust-bob", "cust-carol", "cust-dave"},
		RecoveryPassphrase: secretPass,
	})
	if err != nil || socCreate.GetTotalShares() != 3 || socCreate.GetThreshold() != 2 {
		t.Fatalf("CreateSocialRecoveryShares unexpected: %+v err=%v", socCreate, err)
	}
	secretShare := `{"owner_user_id":"user-alice","share_index":1,"data_b64":"SECRET_SHARE_DATA_XYZ"}`
	socRec, err := client.RecoverFromSocialShares(ctx, &pbv1.RecoverFromSocialSharesRequest{
		OwnerUserId:        "user-alice",
		SharePayloads:      [][]byte{[]byte(secretShare)},
		RecoveryPassphrase: secretPass,
		DeviceName:         "Recovered Phone",
	})
	if err != nil || socRec.GetSharesUsed() != 1 {
		t.Fatalf("RecoverFromSocialShares unexpected: %+v err=%v", socRec, err)
	}

	// 6. Strict Secret Hygiene assertion: none of the sensitive secrets may appear in slog logs.
	logs := logBuf.String()
	for _, secret := range []string{
		"abandon abandon",
		"SECRET_PAIRING_TOKEN_PAYLOAD_12345",
		"SECRET_JOIN_URI_TOKEN",
		secretPass,
		"SECRET_SHARE_DATA_XYZ",
		"SUPER_SECRET_ENCRYPTED_SHARE_BYTES",
	} {
		if strings.Contains(logs, secret) {
			t.Fatalf("CRITICAL: secret %q leaked into daemon client logs:\n%s", secret, logs)
		}
	}
}

func TestEncodeQRPNGDataURI(t *testing.T) {
	t.Parallel()

	if _, err := EncodeQRPNGDataURI("", 6); err == nil {
		t.Fatal("expected error on empty QR payload")
	}
	if _, err := EncodeQRPNGDataURI(strings.Repeat("a", 900), 6); err == nil {
		t.Fatal("expected error on oversized QR payload (> 858 bytes)")
	}

	cases := []struct {
		name    string
		payload string
		scale   int
	}{
		{
			name:    "compact_pairing_uri",
			payload: "peerpolis://pair?v=1&d=eyJzIjoic2Vzc2lvbi0xIiwidCI6ImFiY2QiLCJhIjpbIi9pcDQvMTI3LjAuMC4xL3RjcC80MDAxL3AycC8xMkQzS29vVyJdLCJlIjoxNzAwMDAwMDAwfQ",
			scale:   6,
		},
		{
			name:    "long_multiaddr_pairing_uri_over_300_bytes",
			payload: "peerpolis://pair?v=1&d=" + strings.Repeat("QUJDREVGR0hJSktMTU5PUFFSU1RVVldYWVo0NTY3ODkw", 8),
			scale:   4,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dataURI, err := EncodeQRPNGDataURI(tc.payload, tc.scale)
			if err != nil {
				t.Fatalf("EncodeQRPNGDataURI failed: %v", err)
			}
			const prefix = "data:image/png;base64,"
			if !strings.HasPrefix(dataURI, prefix) {
				t.Fatalf("expected prefix %q, got %q", prefix, dataURI[:min(len(dataURI), 32)])
			}
			rawPNG, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(dataURI, prefix))
			if err != nil {
				t.Fatalf("base64 decode failed: %v", err)
			}
			img, err := png.Decode(bytes.NewReader(rawPNG))
			if err != nil {
				t.Fatalf("png.Decode failed: %v", err)
			}
			b := img.Bounds()
			if b.Dx() <= 0 || b.Dx() != b.Dy() {
				t.Fatalf("expected non-empty square PNG, got %dx%d", b.Dx(), b.Dy())
			}

			// Quiet zone corner pixel (0,0) must be white.
			r, g, bl, a := img.At(0, 0).RGBA()
			if r != 0xffff || g != 0xffff || bl != 0xffff || a != 0xffff {
				t.Fatalf("expected white quiet-zone corner pixel, got rgba(%x,%x,%x,%x)", r, g, bl, a)
			}

			// Verify both dark and light modules exist inside the QR code.
			hasDark := false
			hasLight := false
			for y := 0; y < b.Dy(); y += tc.scale {
				for x := 0; x < b.Dx(); x += tc.scale {
					pr, pg, pb, _ := img.At(x, y).RGBA()
					if pr == 0 && pg == 0 && pb == 0 {
						hasDark = true
					} else if pr == 0xffff && pg == 0xffff && pb == 0xffff {
						hasLight = true
					}
				}
			}
			if !hasDark || !hasLight {
				t.Fatalf("expected both dark and light QR modules (hasDark=%v hasLight=%v)", hasDark, hasLight)
			}
		})
	}
}
