package cast

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Fault is one UPnP SOAP fault.
type Fault struct {
	Code        int
	Description string
}

func (f *Fault) Error() string {
	if f == nil {
		return "cast: upnp fault"
	}
	if f.Description != "" {
		return fmt.Sprintf("cast: upnp fault %d: %s", f.Code, f.Description)
	}
	return fmt.Sprintf("cast: upnp fault %d", f.Code)
}

// FaultError extracts the UPnP fault from err, if any.
func FaultError(err error) (*Fault, bool) {
	var f *Fault
	if errors.As(err, &f) {
		return f, true
	}
	return nil, false
}

// Envelope builds one SOAP request body.
func Envelope(serviceType, action string, args [][2]string) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	b.WriteString(`<s:Body>`)
	b.WriteString(`<u:` + action + ` xmlns:u="` + escapeXML(serviceType) + `">`)
	for _, arg := range args {
		b.WriteString(`<` + arg[0] + `>` + escapeXML(arg[1]) + `</` + arg[0] + `>`)
	}
	b.WriteString(`</u:` + action + `>`)
	b.WriteString(`</s:Body>`)
	b.WriteString(`</s:Envelope>`)
	return b.Bytes()
}

// ParseSOAPAction extracts the action name from a SOAPACTION header.
func ParseSOAPAction(header string) string {
	trimmed := strings.TrimSpace(header)
	trimmed = strings.Trim(trimmed, `"`)
	if idx := strings.LastIndex(trimmed, "#"); idx >= 0 {
		return strings.TrimSpace(trimmed[idx+1:])
	}
	return ""
}

// ParseSOAPResponse extracts the direct children of the SOAP response action
// element, or the UPnP fault when the body carries one.
func ParseSOAPResponse(data []byte) (map[string]string, *Fault, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	dec.Strict = true
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("cast: parse soap response: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if start.Name.Local == "Envelope" {
			break
		}
		return nil, nil, errors.New("cast: soap response has no envelope")
	}
	var action string
	args := make(map[string]string, 4)
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, nil, fmt.Errorf("cast: parse soap body: %w", err)
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if t.Name.Local == "Header" {
				if err := dec.Skip(); err != nil {
					return nil, nil, fmt.Errorf("cast: parse soap header: %w", err)
				}
				continue
			}
			if t.Name.Local == "Body" {
				continue
			}
			if t.Name.Local == "Fault" {
				fault, ferr := decodeFault(dec, t)
				if ferr != nil {
					return nil, nil, ferr
				}
				return nil, fault, nil
			}
			action = t.Name.Local
			for {
				inner, ierr := dec.Token()
				if ierr != nil {
					return nil, nil, fmt.Errorf("cast: parse soap args: %w", ierr)
				}
				switch it := inner.(type) {
				case xml.StartElement:
					var value struct {
						Text string `xml:",chardata"`
					}
					if derr := dec.DecodeElement(&value, &it); derr != nil {
						return nil, nil, fmt.Errorf("cast: parse soap arg %s: %w", it.Name.Local, derr)
					}
					args[it.Name.Local] = value.Text
				case xml.EndElement:
					if it.Name.Local == action {
						return args, nil, nil
					}
				}
			}
		case xml.EndElement:
			if t.Name.Local == "Body" {
				return nil, nil, errors.New("cast: empty soap body")
			}
		}
	}
}

type faultXML struct {
	FaultCode   string `xml:"faultcode"`
	FaultString string `xml:"faultstring"`
	Detail      struct {
		UPnPError struct {
			Code        string `xml:"errorCode"`
			Description string `xml:"errorDescription"`
		} `xml:"UPnPError"`
	} `xml:"detail"`
}

func decodeFault(dec *xml.Decoder, start xml.StartElement) (*Fault, error) {
	var f faultXML
	if err := dec.DecodeElement(&f, &start); err != nil {
		return nil, fmt.Errorf("cast: parse soap fault: %w", err)
	}
	code, _ := strconv.Atoi(strings.TrimSpace(f.Detail.UPnPError.Code))
	desc := strings.TrimSpace(f.Detail.UPnPError.Description)
	if code == 0 {
		// Some renderers report only faultstring; keep a non-zero marker so the
		// caller can still classify the failure.
		code = 500
		if desc == "" {
			desc = strings.TrimSpace(f.FaultString)
		}
	}
	return &Fault{Code: code, Description: desc}, nil
}

func escapeXML(value string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(value))
	return b.String()
}
