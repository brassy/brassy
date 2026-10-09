package upnpcd

import (
	"bytes"
	"encoding/xml"
	"net/http"
)

const mediaServerType = "urn:schemas-upnp-org:device:MediaServer:1"

// description renders the device description document (UPnP Device Architecture
// 1.1, section 2.3). URLs are relative to the description's own URL.
func (s *Server) description() []byte {
	type xService struct {
		Type    string `xml:"serviceType"`
		ID      string `xml:"serviceId"`
		SCPD    string `xml:"SCPDURL"`
		Control string `xml:"controlURL"`
		Event   string `xml:"eventSubURL"`
	}
	type xDevice struct {
		DeviceType   string     `xml:"deviceType"`
		FriendlyName string     `xml:"friendlyName"`
		Manufacturer string     `xml:"manufacturer"`
		ManufURL     string     `xml:"manufacturerURL"`
		ModelDesc    string     `xml:"modelDescription"`
		ModelName    string     `xml:"modelName"`
		ModelNumber  string     `xml:"modelNumber"`
		ModelURL     string     `xml:"modelURL"`
		UDN          string     `xml:"UDN"`
		Services     []xService `xml:"serviceList>service"`
		Presentation string     `xml:"presentationURL"`
	}
	type xRoot struct {
		XMLName xml.Name `xml:"urn:schemas-upnp-org:device-1-0 root"`
		Major   int      `xml:"specVersion>major"`
		Minor   int      `xml:"specVersion>minor"`
		Device  xDevice  `xml:"device"`
	}
	const project = "https://github.com/tallica/music-server"
	doc := xRoot{Major: 1, Minor: 0, Device: xDevice{
		DeviceType:   mediaServerType,
		FriendlyName: s.o.Name,
		Manufacturer: "musicd",
		ManufURL:     project,
		ModelDesc:    "musicd music server",
		ModelName:    "musicd",
		ModelNumber:  s.o.Version,
		ModelURL:     project,
		UDN:          s.udn,
		Presentation: "/",
	}}
	for _, svc := range services {
		doc.Device.Services = append(doc.Device.Services, xService{
			Type: svc.typ, ID: svc.id, SCPD: svc.scpdPath(), Control: svc.controlPath(), Event: svc.eventPath(),
		})
	}
	var b bytes.Buffer
	b.WriteString(xml.Header)
	enc := xml.NewEncoder(&b)
	enc.Indent("", "  ")
	_ = enc.Encode(doc)
	b.WriteByte('\n')
	return b.Bytes()
}

func (s *Server) serveDescription(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = w.Write(s.description())
}
