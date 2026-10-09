package upnpcd

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
)

// upnpError is an action failure reported as a SOAP fault with a UPnPError detail
// (UPnP Device Architecture 1.1, section 3.2.2).
type upnpError struct {
	code int
	desc string
}

func (e *upnpError) Error() string { return fmt.Sprintf("UPnP error %d: %s", e.code, e.desc) }

var (
	errInvalidAction = &upnpError{401, "Invalid Action"}
	errInvalidArgs   = &upnpError{402, "Invalid Args"}
	errActionFailed  = &upnpError{501, "Action Failed"}
)

// handler runs one action with its input arguments and returns its outputs.
type handler func(ctx context.Context, in map[string]string) (map[string]string, error)

// maxRequestBytes bounds a control request; actions take a handful of short arguments.
const maxRequestBytes = 64 << 10

func (s *Server) serveControl(w http.ResponseWriter, r *http.Request, svc *service) {
	name, ns, in, err := parseRequest(io.LimitReader(r.Body, maxRequestBytes))
	if err != nil {
		s.log.Debug().Err(err).Str("service", svc.name).Msg("bad SOAP request")
		writeFault(w, errInvalidAction)
		return
	}
	act := svc.action(name)
	h := s.handlers(svc)[name]
	if ns != svc.typ || act == nil || h == nil {
		s.log.Debug().Str("service", svc.name).Str("action", name).Str("ns", ns).Msg("unknown action")
		writeFault(w, errInvalidAction)
		return
	}
	for _, a := range act.in {
		if _, ok := in[a.name]; !ok {
			writeFault(w, errInvalidArgs)
			return
		}
	}
	out, err := h(withBaseURL(r.Context(), r), in)
	if err != nil {
		var ue *upnpError
		if !errors.As(err, &ue) {
			s.log.Warn().Err(err).Str("action", name).Msg("UPnP action failed")
			ue = errActionFailed
		}
		writeFault(w, ue)
		return
	}
	s.log.Trace().Str("action", name).Interface("in", in).Msg("UPnP action")
	writeResponse(w, svc.typ, act, out)
}

func (s *Server) handlers(svc *service) map[string]handler {
	switch svc {
	case cds:
		return s.cdsHandlers()
	case cm:
		return s.cmHandlers()
	}
	return nil
}

// parseRequest reads a SOAP envelope and returns the action's name, its namespace
// (the service type) and its arguments.
func parseRequest(r io.Reader) (name, ns string, args map[string]string, err error) {
	dec := xml.NewDecoder(r)
	depth := 0 // 1 = Envelope, 2 = Body, 3 = action, 4 = argument
	var argName string
	var text bytes.Buffer
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", "", nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			switch depth {
			case 3:
				if name != "" {
					return "", "", nil, errors.New("more than one action in the body")
				}
				name, ns, args = t.Name.Local, t.Name.Space, map[string]string{}
			case 4:
				argName = t.Name.Local
				text.Reset()
			}
		case xml.CharData:
			if depth == 4 {
				text.Write(t)
			}
		case xml.EndElement:
			if depth == 4 {
				args[argName] = text.String()
			}
			depth--
		}
	}
	if name == "" {
		return "", "", nil, errors.New("no action in the body")
	}
	return name, ns, args, nil
}

const (
	envelopeStart = xml.Header + `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" ` +
		`s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body>`
	envelopeEnd = `</s:Body></s:Envelope>`
)

func writeResponse(w http.ResponseWriter, serviceType string, act *action, out map[string]string) {
	var b bytes.Buffer
	b.WriteString(envelopeStart)
	fmt.Fprintf(&b, `<u:%sResponse xmlns:u="%s">`, act.name, serviceType)
	for _, a := range act.out {
		fmt.Fprintf(&b, "<%s>", a.name)
		_ = xml.EscapeText(&b, []byte(out[a.name]))
		fmt.Fprintf(&b, "</%s>", a.name)
	}
	fmt.Fprintf(&b, `</u:%sResponse>`, act.name)
	b.WriteString(envelopeEnd)
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("Ext", "")
	_, _ = w.Write(b.Bytes())
}

func writeFault(w http.ResponseWriter, e *upnpError) {
	var b bytes.Buffer
	b.WriteString(envelopeStart)
	b.WriteString(`<s:Fault><faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail>`)
	fmt.Fprintf(&b, `<UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>%d</errorCode>`, e.code)
	b.WriteString(`<errorDescription>`)
	_ = xml.EscapeText(&b, []byte(e.desc))
	b.WriteString(`</errorDescription></UPnPError></detail></s:Fault>`)
	b.WriteString(envelopeEnd)
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.WriteHeader(http.StatusInternalServerError)
	_, _ = w.Write(b.Bytes())
}
