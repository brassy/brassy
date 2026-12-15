// Package upnp is a UPnP AV control point that drives MediaRenderers
// (AVTransport, RenderingControl and ConnectionManager) as playback.Players.
//
// It is written from the UPnP Device Architecture 1.1 and the UPnP AV
// specifications (AVTransport:1/2, RenderingControl:1, ConnectionManager:1),
// which are published by the Open Connectivity Foundation.
package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"syscall"
)

// Service types used by the control point.
const (
	AVTransport1       = "urn:schemas-upnp-org:service:AVTransport:1"
	RenderingControl1  = "urn:schemas-upnp-org:service:RenderingControl:1"
	ConnectionManager1 = "urn:schemas-upnp-org:service:ConnectionManager:1"
	MediaRenderer1     = "urn:schemas-upnp-org:device:MediaRenderer:1"
)

// Arg is one SOAP action argument; order matters to some renderers.
type Arg struct {
	Name  string
	Value string
}

// SOAPError is a UPnP fault returned by a device.
type SOAPError struct {
	Action      string
	Code        int
	Description string
	HTTPStatus  int
}

func (e *SOAPError) Error() string {
	if e.Code != 0 {
		return fmt.Sprintf("%s: UPnP error %d %s", e.Action, e.Code, e.Description)
	}
	return fmt.Sprintf("%s: HTTP %d", e.Action, e.HTTPStatus)
}

// UPnP AV error codes the control point reacts to.
const (
	ErrTransitionNotAvailable = 701
)

// Call invokes action on the service at controlURL and returns the output arguments.
func Call(
	ctx context.Context,
	client *http.Client,
	controlURL, serviceType, action string,
	args ...Arg,
) (map[string]string, error) {
	var body bytes.Buffer
	body.WriteString(`<?xml version="1.0" encoding="utf-8"?>`)
	body.WriteString(
		`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`,
	)
	fmt.Fprintf(&body, `<u:%s xmlns:u="%s">`, action, serviceType)
	for _, a := range args {
		fmt.Fprintf(&body, "<%s>", a.Name)
		if err := xml.EscapeText(&body, []byte(a.Value)); err != nil {
			return nil, err
		}
		fmt.Fprintf(&body, "</%s>", a.Name)
	}
	fmt.Fprintf(&body, `</u:%s></s:Body></s:Envelope>`, action)

	payload := body.Bytes()
	send := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, controlURL, bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
		req.Header.Set("SOAPACTION", fmt.Sprintf(`"%s#%s"`, serviceType, action))
		return client.Do(req)
	}
	resp, err := send()
	if err != nil && connectionDropped(err) && ctx.Err() == nil {
		// Devices close idle connections without warning; POSTs are not retried
		// by net/http, so retry once on a fresh connection.
		resp, err = send()
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	if resp.StatusCode != http.StatusOK {
		se := &SOAPError{Action: action, HTTPStatus: resp.StatusCode}
		parseFault(data, se)
		return nil, se
	}
	out, err := parseResponse(data, action)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", action, err)
	}
	return out, nil
}

// connectionDropped reports errors caused by the device closing the connection.
func connectionDropped(err error) bool {
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE)
}

// parseResponse extracts the children of <ActionResponse> as name -> text.
func parseResponse(data []byte, action string) (map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	out := map[string]string{}
	depth, respDepth := 0, -1
	var cur string
	var text strings.Builder
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch {
			case respDepth < 0 && t.Name.Local == action+"Response":
				respDepth = depth
			case respDepth > 0 && depth == respDepth+1:
				cur = t.Name.Local
				text.Reset()
			}
		case xml.CharData:
			if cur != "" {
				text.Write(t)
			}
		case xml.EndElement:
			if respDepth > 0 && depth == respDepth+1 && cur != "" {
				out[cur] = text.String()
				cur = ""
			}
			if depth == respDepth {
				return out, nil
			}
			depth--
		}
	}
	if respDepth < 0 {
		return nil, errors.New("no " + action + "Response element")
	}
	return out, nil
}

func parseFault(data []byte, se *SOAPError) {
	var f struct {
		Code        int    `xml:"Body>Fault>detail>UPnPError>errorCode"`
		Description string `xml:"Body>Fault>detail>UPnPError>errorDescription"`
	}
	if xml.Unmarshal(data, &f) == nil {
		se.Code = f.Code
		se.Description = f.Description
	}
}

// IsUPnPError reports whether err is a UPnP fault with the given code.
func IsUPnPError(err error, code int) bool {
	var se *SOAPError
	return errors.As(err, &se) && se.Code == code
}
