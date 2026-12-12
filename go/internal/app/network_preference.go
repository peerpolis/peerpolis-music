package app

import (
	"context"
	"encoding/json"
	"errors"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/peerpolis/peerpolis-music/go/internal/daemon"
	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// UI M78: the Core M39 address-family preference. Changes are restart-only on
// the daemon, so the response carries restart_required instead of pretending the
// running host changed.
func (r *Router) handleNetworkIPPreferenceGet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	if err := validateOptionalObject(reqJSON, "network.ip_preference.get"); err != nil {
		return EncodeError(err)
	}
	resp, err := client.GetNetworkPolicy(ctx)
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return EncodeErrorCode("unsupported", errors.New("Update PeerPolis Core to choose an address family."))
		}
		return EncodeError(err)
	}
	p := resp.GetPolicy()
	return EncodeOK(map[string]any{
		"ip_preference":     p.GetIpPreference(),
		"ip_fallback":       p.GetIpFallback(),
		"listen_families":   p.GetListenFamilies(),
		"announce_families": p.GetAnnounceFamilies(),
	})
}

func (r *Router) handleNetworkIPPreferenceSet(ctx context.Context, client *daemon.Client, reqJSON []byte) []byte {
	var req struct {
		Preference string `json:"preference"`
	}
	if err := json.Unmarshal(reqJSON, &req); err != nil {
		return EncodeError(err)
	}
	switch req.Preference {
	case "auto", "ipv4", "ipv6":
	default:
		return EncodeErrorCode("invalid_argument", errors.New("preference must be auto, ipv4 or ipv6"))
	}
	resp, err := client.SetNetworkPolicy(ctx, &pbv1.NetworkPolicy{IpPreference: req.Preference})
	if err != nil {
		if status.Code(err) == codes.Unimplemented {
			return EncodeErrorCode("unsupported", errors.New("Update PeerPolis Core to choose an address family."))
		}
		return EncodeError(err)
	}
	p := resp.GetPolicy()
	return EncodeOK(map[string]any{
		"ip_preference":     p.GetIpPreference(),
		"ip_fallback":       p.GetIpFallback(),
		"listen_families":   p.GetListenFamilies(),
		"announce_families": p.GetAnnounceFamilies(),
		"restart_required":  resp.GetRestartRequired(),
	})
}
