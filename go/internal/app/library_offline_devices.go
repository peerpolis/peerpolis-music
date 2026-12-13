package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/library"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI Milestone 75.1: cross-device offline inventory.
//
// Every client publishes a bounded snapshot of its verified offline inventory
// into the daemon's Tier 0 self-group (Core M42). Other devices of the same user
// then read the latest snapshot per device. This file owns publishing, the
// opaque device references and the per-device item projection. Device ids never
// reach QML: peers are addressed by a per-process HMAC token and a sanitized
// label only.

const (
	offlineDevicePeerKind       = "peer_device"
	offlineOriginPeerDevice     = "peer_device"
	offlineReasonPeerPublished  = "remote_device_published"
	offlineInventoryPublishAge  = 10 * time.Minute
	offlineInventoryPublishWait = 25 * time.Second
	offlineInventoryPublishTick = 3 * time.Minute
	offlinePeerMaxAgeDays       = 30
	offlinePeerInventoryMax     = 2000
)

// offlineDeviceRef derives the opaque, per-process reference for a device id.
func offlineDeviceRef(deviceID string) string {
	deviceID = strings.TrimSpace(deviceID)
	if deviceID == "" {
		return ""
	}
	mac := hmac.New(sha256.New, offlineFileKey)
	mac.Write([]byte("device\x1f" + deviceID))
	return "d_" + hex.EncodeToString(mac.Sum(nil))[:12]
}

// offlinePeerDevice is one other device's published inventory.
type offlinePeerDevice struct {
	ref   string
	label string
	state *pbv1.LibraryInventoryStateV1
	age   time.Duration
}

// offlinePeerDevices returns the latest inventory per other device. It returns
// supported=false when the connected daemon predates the Core M42 contract.
func (r *Router) offlinePeerDevices(ctx context.Context) ([]offlinePeerDevice, bool) {
	if r == nil || r.daemonClient == nil || !r.daemonClient.IsConnected() ||
		!r.daemonClient.SupportsLibrary() {
		return nil, false
	}
	resp, err := r.daemonClient.GetLibraryInventoryState(ctx, offlinePeerMaxAgeDays)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return nil, false
		}
		return nil, false
	}
	if resp == nil {
		return nil, true
	}
	selfName := ""
	if st := r.daemonClient.Status(); st.DeviceName != "" {
		selfName = sanitizeOfflineDeviceLabel(st.DeviceName)
	}
	now := time.Now().UTC()
	peers := make([]offlinePeerDevice, 0, len(resp.GetStates()))
	for _, state := range resp.GetStates() {
		if state == nil {
			continue
		}
		deviceID := strings.TrimSpace(state.GetDeviceId())
		if deviceID == "" {
			continue
		}
		label := sanitizeOfflineDeviceLabel(state.GetDeviceName())
		// The connected daemon's own inventory is already represented by the
		// "remote" device (per-pin projection); avoid showing it twice.
		if selfName != "" && label == selfName {
			continue
		}
		if label == "" {
			label = "Another device"
		}
		age := time.Duration(0)
		if state.GetUpdatedAtMs() > 0 {
			age = now.Sub(time.UnixMilli(state.GetUpdatedAtMs()))
			if age < 0 {
				age = 0
			}
		}
		peers = append(peers, offlinePeerDevice{
			ref:   offlineDeviceRef(deviceID),
			label: label,
			state: state,
			age:   age,
		})
	}
	sort.SliceStable(peers, func(i, j int) bool {
		return peers[i].state.GetUpdatedAtMs() > peers[j].state.GetUpdatedAtMs()
	})
	return peers, true
}

// offlinePeerViews projects peers into the device chip list.
func offlinePeerViews(peers []offlinePeerDevice) []offlineDeviceView {
	out := make([]offlineDeviceView, 0, len(peers))
	for _, peer := range peers {
		out = append(out, offlineDeviceView{
			DeviceRef:      peer.ref,
			Label:          peer.label,
			Kind:           offlineDevicePeerKind,
			State:          "online",
			AvailableCount: int(peer.state.GetTotalTracks()),
			Bytes:          int64(peer.state.GetTotalBytes()),
			Truncated:      peer.state.GetTruncated(),
		})
	}
	return out
}

// offlinePeerInventoryItems projects one peer's published entries. An inventory
// older than the staleness window is reported as stale, never as available.
func offlinePeerInventoryItems(peer offlinePeerDevice, now time.Time) []offlineInventoryItem {
	state := "available_on_device"
	reason := offlineReasonPeerPublished
	if peer.age > library.OfflineStaleAfter {
		state = "stale"
		reason = "verification_expired"
	}
	verifiedAt := peer.state.GetUpdatedAtMs() / 1000
	items := make([]offlineInventoryItem, 0, len(peer.state.GetEntries()))
	for _, entry := range peer.state.GetEntries() {
		if entry == nil {
			continue
		}
		title := strings.TrimSpace(entry.GetTitle())
		if title == "" {
			title = strings.TrimSpace(entry.GetTrackKey())
		}
		kind := strings.ToLower(strings.TrimSpace(entry.GetPinKind()))
		if kind == "" {
			kind = "deliberate"
		}
		quality := ""
		if codec := strings.ToUpper(strings.TrimSpace(entry.GetCodec())); codec != "" {
			quality = codec
			if entry.GetBitDepth() > 0 && entry.GetSampleRateHz() > 0 {
				quality = fmt.Sprintf("%s %d-bit/%d kHz", codec, entry.GetBitDepth(), entry.GetSampleRateHz()/1000)
			}
		}
		items = append(items, offlineInventoryItem{
			TrackKey:       strings.TrimSpace(entry.GetTrackKey()),
			RecordingMBID:  strings.TrimSpace(entry.GetRecordingMbid()),
			Title:          title,
			Artist:         strings.TrimSpace(entry.GetArtist()),
			Album:          strings.TrimSpace(entry.GetAlbum()),
			State:          state,
			StateReason:    reason,
			PinKind:        kind,
			Origin:         offlineOriginPeerDevice,
			OriginLabel:    peer.label,
			SizeBytes:      int64(entry.GetSizeBytes()),
			FileCount:      1,
			Versions:       int(entry.GetVersionCount()),
			QualityHint:    quality,
			VerifiedAtUnix: verifiedAt,
		})
	}
	return items
}

