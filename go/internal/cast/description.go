package cast

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const (
	maxDescriptionBytes  = 256 << 10
	maxDescriptionDepth  = 16
	maxDescriptionTokens = 2048
	maxEmbeddedDevice    = 4
	avTransportPrefix    = "urn:schemas-upnp-org:service:AVTransport:"
)

// Description is the subset of a UPnP device description the control point uses.
type Description struct {
	DeviceType   string
	FriendlyName string
	Manufacturer string
	ModelName    string
	UDN          string
	ServiceType  string
	ControlURL   string
}

// NewHTTPClient builds the bounded, redirect-free, proxy-free client used for
// every cast HTTP request.
func NewHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	transport := &http.Transport{
		Proxy: nil,
		DialContext: (&net.Dialer{
			Timeout:   timeout,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     false,
		MaxIdleConns:          8,
		IdleConnTimeout:       30 * time.Second,
		ResponseHeaderTimeout: timeout,
		DisableCompression:    true,
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return errors.New("cast: redirects are not followed")
		},
	}
}

// FetchDescription downloads and parses one renderer description.
func FetchDescription(ctx context.Context, client *http.Client, location string, source netip.Addr) (*Description, error) {
	if client == nil {
		client = NewHTTPClient(3 * time.Second)
	}
	base, err := url.Parse(location)
	if err != nil {
		return nil, fmt.Errorf("cast: parse description url: %w", err)
	}
	if !locationAllowed(location, source) {
		return nil, errors.New("cast: description host is not the SSDP peer")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("cast: build description request: %w", err)
	}
	req.Header.Set("Accept", `text/xml, application/xml`)
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("cast: fetch description: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("cast: description status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxDescriptionBytes+1))
	if err != nil {
		return nil, fmt.Errorf("cast: read description: %w", err)
	}
	if len(data) > maxDescriptionBytes {
		return nil, errors.New("cast: description exceeds size limit")
	}
	return ParseDescription(data, base)
}

// ParseDescription parses one device description document. base is the
// description's own URL, used to resolve and validate relative service URLs.
func ParseDescription(data []byte, base *url.URL) (*Description, error) {
	if base == nil {
		return nil, errors.New("cast: description base url is required")
	}
	if err := validateXMLBudget(data, maxDescriptionDepth, maxDescriptionTokens); err != nil {
		return nil, err
	}
	var doc descriptionXML
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("cast: parse description xml: %w", err)
	}
	desc, ok := findRenderer(&doc.Device, 0)
	if !ok {
		return nil, errors.New("cast: device description has no AVTransport service")
	}
	service := findAVTransport(&doc.Device, 0)
	if service == nil {
		return nil, errors.New("cast: device description has no AVTransport service")
	}
	control, err := resolveSameOrigin(base, service.ControlURL)
	if err != nil {
		return nil, err
	}
	desc.ServiceType = strings.TrimSpace(service.ServiceType)
	desc.ControlURL = control
	if desc.UDN == "" {
		desc.UDN = strings.TrimSpace(doc.Device.UDN)
	}
	return &desc, nil
}

// resolveSameOrigin resolves ref against base and refuses any scheme/host/port
// change. It is the second half of the SSRF gate.
func resolveSameOrigin(base *url.URL, ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", errors.New("cast: control url is empty")
	}
	parsed, err := url.Parse(ref)
	if err != nil {
		return "", fmt.Errorf("cast: parse control url: %w", err)
	}
	resolved := base.ResolveReference(parsed)
	if resolved.Scheme != base.Scheme ||
		!strings.EqualFold(resolved.Hostname(), base.Hostname()) ||
		effectivePort(resolved) != effectivePort(base) ||
		resolved.User != nil {
		return "", errors.New("cast: control url is not same-origin with the description")
	}
	if strings.TrimSpace(resolved.Path) == "" {
		return "", errors.New("cast: control url has no path")
	}
	return resolved.String(), nil
}

func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if u.Scheme == "http" {
		return "80"
	}
	return ""
}

// validateXMLBudget rejects documents that are too deep or too token-heavy.
func validateXMLBudget(data []byte, maxDepth, maxTokens int) error {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	depth, tokens := 0, 0
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return fmt.Errorf("cast: invalid xml: %w", err)
		}
		tokens++
		if tokens > maxTokens {
			return errors.New("cast: xml token budget exceeded")
		}
		switch tok.(type) {
		case xml.StartElement:
			depth++
			if depth > maxDepth {
				return errors.New("cast: xml nesting too deep")
			}
		case xml.EndElement:
			depth--
		}
	}
}

type descriptionXML struct {
	XMLName xml.Name  `xml:"root"`
	Device  deviceXML `xml:"device"`
}

type deviceXML struct {
	DeviceType   string `xml:"deviceType"`
	FriendlyName string `xml:"friendlyName"`
	Manufacturer string `xml:"manufacturer"`
	ModelName    string `xml:"modelName"`
	UDN          string `xml:"UDN"`
	DeviceList   struct {
		Devices []deviceXML `xml:"device"`
	} `xml:"deviceList"`
	ServiceList struct {
		Services []serviceXML `xml:"service"`
	} `xml:"serviceList"`
}

type serviceXML struct {
	ServiceType string `xml:"serviceType"`
	ServiceID   string `xml:"serviceId"`
	ControlURL  string `xml:"controlURL"`
	EventSubURL string `xml:"eventSubURL"`
	SCPDURL     string `xml:"SCPDURL"`
}

// findRenderer walks the device tree (bounded depth) for a usable renderer.
func findRenderer(dev *deviceXML, depth int) (Description, bool) {
	if dev == nil || depth > maxEmbeddedDevice {
		return Description{}, false
	}
	if strings.Contains(strings.ToLower(dev.DeviceType), "mediarenderer") {
		if svc := findAVTransport(dev, depth); svc != nil {
			return Description{
				DeviceType:   strings.TrimSpace(dev.DeviceType),
				FriendlyName: strings.TrimSpace(dev.FriendlyName),
				Manufacturer: strings.TrimSpace(dev.Manufacturer),
				ModelName:    strings.TrimSpace(dev.ModelName),
				UDN:          strings.TrimSpace(dev.UDN),
			}, true
		}
	}
	for i := range dev.DeviceList.Devices {
		if desc, ok := findRenderer(&dev.DeviceList.Devices[i], depth+1); ok {
			return desc, true
		}
	}
	return Description{}, false
}

// findAVTransport returns the first AVTransport service in the device subtree.
func findAVTransport(dev *deviceXML, depth int) *serviceXML {
	if dev == nil || depth > maxEmbeddedDevice {
		return nil
	}
	for i := range dev.ServiceList.Services {
		svc := &dev.ServiceList.Services[i]
		if strings.HasPrefix(strings.TrimSpace(svc.ServiceType), avTransportPrefix) {
			return svc
		}
	}
	for i := range dev.DeviceList.Devices {
		if svc := findAVTransport(&dev.DeviceList.Devices[i], depth+1); svc != nil {
			return svc
		}
	}
	return nil
}
