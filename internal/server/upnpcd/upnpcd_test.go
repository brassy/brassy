package upnpcd

import (
	"context"
	"encoding/xml"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/library"
	"github.com/brassy/brassy/internal/player/upnp"
	"github.com/brassy/brassy/internal/store"
)

type env struct {
	s   *Server
	url string
	db  *store.DB
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	s, err := New(ctx, Options{
		Log: zerolog.Nop(), DB: db, Library: library.New(db), Name: "Test Server", Version: "v0.0.0",
		Advertise: netip.MustParseAddr("192.168.1.10"), Port: 8080,
	})
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.Register(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &env{s: s, url: srv.URL, db: db}
}

func (e *env) get(t *testing.T, path string) []byte {
	t.Helper()
	resp, err := http.Get(e.url + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: HTTP %d", path, resp.StatusCode)
	}
	return b
}

func (e *env) call(t *testing.T, svc *service, action string, args ...upnp.Arg) (map[string]string, error) {
	t.Helper()
	return upnp.Call(context.Background(), http.DefaultClient, e.url+svc.controlPath(), svc.typ, action, args...)
}

func TestUDNIsStable(t *testing.T) {
	e := newEnv(t)
	if !strings.HasPrefix(e.s.UDN(), "uuid:") || len(e.s.UDN()) != len("uuid:")+36 {
		t.Fatalf("UDN = %q", e.s.UDN())
	}
	again, err := New(context.Background(), Options{Log: zerolog.Nop(), DB: e.db})
	if err != nil {
		t.Fatal(err)
	}
	if again.UDN() != e.s.UDN() {
		t.Errorf("UDN changed across restarts: %q, then %q", e.s.UDN(), again.UDN())
	}
}

func TestDescriptionAndSCPDs(t *testing.T) {
	e := newEnv(t)
	var root struct {
		Device struct {
			DeviceType   string `xml:"deviceType"`
			FriendlyName string `xml:"friendlyName"`
			UDN          string `xml:"UDN"`
			Services     []struct {
				Type    string `xml:"serviceType"`
				SCPD    string `xml:"SCPDURL"`
				Control string `xml:"controlURL"`
			} `xml:"serviceList>service"`
		} `xml:"device"`
	}
	if err := xml.Unmarshal(e.get(t, descriptionPath), &root); err != nil {
		t.Fatal(err)
	}
	d := root.Device
	if d.DeviceType != mediaServerType || d.FriendlyName != "Test Server" || d.UDN != e.s.UDN() {
		t.Fatalf("device = %+v", d)
	}
	if len(d.Services) != 2 {
		t.Fatalf("services = %+v", d.Services)
	}
	for _, svc := range d.Services {
		var scpd struct {
			Actions []struct {
				Name string `xml:"name"`
			} `xml:"actionList>action"`
		}
		if err := xml.Unmarshal(e.get(t, svc.SCPD), &scpd); err != nil {
			t.Fatalf("%s: %v", svc.SCPD, err)
		}
		if len(scpd.Actions) == 0 {
			t.Errorf("%s has no actions", svc.SCPD)
		}
	}
}

func TestConnectionManager(t *testing.T) {
	e := newEnv(t)
	out, err := e.call(t, cm, "GetProtocolInfo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out["Source"], "http-get:*:audio/flac:DLNA.ORG_OP=01") || out["Sink"] != "" {
		t.Errorf("GetProtocolInfo = %v", out)
	}
	out, err = e.call(t, cm, "GetCurrentConnectionInfo", upnp.Arg{Name: "ConnectionID", Value: "0"})
	if err != nil || out["Direction"] != "Output" || out["Status"] != "OK" {
		t.Errorf("GetCurrentConnectionInfo(0) = %v, %v", out, err)
	}
	if _, err := e.call(
		t,
		cm,
		"GetCurrentConnectionInfo",
		upnp.Arg{Name: "ConnectionID", Value: "7"},
	); !upnp.IsUPnPError(
		err,
		706,
	) {
		t.Errorf("GetCurrentConnectionInfo(7) error = %v, want 706", err)
	}
}

func TestContentDirectoryBasics(t *testing.T) {
	e := newEnv(t)
	out, err := e.call(t, cds, "GetSystemUpdateID")
	if err != nil || out["Id"] != "0" {
		t.Fatalf("GetSystemUpdateID = %v, %v", out, err)
	}
	browse := func(id, flag string) (map[string]string, error) {
		return e.call(t, cds, "Browse",
			upnp.Arg{Name: "ObjectID", Value: id}, upnp.Arg{Name: "BrowseFlag", Value: flag},
			upnp.Arg{Name: "Filter", Value: "*"}, upnp.Arg{Name: "StartingIndex", Value: "0"},
			upnp.Arg{Name: "RequestedCount", Value: "0"}, upnp.Arg{Name: "SortCriteria", Value: ""})
	}
	out, err = browse("0", "BrowseMetadata")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out["Result"], `<container id="0" parentID="-1"`) || out["NumberReturned"] != "1" {
		t.Errorf("root metadata = %v", out)
	}
	if _, err := browse("nope", "BrowseMetadata"); !upnp.IsUPnPError(err, 701) {
		t.Errorf("unknown object error = %v, want 701", err)
	}
	if _, err := browse("0", "Sideways"); !upnp.IsUPnPError(err, 402) {
		t.Errorf("bad flag error = %v, want 402", err)
	}
	if _, err := e.call(t, cds, "DestroyObject", upnp.Arg{Name: "ObjectID", Value: "0"}); !upnp.IsUPnPError(err, 401) {
		t.Errorf("unsupported action error = %v, want 401", err)
	}
	if _, err := e.call(t, cds, "Browse", upnp.Arg{Name: "ObjectID", Value: "0"}); !upnp.IsUPnPError(err, 402) {
		t.Errorf("missing arguments error = %v, want 402", err)
	}
}

func TestSearchReplies(t *testing.T) {
	e := newEnv(t)
	remote := netip.MustParseAddr("192.0.2.30")
	search := func(st string) [][]byte {
		msg := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 9\r\nST: " + st + "\r\n\r\n"
		replies, mx := e.s.searchReplies([]byte(msg), remote)
		if mx != maxMX {
			t.Errorf("MX = %d, want it capped at %d", mx, maxMX)
		}
		return replies
	}
	if n := len(search("ssdp:all")); n != 5 {
		t.Errorf("ssdp:all replies = %d, want 5", n)
	}
	r := search(mediaServerType)
	if len(r) != 1 {
		t.Fatalf("MediaServer replies = %d", len(r))
	}
	reply := string(r[0])
	for _, want := range []string{
		"HTTP/1.1 200 OK\r\n", "ST: " + mediaServerType + "\r\n",
		"USN: " + e.s.UDN() + "::" + mediaServerType + "\r\n", "LOCATION: http://192.168.1.10:8080" + descriptionPath + "\r\n",
	} {
		if !strings.Contains(reply, want) {
			t.Errorf("reply lacks %q:\n%s", want, reply)
		}
	}
	if n := len(search("urn:schemas-upnp-org:device:MediaRenderer:1")); n != 0 {
		t.Errorf("MediaRenderer replies = %d, want 0", n)
	}
	notify := "NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nNT: upnp:rootdevice\r\nNTS: ssdp:alive\r\n\r\n"
	if r, _ := e.s.searchReplies([]byte(notify), remote); len(r) != 0 {
		t.Errorf("a NOTIFY got %d replies", len(r))
	}
}

func mustAddr(s string) netip.Addr { return netip.MustParseAddr(s) }
