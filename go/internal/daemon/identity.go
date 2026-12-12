package daemon

import (
	"context"
	"errors"
	"strings"

	pbv1 "github.com/peerpolis/peerpolis/pkg/protocol/v1"
)

// deviceIdentity returns the daemon-issued device id/name used as the UI M70
// player identity. The daemon owns the certificate; the client never invents it.
func (c *Client) deviceIdentity(ctx context.Context) (string, string, error) {
	svc, err := c.activeService()
	if err != nil {
		return "", "", err
	}
	resp, err := svc.GetIdentity(ctx, &pbv1.GetIdentityRequest{})
	if err != nil {
		return "", "", err
	}
	cert := resp.GetDeviceCertificate()
	if cert == nil {
		return "", "", errors.New("identity: daemon returned no device certificate")
	}
	deviceID := strings.TrimSpace(cert.GetDeviceId())
	if deviceID == "" {
		return "", "", errors.New("identity: empty device id")
	}
	return deviceID, strings.TrimSpace(cert.GetDeviceName()), nil
}
