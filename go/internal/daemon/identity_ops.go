package daemon

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

const (
	// DefaultQRModulePixels is the default pixel width/height per QR module.
	DefaultQRModulePixels = 6
	// MaxQRModulePixels bounds rendered PNG size for UI safety.
	MaxQRModulePixels = 16
	// qrQuietZoneModules is the ISO/IEC 18004 standard 4-module white border.
	qrQuietZoneModules = 4
)

// CreatePairingSession starts a host-side QR/SAS device pairing session on peerpolisd.
func (c *Client) CreatePairingSession(ctx context.Context, ttlSeconds int64, deviceName string) (*pbv1.PairingSessionInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if ttlSeconds < 0 {
		return nil, errors.New("ttl_seconds must be non-negative")
	}
	resp, err := svc.CreatePairingSession(ctx, &pbv1.CreatePairingSessionRequest{
		TtlSeconds: ttlSeconds,
		DeviceName: strings.TrimSpace(deviceName),
	})
	if err != nil {
		return nil, err
	}
	return resp.GetSession(), nil
}

// JoinPairingSession connects to a host pairing session using its pairing URI.
// Never echoes the pairing URI in errors or logs.
func (c *Client) JoinPairingSession(ctx context.Context, pairingURI, deviceName string) (*pbv1.PairingSessionInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	uri := strings.TrimSpace(pairingURI)
	if uri == "" {
		return nil, errors.New("pairing_uri must not be empty")
	}
	resp, err := svc.JoinPairingSession(ctx, &pbv1.JoinPairingSessionRequest{
		PairingUri: uri,
		DeviceName: strings.TrimSpace(deviceName),
	})
	if err != nil {
		return nil, err
	}
	return resp.GetSession(), nil
}

// ConfirmPairingSAS accepts or rejects a pairing session after visual SAS verification.
func (c *Client) ConfirmPairingSAS(ctx context.Context, sessionID string, accept bool, expectedSAS string) (*pbv1.PairingSessionInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return nil, errors.New("session_id must not be empty")
	}
	resp, err := svc.ConfirmPairingSAS(ctx, &pbv1.ConfirmPairingSASRequest{
		SessionId:   id,
		Accept:      accept,
		ExpectedSas: strings.TrimSpace(expectedSAS),
	})
	if err != nil {
		return nil, err
	}
	return resp.GetSession(), nil
}