// publishOfflineInventory sends this device's bounded inventory to the daemon.
// It is safe to call from any goroutine: publishing is rate-limited, skipped when
// the snapshot is unchanged inside the heartbeat window, and disabled once the
// connected daemon reports the Core M42 contract as unimplemented.
func (r *Router) publishOfflineInventory(ctx context.Context) {
	if r == nil || r.daemonClient == nil || !r.daemonClient.IsConnected() ||
		!r.daemonClient.SupportsLibrary() {
		return
	}
	r.inventoryPublishMu.Lock()
	unsupported := r.inventoryPublishUnsupported
	r.inventoryPublishMu.Unlock()
	if unsupported {
		return
	}

	items, _, _, err := r.buildSelfInventory(ctx, library.OfflineSortKey{}, 0)
	if err != nil {
		return
	}
	entries := make([]*pbv1.LibraryInventoryEntryV1, 0, len(items))
	truncated := false
	for _, item := range items {
		if len(entries) >= offlinePeerInventoryMax {
			truncated = true
			break
		}
		entries = append(entries, &pbv1.LibraryInventoryEntryV1{
			TrackKey:       item.TrackKey,
			RecordingMbid:  item.RecordingMBID,
			Title:          item.Title,
			Artist:         item.Artist,
			Album:          item.Album,
			SizeBytes:      uint64(maxInt64(item.SizeBytes, 0)),
			PinKind:        item.PinKind,
			VersionCount:   uint32(maxInt(item.Versions, 1)),
			VerifiedAtUnix: item.VerifiedAtUnix,
		})
	}
	summary := offlineInventorySummaryOf(items)
	state := &pbv1.LibraryInventoryStateV1{
		Entries:     entries,
		Truncated:   truncated,
		TotalTracks: uint32(summary.Tracks),
		TotalBytes:  uint64(maxInt64(summary.Bytes, 0)),
	}
	sum := offlineInventoryChecksum(entries)

	now := time.Now()
	r.inventoryPublishMu.Lock()
	if r.inventoryPublishUnsupported {
		r.inventoryPublishMu.Unlock()
		return
	}
	if r.inventoryPublishSum == sum && !r.inventoryPublishAt.IsZero() &&
		now.Sub(r.inventoryPublishAt) < offlineInventoryPublishAge {
		r.inventoryPublishMu.Unlock()
		return
	}
	if !r.inventoryPublishAt.IsZero() && now.Sub(r.inventoryPublishAt) < offlineInventoryPublishWait {
		r.inventoryPublishMu.Unlock()
		return
	}
	r.inventoryPublishAt = now
	r.inventoryPublishMu.Unlock()

	if _, err := r.daemonClient.PublishLibraryInventoryState(ctx, state); err != nil {
		if status.Code(err) == codes.Unimplemented {
			r.inventoryPublishMu.Lock()
			r.inventoryPublishUnsupported = true
			r.inventoryPublishMu.Unlock()
		}
		return
	}
	r.inventoryPublishMu.Lock()
	r.inventoryPublishSum = sum
	r.inventoryPublishAt = time.Now()
	r.inventoryPublishMu.Unlock()
}

func offlineInventoryChecksum(entries []*pbv1.LibraryInventoryEntryV1) [32]byte {
	h := sha256.New()
	for _, entry := range entries {
		fmt.Fprintf(h, "%s\x1f%d\x1f%s\x1e", entry.GetTrackKey(), entry.GetSizeBytes(), entry.GetPinKind())
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

func maxInt(value, floor int) int {
	if value < floor {
		return floor
	}
	return value
}

// offlineInventoryPublisher publishes periodically so another device sees this
// device's inventory even when no UI surface is open here.
func (r *Router) offlineInventoryPublisher(ctx context.Context) {
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			r.publishOfflineInventory(ctx)
			timer.Reset(offlineInventoryPublishTick)
		}
	}
}

// offlinePeerByRef resolves an opaque device reference against the latest
// published inventories. It never accepts or returns a raw device id.
func offlinePeerByRef(peers []offlinePeerDevice, ref string) (offlinePeerDevice, bool) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return offlinePeerDevice{}, false
	}
	for _, peer := range peers {
		if peer.ref == ref {
			return peer, true
		}
	}
	return offlinePeerDevice{}, false
}
