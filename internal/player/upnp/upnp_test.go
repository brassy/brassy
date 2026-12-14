package upnp

import (
	"bytes"
	"context"
	"encoding/xml"
	"flag"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brassy/brassy/internal/playback"
)

var update = flag.Bool("update", false, "rewrite golden files")

func TestParseSSDP(t *testing.T) {
	resp := "HTTP/1.1 200 OK\r\nCACHE-CONTROL: max-age=1800\r\nEXT:\r\n" +
		"LOCATION: http://192.168.1.20:49152/description.xml\r\nSERVER: Linux UPnP/1.0 Example/1\r\n" +
		"ST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n" +
		"USN: uuid:00000000-0000-0000-0000-000000000001::urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n"
	a, ok := parseSSDP([]byte(resp))
	if !ok || a.Location != "http://192.168.1.20:49152/description.xml" || a.MaxAge != 30*time.Minute ||
		a.UDN() != "uuid:00000000-0000-0000-0000-000000000001" || a.Type != MediaRenderer1 {
		t.Fatalf("response: %+v %v", a, ok)
	}
	bye := "NOTIFY * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nNT: urn:schemas-upnp-org:device:MediaRenderer:1\r\n" +
		"NTS: ssdp:byebye\r\nUSN: uuid:00000000-0000-0000-0000-000000000001::urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n"
	a, ok = parseSSDP([]byte(bye))
	if !ok || !a.ByeBye {
		t.Fatalf("byebye: %+v %v", a, ok)
	}
	if _, ok := parseSSDP([]byte("M-SEARCH * HTTP/1.1\r\n\r\n")); ok {
		t.Error("M-SEARCH requests must be ignored")
	}
	if got := string(mSearch(MediaRenderer1, 2)); !bytes.Contains([]byte(got), []byte("MAN: \"ssdp:discover\"")) {
		t.Errorf("M-SEARCH: %q", got)
	}
}

func TestParseLastChange(t *testing.T) {
	lc := `<Event xmlns="urn:schemas-upnp-org:metadata-1-0/AVT/"><InstanceID val="0"><TransportState val="PLAYING"/>` +
		`<CurrentTrackURI val="http://192.168.1.10:8080/stream/1?s=a&amp;n=2"/><Volume channel="Master" val="25"/></InstanceID>` +
		`<InstanceID val="1"><TransportState val="STOPPED"/></InstanceID></Event>`
	got := parseLastChange(lc)
	if got["TransportState"] != "PLAYING" || got["CurrentTrackURI"] != "http://192.168.1.10:8080/stream/1?s=a&n=2" ||
		got["Volume/Master"] != "25" {
		t.Fatalf("LastChange = %v", got)
	}
	props, err := parsePropertySet([]byte(`<e:propertyset xmlns:e="urn:schemas-upnp-org:event-1-0"><e:property>` +
		`<LastChange>&lt;Event/&gt;</LastChange></e:property></e:propertyset>`))
	if err != nil || props["LastChange"] != "<Event/>" {
		t.Fatalf("propertyset = %v, %v", props, err)
	}
}

func TestSOAP(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("SOAPACTION") == `"urn:schemas-upnp-org:service:AVTransport:1#Play"` {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write(
				[]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault><detail>` +
					`<UPnPError xmlns="urn:schemas-upnp-org:control-1-0"><errorCode>701</errorCode>` +
					`<errorDescription>Transition not available</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`),
			)
			return
		}
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` +
			`<u:GetTransportInfoResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">` +
			`<CurrentTransportState>PLAYING</CurrentTransportState><CurrentSpeed>1</CurrentSpeed>` +
			`</u:GetTransportInfoResponse></s:Body></s:Envelope>`))
	}))
	defer srv.Close()
	ctx := context.Background()
	out, err := Call(ctx, srv.Client(), srv.URL, AVTransport1, "GetTransportInfo", Arg{"InstanceID", "0"})
	if err != nil || out["CurrentTransportState"] != "PLAYING" {
		t.Fatalf("Call = %v, %v", out, err)
	}
	_, err = Call(ctx, srv.Client(), srv.URL, AVTransport1, "Play", Arg{"InstanceID", "0"})
	if !IsUPnPError(err, ErrTransitionNotAvailable) {
		t.Fatalf("fault = %v", err)
	}
}

func TestDescription(t *testing.T) {
	doc := `<?xml version="1.0"?><root xmlns="urn:schemas-upnp-org:device-1-0"><device>
<deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType><friendlyName>Living Room</friendlyName>
<manufacturer>Linkplay</manufacturer><modelName>WiiM Pro</modelName><UDN>uuid:00000000-0000-0000-0000-000000000001</UDN>
<serviceList><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType>
<serviceId>urn:upnp-org:serviceId:AVTransport</serviceId><SCPDURL>/upnp/rendertransportSCPD.xml</SCPDURL>
<controlURL>/upnp/control/rendertransport1</controlURL><eventSubURL>/upnp/event/rendertransport1</eventSubURL></service>
</serviceList></device></root>`
	d, err := ParseDescription([]byte(doc), "http://192.168.1.20:49152/description.xml")
	if err != nil {
		t.Fatal(err)
	}
	avt := d.Services["AVTransport"]
	if d.FriendlyName != "Living Room" || avt.ControlURL != "http://192.168.1.20:49152/upnp/control/rendertransport1" {
		t.Fatalf("description = %+v", d)
	}
	if _, err := ParseDescription(
		[]byte(`<root><device><deviceType>urn:schemas-upnp-org:device:MediaServer:1</deviceType></device></root>`),
		"http://x/",
	); err == nil {
		t.Error("a MediaServer must be rejected")
	}
}