// GetPairingSession polls the current state of an active or finished pairing session.
func (c *Client) GetPairingSession(ctx context.Context, sessionID string) (*pbv1.PairingSessionInfo, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(sessionID)
	if id == "" {
		return nil, errors.New("session_id must not be empty")
	}
	resp, err := svc.GetPairingSession(ctx, &pbv1.GetPairingSessionRequest{
		SessionId: id,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetSession(), nil
}

// ListDevices returns linked devices for the current root user identity.
func (c *Client) ListDevices(ctx context.Context, includeRevoked bool) ([]*pbv1.DeviceRecord, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	resp, err := svc.ListDevices(ctx, &pbv1.ListDevicesRequest{
		IncludeRevoked: includeRevoked,
	})
	if err != nil {
		return nil, err
	}
	return resp.GetDevices(), nil
}

// RevokeDevice revokes a linked device and triggers group key rotation across shared groups.
func (c *Client) RevokeDevice(ctx context.Context, deviceID, reason string) (*pbv1.RevokeDeviceResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	id := strings.TrimSpace(deviceID)
	if id == "" {
		return nil, errors.New("device_id must not be empty")
	}
	return svc.RevokeDevice(ctx, &pbv1.RevokeDeviceRequest{
		DeviceId: id,
		Reason:   strings.TrimSpace(reason),
	})
}

// ExportMnemonic retrieves the 24-word BIP-39 recovery mnemonic from peerpolisd.
// Callers must never log the returned mnemonic.
func (c *Client) ExportMnemonic(ctx context.Context) (*pbv1.ExportMnemonicResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	return svc.ExportMnemonic(ctx, &pbv1.ExportMnemonicRequest{})
}

// RecoverFromMnemonic recovers the root identity from a 24-word BIP-39 mnemonic.
// Never echoes the mnemonic in errors or logs.
func (c *Client) RecoverFromMnemonic(ctx context.Context, mnemonic, deviceName string) (*pbv1.RecoverFromMnemonicResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(mnemonic)
	if trimmed == "" {
		return nil, errors.New("mnemonic must not be empty")
	}
	return svc.RecoverFromMnemonic(ctx, &pbv1.RecoverFromMnemonicRequest{
		Mnemonic:   trimmed,
		DeviceName: strings.TrimSpace(deviceName),
	})
}

// CreateSocialRecoveryShares splits the root identity seed into M-of-N encrypted Shamir shares
// for trusted Tier 1 custodians.
func (c *Client) CreateSocialRecoveryShares(ctx context.Context, req *pbv1.CreateSocialRecoverySharesRequest) (*pbv1.CreateSocialRecoverySharesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("create social recovery shares request must not be nil")
	}
	n := len(req.GetCustodianUserIds())
	if req.GetThreshold() < 2 {
		return nil, errors.New("threshold must be at least 2")
	}
	if n < int(req.GetThreshold()) {
		return nil, fmt.Errorf("threshold (%d) cannot exceed custodian count (%d)", req.GetThreshold(), n)
	}
	if n > 255 {
		return nil, errors.New("custodian count cannot exceed 255")
	}
	return svc.CreateSocialRecoveryShares(ctx, req)
}

// RecoverFromSocialShares reconstructs the root identity from M Tier 1 custodian shares.
func (c *Client) RecoverFromSocialShares(ctx context.Context, req *pbv1.RecoverFromSocialSharesRequest) (*pbv1.RecoverFromSocialSharesResponse, error) {
	svc, err := c.activeService()
	if err != nil {
		return nil, err
	}
	if req == nil {
		return nil, errors.New("recover from social shares request must not be nil")
	}
	if len(req.GetCustodianAddrs()) == 0 && len(req.GetSharePayloads()) == 0 {
		return nil, errors.New("at least one custodian_addr or share_payload is required")
	}
	return svc.RecoverFromSocialShares(ctx, req)
}

// FormatPairingSessionState maps pbv1.PairingSessionState to a canonical status string.
func FormatPairingSessionState(s pbv1.PairingSessionState) string {
	switch s {
	case pbv1.PairingSessionState_PAIRING_STATE_WAITING_FOR_PEER:
		return "WAITING_FOR_PEER"
	case pbv1.PairingSessionState_PAIRING_STATE_AWAITING_SAS_CONFIRM:
		return "AWAITING_SAS_CONFIRM"
	case pbv1.PairingSessionState_PAIRING_STATE_COMPLETED:
		return "COMPLETED"
	case pbv1.PairingSessionState_PAIRING_STATE_REJECTED:
		return "REJECTED"
	case pbv1.PairingSessionState_PAIRING_STATE_EXPIRED:
		return "EXPIRED"
	case pbv1.PairingSessionState_PAIRING_STATE_FAILED:
		return "FAILED"
	default:
		return "UNSPECIFIED"
	}
}

// FormatDeviceStatus maps pbv1.DeviceStatus to a canonical status badge string.
func FormatDeviceStatus(s pbv1.DeviceStatus) string {
	switch s {
	case pbv1.DeviceStatus_DEVICE_STATUS_ACTIVE:
		return "ACTIVE"
	case pbv1.DeviceStatus_DEVICE_STATUS_REVOKED:
		return "REVOKED"
	default:
		return "UNSPECIFIED"
	}
}

// ==========================================
// Pure-Go ISO/IEC 18004 QR Code PNG Generator (CGO_ENABLED=0, Zero External Deps)
// ==========================================

type qrVersionSpec struct {
	version        int
	size           int
	dataCodewords  int
	ecPerBlock     int
	blocksGroup1   int
	dataPerBlockG1 int
	blocksGroup2   int
	dataPerBlockG2 int
	alignCenters   []int
}

// Level-L QR code specifications for Versions 1..20 (ISO/IEC 18004 Table 9 & Annex E).
// Supports byte-mode payloads up to 858 bytes.
var qrSpecsL = []qrVersionSpec{
	{1, 21, 19, 7, 1, 19, 0, 0, nil},
	{2, 25, 34, 10, 1, 34, 0, 0, []int{6, 18}},
	{3, 29, 55, 15, 1, 55, 0, 0, []int{6, 22}},
	{4, 33, 80, 20, 1, 80, 0, 0, []int{6, 26}},
	{5, 37, 108, 26, 1, 108, 0, 0, []int{6, 30}},
	{6, 41, 136, 18, 2, 68, 0, 0, []int{6, 34}},
	{7, 45, 156, 20, 2, 78, 0, 0, []int{6, 22, 38}},
	{8, 49, 194, 24, 2, 97, 0, 0, []int{6, 24, 42}},
	{9, 53, 232, 30, 2, 116, 0, 0, []int{6, 26, 46}},
	{10, 57, 274, 18, 2, 68, 2, 69, []int{6, 28, 50}},
	{11, 61, 324, 20, 4, 81, 0, 0, []int{6, 30, 54}},
	{12, 65, 370, 24, 2, 92, 2, 93, []int{6, 32, 58}},
	{13, 69, 428, 26, 4, 107, 0, 0, []int{6, 34, 62}},
	{14, 73, 461, 30, 3, 115, 1, 116, []int{6, 26, 46, 66}},
	{15, 77, 523, 22, 5, 87, 1, 88, []int{6, 26, 48, 70}},
	{16, 81, 589, 24, 5, 98, 1, 99, []int{6, 26, 50, 74}},
	{17, 85, 647, 28, 1, 107, 5, 108, []int{6, 30, 54, 78}},
	{18, 89, 721, 30, 5, 120, 1, 121, []int{6, 30, 56, 82}},
	{19, 93, 795, 28, 3, 113, 4, 114, []int{6, 30, 58, 86}},
	{20, 97, 861, 28, 3, 107, 5, 108, []int{6, 34, 62, 90}},
}

func selectQRVersion(dataLen int) (qrVersionSpec, error) {
	if dataLen <= 0 {
		return qrVersionSpec{}, errors.New("qr payload must not be empty")
	}
	for _, spec := range qrSpecsL {
		countBits := 8
		if spec.version >= 10 {
			countBits = 16
		}
		neededBits := 4 + countBits + dataLen*8
		if neededBits <= spec.dataCodewords*8 {
			return spec, nil
		}
	}
	return qrVersionSpec{}, fmt.Errorf("qr payload length %d exceeds max capacity (858 bytes)", dataLen)
}

// EncodeQRMatrix encodes payload into a square boolean QR module matrix (true = dark module)
// using ISO/IEC 18004 Byte mode, Error Correction Level L, and Mask 0.
func EncodeQRMatrix(payload []byte) ([][]bool, error) {
	spec, err := selectQRVersion(len(payload))
	if err != nil {
		return nil, err
	}

	var bits []byte
	appendBits := func(val, count int) {
		for i := count - 1; i >= 0; i-- {
			bits = append(bits, byte((val>>uint(i))&1))
		}
	}
	// Byte mode indicator (0100) + character count indicator + payload bytes.
	appendBits(0b0100, 4)
	if spec.version >= 10 {
		appendBits(len(payload), 16)
	} else {
		appendBits(len(payload), 8)
	}
	for _, b := range payload {
		appendBits(int(b), 8)
	}

	totalDataBits := spec.dataCodewords * 8
	termLen := totalDataBits - len(bits)
	if termLen > 4 {
		termLen = 4
	}
	appendBits(0, termLen)
	for len(bits)%8 != 0 {
		bits = append(bits, 0)
	}

	dataCW := make([]byte, 0, spec.dataCodewords)
	for i := 0; i < len(bits); i += 8 {
		var b byte
		for j := 0; j < 8; j++ {
			b = (b << 1) | bits[i+j]
		}
		dataCW = append(dataCW, b)
	}
	padBytes := [2]byte{0xEC, 0x11}
	for i := 0; len(dataCW) < spec.dataCodewords; i++ {
		dataCW = append(dataCW, padBytes[i%2])
	}

	// Split into RS blocks and compute error correction codewords over GF(256) poly 0x11D.
	var dataBlocks [][]byte
	var ecBlocks [][]byte
	offset := 0
	for b := 0; b < spec.blocksGroup1; b++ {
		blk := dataCW[offset : offset+spec.dataPerBlockG1]
		offset += spec.dataPerBlockG1
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, qrReedSolomon(blk, spec.ecPerBlock))
	}
	for b := 0; b < spec.blocksGroup2; b++ {
		blk := dataCW[offset : offset+spec.dataPerBlockG2]
		offset += spec.dataPerBlockG2
		dataBlocks = append(dataBlocks, blk)
		ecBlocks = append(ecBlocks, qrReedSolomon(blk, spec.ecPerBlock))
	}

	// Interleave data codewords, then EC codewords.
	maxDataLen := spec.dataPerBlockG1
	if spec.dataPerBlockG2 > maxDataLen {
		maxDataLen = spec.dataPerBlockG2
	}
	interleaved := make([]byte, 0, spec.dataCodewords+spec.ecPerBlock*(spec.blocksGroup1+spec.blocksGroup2))
	for i := 0; i < maxDataLen; i++ {
		for _, blk := range dataBlocks {
			if i < len(blk) {
				interleaved = append(interleaved, blk[i])
			}
		}
	}
	for i := 0; i < spec.ecPerBlock; i++ {
		for _, ec := range ecBlocks {
			interleaved = append(interleaved, ec[i])
		}
	}

	size := spec.size
	modules := make([][]bool, size)
	isFunc := make([][]bool, size)
	for y := 0; y < size; y++ {
		modules[y] = make([]bool, size)
		isFunc[y] = make([]bool, size)
	}
	setFunc := func(x, y int, black bool) {
		if x >= 0 && x < size && y >= 0 && y < size {
			modules[y][x] = black
			isFunc[y][x] = true
		}
	}

	// Finder patterns + separators.
	drawFinder := func(cx, cy int) {
		for dy := -4; dy <= 4; dy++ {
			for dx := -4; dx <= 4; dx++ {
				dist := max(absInt(dx), absInt(dy))
				black := dist != 2 && dist != 4
				setFunc(cx+dx, cy+dy, black)
			}
		}
	}
	drawFinder(3, 3)
	drawFinder(size-4, 3)
	drawFinder(3, size-4)

	// Timing patterns.
	for i := 8; i < size-8; i++ {
		setFunc(i, 6, i%2 == 0)
		setFunc(6, i, i%2 == 0)
	}

	// Alignment patterns.
	for i, cy := range spec.alignCenters {
		for j, cx := range spec.alignCenters {
			if (i == 0 && j == 0) || (i == 0 && j == len(spec.alignCenters)-1) || (i == len(spec.alignCenters)-1 && j == 0) {
				continue
			}
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					dist := max(absInt(dx), absInt(dy))
					setFunc(cx+dx, cy+dy, dist != 1)
				}
			}
		}
	}

	// Reserve format info areas and dark module.
	for i := 0; i <= 8; i++ {
		if i != 6 {
			setFunc(8, i, false)
			setFunc(i, 8, false)
		}
	}
	for i := 0; i < 8; i++ {
		setFunc(size-1-i, 8, false)
		setFunc(8, size-1-i, false)
	}
	setFunc(8, size-8, true)

	// Version info for Versions 7..20.
	if spec.version >= 7 {
		rem := spec.version
		for i := 0; i < 12; i++ {
			rem = (rem << 1) ^ ((rem >> 11) * 0x1F25)
		}
		vBits := (spec.version << 12) | rem
		for i := 0; i < 18; i++ {
			bit := ((vBits >> uint(i)) & 1) != 0
			a := size - 11 + i%3
			b := i / 3
			setFunc(a, b, bit)
			setFunc(b, a, bit)
		}
	}

	// Place interleaved bits in zigzag order with Mask 0 ((x+y)%2 == 0).
	bitIdx := 0
	totalBits := len(interleaved) * 8
	for right := size - 1; right >= 1; right -= 2 {
		if right == 6 {
			right = 5
		}
		upward := ((right + 1) & 2) == 0
		for vert := 0; vert < size; vert++ {
			y := vert
			if upward {
				y = size - 1 - vert
			}
			for j := 0; j < 2; j++ {
				x := right - j
				if isFunc[y][x] {
					continue
				}
				var bit bool
				if bitIdx < totalBits {
					bit = ((interleaved[bitIdx/8] >> uint(7-(bitIdx%8))) & 1) != 0
					bitIdx++
				}
				if (x+y)%2 == 0 {
					bit = !bit
				}
				modules[y][x] = bit
			}
		}
	}

	// Write format bits for EC Level L (01) + Mask 0 (000).
	fmtData := (0b01 << 3) | 0b000
	rem := fmtData
	for i := 0; i < 10; i++ {
		rem = (rem << 1) ^ ((rem >> 9) * 0x537)
	}
	fmtBits := ((fmtData << 10) | rem) ^ 0x5412

	for i := 0; i <= 5; i++ {
		modules[i][8] = ((fmtBits >> uint(i)) & 1) != 0
	}
	modules[7][8] = ((fmtBits >> 6) & 1) != 0
	modules[8][8] = ((fmtBits >> 7) & 1) != 0
	modules[8][7] = ((fmtBits >> 8) & 1) != 0
	for i := 9; i < 15; i++ {
		modules[8][14-i] = ((fmtBits >> uint(i)) & 1) != 0
	}
	for i := 0; i < 8; i++ {
		modules[8][size-1-i] = ((fmtBits >> uint(i)) & 1) != 0
	}
	for i := 8; i < 15; i++ {
		modules[size-15+i][8] = ((fmtBits >> uint(i)) & 1) != 0
	}

	return modules, nil
}

