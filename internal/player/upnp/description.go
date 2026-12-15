package upnp

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Description is a parsed device description document (UDA 1.1, section 2.3).
type Description struct {
	Location     string
	DeviceType   string
	FriendlyName string
	Manufacturer string
	ModelName    string
	ModelNumber  string
	SerialNumber string
	UDN          string
	Services     map[string]Service // keyed by service type without version, e.g. "AVTransport"
}

// Service is one service of a device, with absolute URLs.
type Service struct {
	Type       string
	ID         string
	ControlURL string
	EventURL   string
	SCPDURL    string
}

type xmlService struct {
	ServiceType string `xml:"serviceType"`
	ServiceID   string `xml:"serviceId"`
	ControlURL  string `xml:"controlURL"`
	EventSubURL string `xml:"eventSubURL"`
	SCPDURL     string `xml:"SCPDURL"`
}

type xmlDevice struct {
	DeviceType   string       `xml:"deviceType"`
	FriendlyName string       `xml:"friendlyName"`
	Manufacturer string       `xml:"manufacturer"`
	ModelName    string       `xml:"modelName"`
	ModelNumber  string       `xml:"modelNumber"`
	SerialNumber string       `xml:"serialNumber"`
	UDN          string       `xml:"UDN"`
	Services     []xmlService `xml:"serviceList>service"`
	Devices      []xmlDevice  `xml:"deviceList>device"`
}

type xmlRoot struct {
	URLBase string    `xml:"URLBase"`
	Device  xmlDevice `xml:"device"`
}

// FetchDescription downloads and parses the description at location and
// returns the first MediaRenderer device in it (the root or an embedded device).
func FetchDescription(ctx context.Context, client *http.Client, location string) (*Description, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, location, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("device description %s: HTTP %d", location, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	return ParseDescription(data, location)
}

// ParseDescription parses a description document fetched from location.
func ParseDescription(data []byte, location string) (*Description, error) {
	var root xmlRoot
	if err := xml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse device description: %w", err)
	}
	base, err := url.Parse(location)
	if err != nil {
		return nil, err
	}
	if root.URLBase != "" {
		if b, err := url.Parse(strings.TrimSpace(root.URLBase)); err == nil {
			base = b
		}
	}
	dev := findRenderer(root.Device)
	if dev == nil {
		return nil, fmt.Errorf("%s does not describe a MediaRenderer", location)
	}
	d := &Description{
		Location: location, DeviceType: dev.DeviceType, FriendlyName: strings.TrimSpace(dev.FriendlyName),
		Manufacturer: strings.TrimSpace(dev.Manufacturer), ModelName: strings.TrimSpace(dev.ModelName),
		ModelNumber: strings.TrimSpace(dev.ModelNumber), SerialNumber: strings.TrimSpace(dev.SerialNumber),
		UDN: strings.TrimSpace(dev.UDN), Services: map[string]Service{},
	}
	for _, s := range dev.Services {
		svc := Service{
			Type: strings.TrimSpace(s.ServiceType),
			ID:   strings.TrimSpace(s.ServiceID),
			ControlURL: resolve(
				base,
				s.ControlURL,
			),
			EventURL: resolve(base, s.EventSubURL),
			SCPDURL:  resolve(base, s.SCPDURL),
		}
		d.Services[serviceName(svc.Type)] = svc
	}
	if d.UDN == "" {
		return nil, fmt.Errorf("%s: device has no UDN", location)
	}
	if _, ok := d.Services["AVTransport"]; !ok {
		return nil, fmt.Errorf("%s: renderer has no AVTransport service", location)
	}
	return d, nil
}

func findRenderer(d xmlDevice) *xmlDevice {
	if strings.HasPrefix(d.DeviceType, "urn:schemas-upnp-org:device:MediaRenderer:") {
		return &d
	}
	for _, c := range d.Devices {
		if r := findRenderer(c); r != nil {
			return r
		}
	}
	return nil
}

// serviceName turns "urn:schemas-upnp-org:service:AVTransport:1" into "AVTransport".
func serviceName(typ string) string {
	parts := strings.Split(typ, ":")
	if len(parts) >= 2 {
		return parts[len(parts)-2]
	}
	return typ
}

func resolve(base *url.URL, ref string) string {
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return base.ResolveReference(u).String()
}

// FetchActions returns the action names in a service description (SCPD).
func FetchActions(ctx context.Context, client *http.Client, scpdURL string) (map[string]bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, scpdURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("SCPD %s: HTTP %d", scpdURL, resp.StatusCode)
	}
	var scpd struct {
		Actions []string `xml:"actionList>action>name"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&scpd); err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, a := range scpd.Actions {
		out[strings.TrimSpace(a)] = true
	}
	return out, nil
}