func TestDIDLGolden(t *testing.T) {
	item := playback.StreamItem{
		TrackID: 1234, URL: "http://192.168.1.10:8080/stream/1234?s=abcd&n=1", MIME: "audio/flac",
		Duration: 4*time.Minute + 12*time.Second,
		Meta: playback.TrackMeta{
			Title: `Rock & Roll <Live>`, Artist: "The Band", AlbumArtist: "The Band", Album: "Songs \"Live\"",
			TrackNo: 3, Year: 1999, Genre: "Rock", AlbumID: 56, ArtURL: "http://192.168.1.10:8080/art/7?size=600",
			SampleRate: 96000, BitDepth: 24, Channels: 2, Bitrate: 2304, Size: 41234567,
		},
	}
	got := []byte(DIDL(item))
	if err := xml.Unmarshal(got, new(struct{})); err != nil {
		t.Fatalf("DIDL is not well-formed XML: %v", err)
	}
	path := filepath.Join("testdata", "didl.golden.xml")
	if *update {
		_ = os.MkdirAll("testdata", 0o755)
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test -update)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("DIDL mismatch\n got: %s\nwant: %s", got, want)
	}
}

func TestDurations(t *testing.T) {
	for in, want := range map[string]time.Duration{
		"0:04:12": 4*time.Minute + 12*time.Second, "1:00:00.500": time.Hour + 500*time.Millisecond,
		"NOT_IMPLEMENTED": 0, "": 0, "0:00:01.1/3": 1100 * time.Millisecond,
	} {
		if got := parseUPnPDuration(in); got != want {
			t.Errorf("parseUPnPDuration(%q) = %v, want %v", in, got, want)
		}
	}
	if formatTarget(3723*time.Second) != "1:02:03" || formatDIDLDuration(1500*time.Millisecond) != "0:00:01.500" {
		t.Error("format")
	}
	if got := sinkMIMEs(
		"http-get:*:audio/flac:*,http-get:*:audio/mpeg:DLNA.ORG_PN=MP3,rtsp-rtp-udp:*:audio/L16:*,http-get:*:audio/flac:*",
	); len(
		got,
	) != 2 {
		t.Errorf("sinkMIMEs = %v", got)
	}
}

func TestSOAPRetriesDroppedConnection(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 1 {
			// Close the connection without a response, like a device dropping it.
			conn, _, _ := w.(http.Hijacker).Hijack()
			conn.Close()
			return
		}
		_, _ = w.Write([]byte(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body>` +
			`<u:PlayResponse xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"></u:PlayResponse></s:Body></s:Envelope>`))
	}))
	defer srv.Close()
	if _, err := Call(
		context.Background(),
		srv.Client(),
		srv.URL,
		AVTransport1,
		"Play",
		Arg{"InstanceID", "0"},
	); err != nil {
		t.Fatalf("Play after a dropped connection: %v", err)
	}
	if calls != 2 {
		t.Errorf("calls = %d", calls)
	}
}

func TestPickURI(t *testing.T) {
	if got := pickURI(
		"THIRD-DLNA",
		"http://192.168.1.10:8080/stream/1?s=a&n=1",
	); got != "http://192.168.1.10:8080/stream/1?s=a&n=1" {
		t.Errorf("pickURI = %q", got)
	}
	if got := pickURI("spotify:track:x", "http://x/"); got != "spotify:track:x" {
		t.Errorf("pickURI = %q", got)
	}
	if pickURI("THIRD-DLNA", "") != "" || IsURI("") || IsURI("1:00") {
		t.Error("placeholders and times must not count as URIs")
	}
}

func TestEventCallbackLANOnly(t *testing.T) {
	mux := http.NewServeMux()
	NewDriver(Options{Mux: mux, LANOnly: true, DisableListen: true})
	for _, tc := range []struct {
		remote string
		want   int
	}{
		{"203.0.113.5:4000", http.StatusForbidden},
		{"100.64.0.7:4000", http.StatusForbidden},
		// A LAN sender reaches the hub, which refuses the unknown subscription.
		{"192.168.1.20:4000", http.StatusPreconditionFailed},
	} {
		req := httptest.NewRequest("NOTIFY", EventPath+"uuid:00000000-0000-0000-0000-000000000001/avt", nil)
		req.RemoteAddr = tc.remote
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("NOTIFY from %s = %d, want %d", tc.remote, rec.Code, tc.want)
		}
	}
}