// EncodeQRPNGDataURI encodes payload into a crisp black-on-white QR PNG formatted as a
// "data:image/png;base64,..." URI suitable for direct rendering in Qt6 QML Image without Qt6::Svg.
func EncodeQRPNGDataURI(payload string, modulePixels int) (string, error) {
	if payload == "" {
		return "", errors.New("qr payload must not be empty")
	}
	if modulePixels <= 0 {
		modulePixels = DefaultQRModulePixels
	}
	if modulePixels > MaxQRModulePixels {
		modulePixels = MaxQRModulePixels
	}

	matrix, err := EncodeQRMatrix([]byte(payload))
	if err != nil {
		return "", err
	}

	n := len(matrix)
	totalModules := n + 2*qrQuietZoneModules
	pxSize := totalModules * modulePixels

	palette := color.Palette{color.White, color.Black}
	img := image.NewPaletted(image.Rect(0, 0, pxSize, pxSize), palette)
	// Index 0 (color.White) is already filled across img.Pix by NewPaletted.
	for y := 0; y < n; y++ {
		pyBase := (y + qrQuietZoneModules) * modulePixels
		for x := 0; x < n; x++ {
			if !matrix[y][x] {
				continue
			}
			pxBase := (x + qrQuietZoneModules) * modulePixels
			for dy := 0; dy < modulePixels; dy++ {
				rowOff := (pyBase+dy)*img.Stride + pxBase
				for dx := 0; dx < modulePixels; dx++ {
					img.Pix[rowOff+dx] = 1
				}
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", fmt.Errorf("encode qr png: %w", err)
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func qrGFMul(a, b byte) byte {
	var p byte
	for i := 0; i < 8; i++ {
		if (b & 1) != 0 {
			p ^= a
		}
		hi := (a & 0x80) != 0
		a <<= 1
		if hi {
			a ^= 0x1D // QR GF(256) polynomial 0x11D
		}
		b >>= 1
	}
	return p
}

func qrReedSolomon(data []byte, degree int) []byte {
	gen := make([]byte, degree+1)
	gen[degree] = 1
	var root byte = 1
	for i := 0; i < degree; i++ {
		for j := 0; j < degree; j++ {
			gen[j] = qrGFMul(gen[j], root) ^ gen[j+1]
		}
		gen[degree] = qrGFMul(gen[degree], root)
		root = qrGFMul(root, 0x02)
	}
	rem := make([]byte, degree)
	for _, b := range data {
		factor := b ^ rem[0]
		copy(rem, rem[1:])
		rem[degree-1] = 0
		for j := 0; j < degree; j++ {
			rem[j] ^= qrGFMul(gen[j+1], factor)
		}
	}
	return rem
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
