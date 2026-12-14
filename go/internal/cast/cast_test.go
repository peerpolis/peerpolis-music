package cast

import (
	"net/netip"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestM66SSDPSearchAndParse(t *testing.T) {
	search := string(buildMSearch())
	for _, want := range []string{
		"M-SEARCH * HTTP/1.1\r\n",
		"HOST: 239.255.255.250:1900\r\n",
		"MAN: \"ssdp:discover\"\r\n",
		"MX: 2\r\n",
		"ST: " + MediaRendererST + "\r\n",
	} {
		if !strings.Contains(search, want) {
			t.Fatalf("M-SEARCH missing %q:\n%s", want, search)
		}
	}

	source := netip.MustParseAddr("192.168.1.50")
	valid := "HTTP/1.1 200 OK\r\n" +
		"CACHE-CONTROL: max-age=1234\r\n" +
		"EXT:\r\n" +
		"LOCATION: http://192.168.1.50:8080/desc.xml\r\n" +
		"SERVER: Linux UPnP/1.0 Test/1.0\r\n" +
		"ST: " + MediaRendererST + "\r\n" +
		"USN: uuid:abc::" + MediaRendererST + "\r\n\r\n"
	resp, ok := ParseSSDPResponse([]byte(valid), source)
	if !ok {
		t.Fatal("valid reply rejected")
	}
	if resp.Location != "http://192.168.1.50:8080/desc.xml" || resp.UDN != "uuid:abc" {
		t.Fatalf("resp = %+v", resp)
	}
	if resp.MaxAge != 1234*time.Second {
		t.Fatalf("max age = %v", resp.MaxAge)
	}

	invalid := map[string]string{
		"not a 200":      strings.Replace(valid, "HTTP/1.1 200 OK", "HTTP/1.1 404 Nope", 1),
		"missing ST":     strings.Replace(valid, "ST: "+MediaRendererST+"\r\n", "ST: urn:schemas-upnp-org:device:MediaServer:1\r\n", 1),
		"missing LOC":    strings.Replace(valid, "LOCATION: http://192.168.1.50:8080/desc.xml\r\n", "", 1),
		"public LOC":     strings.Replace(valid, "http://192.168.1.50:8080/desc.xml", "http://203.0.113.9/desc.xml", 1),
		"hostname LOC":   strings.Replace(valid, "http://192.168.1.50:8080/desc.xml", "http://renderer.local/desc.xml", 1),
		"wrong subnet":   strings.Replace(valid, "http://192.168.1.50:8080/desc.xml", "http://10.0.0.4/desc.xml", 1),
		"https LOC":      strings.Replace(valid, "http://192.168.1.50:8080/desc.xml", "https://192.168.1.50/desc.xml", 1),
		"too many lines": valid + strings.Repeat("X: y\r\n", 40),
	}
	for name, payload := range invalid {
		if _, ok := ParseSSDPResponse([]byte(payload), source); ok {
			t.Fatalf("%s: reply accepted", name)
		}
	}
	if _, ok := ParseSSDPResponse([]byte(valid), netip.MustParseAddr("192.168.1.99")); !ok {
		t.Fatal("same /24 source rejected")
	}
	if parseMaxAge("max-age=5") != time.Minute {
		t.Fatal("max-age should clamp to 60s")
	}
	if parseMaxAge("max-age=99999") != time.Hour {
		t.Fatal("max-age should clamp to 1h")
	}
	if parseMaxAge("") != 30*time.Minute {
		t.Fatal("default max-age should be 30m")
	}
}

func TestM66DescriptionParseAndBounds(t *testing.T) {
	base, _ := url.Parse("http://192.168.1.50:8080/desc.xml")
	doc := `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>Living Room TV</friendlyName>
    <modelName>Bravia</modelName>
    <UDN>uuid:abc</UDN>
    <serviceList>
      <service>
        <serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
        <controlURL>/ctl/avt</controlURL>
      </service>
    </serviceList>
  </device>
</root>`
	desc, err := ParseDescription([]byte(doc), base)
	if err != nil {
		t.Fatalf("ParseDescription: %v", err)
	}
	if desc.FriendlyName != "Living Room TV" || desc.ControlURL != "http://192.168.1.50:8080/ctl/avt" {
		t.Fatalf("desc = %+v", desc)
	}

	noAVT := strings.Replace(doc, "AVTransport:1", "RenderingControl:1", 1)
	if _, err := ParseDescription([]byte(noAVT), base); err == nil {
		t.Fatal("device without AVTransport accepted")
	}

	foreign := strings.Replace(doc, "<controlURL>/ctl/avt</controlURL>",
		"<controlURL>http://10.0.0.9/ctl/avt</controlURL>", 1)
	if _, err := ParseDescription([]byte(foreign), base); err == nil {
		t.Fatal("foreign control URL accepted")
	}

	deep := "<root>" + strings.Repeat("<a>", 40) + strings.Repeat("</a>", 40) + "</root>"
	if _, err := ParseDescription([]byte(deep), base); err == nil {
		t.Fatal("deep XML accepted")
	}
}

func TestM66SOAPEnvelopeAndFaults(t *testing.T) {
	body := Envelope("urn:schemas-upnp-org:service:AVTransport:1", "Seek", [][2]string{
		{"InstanceID", "0"},
		{"Target", "00:01:27"},
	})
	text := string(body)
	if !strings.Contains(text, "<Target>00:01:27</Target>") {
		t.Fatalf("envelope = %s", text)
	}
	if !strings.Contains(text, `xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"`) {
		t.Fatalf("envelope service missing: %s", text)
	}

	response := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><CurrentTransportState>PLAYING</CurrentTransportState><CurrentSpeed>1</CurrentSpeed></u:GetTransportInfoResponse></s:Body></s:Envelope>`
	args, fault, err := ParseSOAPResponse([]byte(response))
	if err != nil || fault != nil {
		t.Fatalf("parse: %v %v", err, fault)
	}
	if args["CurrentTransportState"] != "PLAYING" || args["CurrentSpeed"] != "1" {
		t.Fatalf("args = %+v", args)
	}

	faultDoc := `<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>711</errorCode><errorDescription>Illegal seek target</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`
	_, fault, err = ParseSOAPResponse([]byte(faultDoc))
	if err != nil || fault == nil || fault.Code != 711 {
		t.Fatalf("fault = %+v err=%v", fault, err)
	}
	if ParseSOAPAction(`"urn:schemas-upnp-org:service:AVTransport:1#Seek"`) != "Seek" {
		t.Fatal("SOAPACTION parse failed")
	}
	if _, _, err := ParseSOAPResponse([]byte("<not-soap/>")); err == nil {
		t.Fatal("non-envelope accepted")
	}
}

func TestM66ClockAndDIDL(t *testing.T) {
	cases := map[int64]string{
		0:         "00:00:00",
		87_400:    "00:01:27",
		3_600_000: "01:00:00",
	}
	for ms, want := range cases {
		if got := FormatClock(ms); got != want {
			t.Fatalf("FormatClock(%d) = %q, want %q", ms, got, want)
		}
	}
	for raw, want := range map[string]int64{
		"00:01:27":     87_000,
		"1:02:03":      3_723_000,
		"00:00:05.500": 5_000,
	} {
		got, ok := ParseClock(raw)
		if !ok || got != want {
			t.Fatalf("ParseClock(%q) = %d,%v want %d", raw, got, ok, want)
		}
	}
	if _, ok := ParseClock("NOT_IMPLEMENTED"); ok {
		t.Fatal("NOT_IMPLEMENTED should not parse")
	}

	didl := DIDL(Track{
		ObjectID:   "tr2d26df985c269c3b7894e902",
		Title:      "Song <A> & B",
		Artist:     "Artist & Co",
		Album:      "Album",
		MimeType:   "audio/flac",
		SizeBytes:  4_200_000,
		DurationMS: 240_000,
		MediaURL:   "http://192.168.1.42:17424/media/tr2d26df985c269c3b7894e902",
	})
	if !strings.Contains(didl, "<dc:title>Song &lt;A&gt; &amp; B</dc:title>") {
		t.Fatalf("title not escaped: %s", didl)
	}
	if !strings.Contains(didl, `protocolInfo="http-get:*:audio/flac:*"`) {
		t.Fatalf("protocolInfo missing: %s", didl)
	}
	if !strings.Contains(didl, `duration="00:04:00"`) {
		t.Fatalf("duration missing: %s", didl)
	}
	if !strings.Contains(didl, `parentID="-1"`) {
		t.Fatalf("parentID missing: %s", didl)
	}
}

func TestM66SubnetGate(t *testing.T) {
	a := netip.MustParseAddr("192.168.1.42")
	b := netip.MustParseAddr("192.168.1.99")
	c := netip.MustParseAddr("192.168.2.42")
	if !sameSubnet24(a, b) {
		t.Fatal("same /24 rejected")
	}
	if sameSubnet24(a, c) {
		t.Fatal("different /24 accepted")
	}
	if locationAllowed("http://192.168.1.42:1400/desc.xml", a) != true {
		t.Fatal("own host rejected")
	}
	if locationAllowed("http://169.254.169.254/latest/meta-data", a) {
		t.Fatal("link-local metadata host accepted")
	}
	if locationAllowed("http://192.168.1.42/desc.xml", netip.MustParseAddr("192.168.3.9")) {
		t.Fatal("cross-subnet description accepted")
	}
}

func TestM66_11CanonicalDLNATransportVocabulary(t *testing.T) {
	cases := map[string]string{
		"PLAYING":          "PLAYING",
		"PAUSED_PLAYBACK":  "PAUSED",
		"PAUSED":           "PAUSED",
		"TRANSITIONING":    "BUFFERING",
		"STOPPED":          "IDLE",
		"NO_MEDIA_PRESENT": "IDLE",
	}
	for raw, want := range cases {
		if got := canonicalDLNATransport(raw); got != want {
			t.Fatalf("canonicalDLNATransport(%q) = %q, want %q", raw, got, want)
		}
	}
}
