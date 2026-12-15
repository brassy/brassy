// Package upnptest provides a fake UPnP MediaRenderer for tests. It
// implements enough of AVTransport, RenderingControl, ConnectionManager and
// GENA to exercise the control point without hardware, records the actions
// it receives, and can simulate track ends, gapless handoffs and another
// application taking over the device.
package upnptest

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Options tune the fake renderer.
type Options struct {
	Name         string
	Manufacturer string
	Model        string
	// NoGapless removes SetNextAVTransportURI from the AVTransport SCPD.
	NoGapless bool
	// NoEvents makes SUBSCRIBE fail so the control point has to poll.
	NoEvents bool
	// SeekWhenStopped accepts Seek on a loaded but stopped transport, so playback
	// can start at the sought position. Otherwise Seek needs PLAYING or PAUSED.
	SeekWhenStopped bool
	// StaleDuration keeps reporting the previous item's duration after
	// SetAVTransportURI until 1.5 s after the new item starts playing.
	StaleDuration bool
	// SeekGlitch reports STOPPED for a moment while seeking during playback.
	SeekGlitch bool
	// TrackURIPlaceholder is reported as CurrentTrackURI and TrackURI instead of
	// the real URI, as a WiiM Pro Plus does ("THIRD-DLNA") while playing a DLNA
	// stream. AVTransportURI and GetMediaInfo's CurrentURI stay real.
	TrackURIPlaceholder string
	// StoppedAtDuration reports the track's full duration as RelTime whenever the
	// transport is STOPPED, even mid-track, as a WiiM Pro Plus does.
	StoppedAtDuration bool
	// StalePosition keeps playing the previous item after SetAVTransportURI until
	// Play takes effect, so polls report the new URI with the old item's state and
	// position, as a WiiM Pro Plus does.
	StalePosition bool
	// SeekPlays starts playback when seeking while paused, landing a second before
	// the target, as a WiiM Pro Plus does.
	SeekPlays bool
	// UDN overrides the device's unique name (default: a fixed placeholder).
	UDN string
	// Addr is the listen address (default: a random port on 127.0.0.1).
	Addr string
	// AutoAdvance finishes tracks when their duration has elapsed, like a real device.
	AutoAdvance bool
	// Lag delays the effect of Play, Pause, Seek, SetVolume and SetMute; until then
	// polls and events still report the old values, as some real renderers do.
	Lag time.Duration
}

// Renderer is a fake MediaRenderer served over HTTP.
type Renderer struct {
	*httptest.Server
	UDN string
	o   Options

	mu       sync.Mutex
	actions  []string
	state    string // STOPPED | PLAYING | PAUSED_PLAYBACK | TRANSITIONING | NO_MEDIA_PRESENT
	uri      string
	meta     string
	nextURI  string
	nextMeta string
	duration time.Duration
	pos      time.Duration
	posAt    time.Time
	volume   int
	muted    bool
	subs     map[string]string // service -> callback URL
	seq      map[string]int
	closed   bool
	audible  []time.Duration // positions at which sound started (playing and not muted)
	newDur   time.Duration   // duration that StaleDuration has not reported yet
	stalePos bool            // StalePosition: still playing the previous item
	lagged   []laggedChange  // changes waiting for Options.Lag, in command order
	wake     chan struct{}   // signals the lag worker that lagged has grown
	stop     chan struct{}   // closed by Close
}

// laggedChange is a state change that takes effect at due; fn reports whether
// subscribers should be notified.
type laggedChange struct {
	due time.Time
	fn  func() bool
}

// New starts a fake renderer.
func New(o Options) *Renderer {
	if o.Name == "" {
		o.Name = "Fake Renderer"
	}
	if o.Manufacturer == "" {
		o.Manufacturer = "Test Corp"
	}
	if o.Model == "" {
		o.Model = "Fake 1"
	}
	if o.UDN == "" {
		o.UDN = "uuid:00000000-0000-0000-0000-00000000fa4e"
	}
	r := &Renderer{
		UDN: o.UDN, o: o, state: "NO_MEDIA_PRESENT", volume: 30,
		subs: map[string]string{}, seq: map[string]int{},
		wake: make(chan struct{}, 1), stop: make(chan struct{}),
	}
	if o.Lag > 0 {
		go r.applyLagged()
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /desc.xml", r.description)
	mux.HandleFunc("GET /avt.xml", r.avtSCPD)
	mux.HandleFunc("GET /rc.xml", func(w http.ResponseWriter, _ *http.Request) {
		writeSCPD(w, "GetVolume", "SetVolume", "GetMute", "SetMute")
	})
	mux.HandleFunc("GET /cm.xml", func(w http.ResponseWriter, _ *http.Request) { writeSCPD(w, "GetProtocolInfo") })
	mux.HandleFunc("POST /ctl/{svc}", r.control)
	mux.HandleFunc("/evt/{svc}", r.events)
	if o.Addr == "" {
		r.Server = httptest.NewServer(mux)
	} else {
		r.Server = httptest.NewUnstartedServer(mux)
		if ln, err := net.Listen("tcp", o.Addr); err == nil {
			r.Listener.Close()
			r.Listener = ln
		}
		r.Start()
	}
	if o.AutoAdvance {
		go r.autoAdvance()
	}
	return r
}

// autoAdvance ends tracks once their duration has elapsed, until the server closes.
func (r *Renderer) autoAdvance() {
	t := time.NewTicker(200 * time.Millisecond)
	defer t.Stop()
	for range t.C {
		r.mu.Lock()
		closed := r.closed
		ended := r.state == "PLAYING" && r.duration > 0 && r.position() >= r.duration
		r.mu.Unlock()
		if closed {
			return
		}
		if ended {
			r.FinishTrack()
		}
	}
}

// Close stops the server.
func (r *Renderer) Close() {
	r.mu.Lock()
	if !r.closed {
		close(r.stop)
	}
	r.closed = true
	r.mu.Unlock()
	r.Server.Close()
}

// Location is the device description URL.
func (r *Renderer) Location() string { return r.URL + "/desc.xml" }

// Actions returns the SOAP actions received so far.
func (r *Renderer) Actions() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string{}, r.actions...)
}

// State returns the transport state, current URI, next URI and volume.
func (r *Renderer) State() (state, uri, next string, volume int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.state, r.uri, r.nextURI, r.volume
}

// AudibleStarts returns the positions at which sound started: Play while not
// muted, or unmuting while playing.
func (r *Renderer) AudibleStarts() []time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]time.Duration{}, r.audible...)
}

// Muted reports the device mute state.
func (r *Renderer) Muted() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.muted
}

// Position returns the current playback position.
func (r *Renderer) Position() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.position()
}

// Metadata returns the DIDL-Lite sent with the current URI.
func (r *Renderer) Metadata() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.meta
}

// Subscribed reports whether a GENA subscription exists for the service.
func (r *Renderer) Subscribed(service string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.subs[service] != ""
}

// FinishTrack simulates the current track reaching its end: with a next URI
// set, the renderer switches to it without stopping (gapless); otherwise it stops.
func (r *Renderer) FinishTrack() {
	r.mu.Lock()
	if r.nextURI != "" {
		r.uri, r.meta = r.nextURI, r.nextMeta
		r.nextURI, r.nextMeta = "", ""
		r.duration = didlDuration(r.meta)
		r.pos, r.posAt = 0, time.Now()
		r.state = "PLAYING"
	} else {
		r.pos = r.duration
		r.state = "STOPPED"
	}
	r.mu.Unlock()
	r.notifyAVT()
}

// TakeOver simulates another app (or input) taking over the renderer.
func (r *Renderer) TakeOver(uri string) { r.TakeOverFor(uri, 0) }

// TakeOverFor is TakeOver with an item of the given duration.
func (r *Renderer) TakeOverFor(uri string, d time.Duration) {
	r.mu.Lock()
	r.uri, r.meta, r.nextURI = uri, "", ""
	r.duration = d
	r.state = "PLAYING"
	r.pos, r.posAt = 0, time.Now()
	r.mu.Unlock()
	r.notifyAVT()
}

// SetVolumeLocally simulates the volume being changed on the device or in its app.
func (r *Renderer) SetVolumeLocally(v int) {
	r.mu.Lock()
	r.volume = v
	r.mu.Unlock()
	r.notifyRC()
}

func (r *Renderer) description(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	fmt.Fprintf(w, `<?xml version="1.0"?>
<root xmlns="urn:schemas-upnp-org:device-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <device>
    <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
    <friendlyName>%s</friendlyName>
    <manufacturer>%s</manufacturer>
    <modelName>%s</modelName>
    <UDN>%s</UDN>
    <serviceList>
      <service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
        <SCPDURL>/avt.xml</SCPDURL><controlURL>/ctl/avt</controlURL><eventSubURL>/evt/avt</eventSubURL></service>
      <service><serviceType>urn:schemas-upnp-org:service:RenderingControl:1</serviceType><serviceId>urn:upnp-org:serviceId:RenderingControl</serviceId>
        <SCPDURL>/rc.xml</SCPDURL><controlURL>/ctl/rc</controlURL><eventSubURL>/evt/rc</eventSubURL></service>
      <service><serviceType>urn:schemas-upnp-org:service:ConnectionManager:1</serviceType><serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
        <SCPDURL>/cm.xml</SCPDURL><controlURL>/ctl/cm</controlURL><eventSubURL>/evt/cm</eventSubURL></service>
    </serviceList>
  </device>
</root>`, html.EscapeString(r.o.Name), html.EscapeString(r.o.Manufacturer), html.EscapeString(r.o.Model), r.UDN)
}

func (r *Renderer) avtSCPD(w http.ResponseWriter, _ *http.Request) {
	actions := []string{
		"SetAVTransportURI",
		"Play",
		"Pause",
		"Stop",
		"Seek",
		"GetTransportInfo",
		"GetPositionInfo",
		"GetMediaInfo",
	}
	if !r.o.NoGapless {
		actions = append(actions, "SetNextAVTransportURI")
	}
	writeSCPD(w, actions...)
}

func writeSCPD(w http.ResponseWriter, actions ...string) {
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	fmt.Fprint(w, `<?xml version="1.0"?><scpd xmlns="urn:schemas-upnp-org:service-1-0"><actionList>`)
	for _, a := range actions {
		fmt.Fprintf(w, "<action><name>%s</name></action>", a)
	}
	fmt.Fprint(w, `</actionList></scpd>`)
}

var argRe = regexp.MustCompile(`(?s)<([A-Za-z]+)>(.*?)</[A-Za-z]+>`)

func (r *Renderer) control(w http.ResponseWriter, req *http.Request) {
	body, _ := io.ReadAll(req.Body)
	action := strings.Trim(req.Header.Get("SOAPACTION"), `"`)
	_, action, _ = strings.Cut(action, "#")
	args := map[string]string{}
	inner := string(body)
	if i := strings.Index(inner, "<u:"+action); i >= 0 {
		inner = inner[i:]
		inner = inner[strings.Index(inner, ">")+1:]
	}
	for _, m := range argRe.FindAllStringSubmatch(inner, -1) {
		args[m[1]] = html.UnescapeString(m[2])
	}
	r.mu.Lock()
	r.actions = append(r.actions, action)
	r.mu.Unlock()

	out, code := r.handle(req.PathValue("svc"), action, args)
	if code != 0 {
		w.WriteHeader(http.StatusInternalServerError)
		fmt.Fprintf(
			w,
			`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/"><s:Body><s:Fault>
<faultcode>s:Client</faultcode><faultstring>UPnPError</faultstring><detail><UPnPError xmlns="urn:schemas-upnp-org:control-1-0">
<errorCode>%d</errorCode><errorDescription>error</errorDescription></UPnPError></detail></s:Fault></s:Body></s:Envelope>`,
			code,
		)
		return
	}
	var b bytes.Buffer
	fmt.Fprintf(
		&b,
		`<?xml version="1.0"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="urn:schemas-upnp-org:service:x:1">`,
		action,
	)
	for _, kv := range out {
		fmt.Fprintf(&b, "<%s>", kv[0])
		_ = xml.EscapeText(&b, []byte(kv[1]))
		fmt.Fprintf(&b, "</%s>", kv[0])
	}
	fmt.Fprintf(&b, `</u:%sResponse></s:Body></s:Envelope>`, action)
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	_, _ = w.Write(b.Bytes())
}

func (r *Renderer) position() time.Duration {
	if r.state == "PLAYING" && !r.posAt.IsZero() {
		p := r.pos + time.Since(r.posAt)
		if r.duration > 0 && p > r.duration {
			p = r.duration
		}
		return p
	}
	return r.pos
}

// reportedPosition is the position GetPositionInfo reports.
func (r *Renderer) reportedPosition() time.Duration {
	if r.o.StoppedAtDuration && r.state == "STOPPED" && r.duration > 0 {
		return r.duration
	}
	return r.position()
}

//nolint:gocognit,funlen // a dispatch with one branch per command or object kind; split up it reads worse
func (r *Renderer) handle(svc, action string, a map[string]string) ([][2]string, int) {
	r.mu.Lock()
	var notifyAVT, notifyRC bool
	var out [][2]string
	code := 0
	switch svc + "/" + action {
	case "avt/SetAVTransportURI":
		r.uri, r.meta = a["CurrentURI"], a["CurrentURIMetaData"]
		r.nextURI, r.nextMeta = "", ""
		if r.o.StaleDuration {
			r.newDur = didlDuration(r.meta)
		} else {
			r.duration = didlDuration(r.meta)
		}
		if r.o.StalePosition && r.state == "PLAYING" {
			r.stalePos = true
			break
		}
		r.pos, r.posAt = 0, time.Time{}
		r.state = "STOPPED"
		notifyAVT = true
	case "avt/SetNextAVTransportURI":
		if r.o.NoGapless {
			code = 401
			break
		}
		r.nextURI, r.nextMeta = a["NextURI"], a["NextURIMetaData"]
	case "avt/Play":
		if r.uri == "" {
			code = 701
			break
		}
		if r.o.Lag > 0 && r.state != "PLAYING" {
			// Real renderers buffer before playing.
			r.state = "TRANSITIONING"
			notifyAVT = true
		}
		r.later(func() bool {
			if r.newDur > 0 {
				d := r.newDur
				r.newDur = 0
				time.AfterFunc(1500*time.Millisecond, func() {
					r.mu.Lock()
					r.duration = d
					r.mu.Unlock()
					r.notifyAVT()
				})
			}
			if r.stalePos {
				r.stalePos = false
				r.state, r.pos = "STOPPED", 0
			}
			if r.state != "PLAYING" {
				r.posAt = time.Now()
				if !r.muted {
					r.audible = append(r.audible, r.pos)
				}
			}
			r.state = "PLAYING"
			return true
		}, &notifyAVT)
	case "avt/Pause":
		r.later(func() bool {
			r.pos = r.position()
			r.state = "PAUSED_PLAYBACK"
			return true
		}, &notifyAVT)
	case "avt/Stop":
		r.pos, r.posAt = 0, time.Time{}
		r.state = "STOPPED"
		notifyAVT = true
	case "avt/Seek":
		if r.state == "STOPPED" && r.o.SeekWhenStopped && r.uri != "" {
			r.pos, r.posAt = parseHMS(a["Target"]), time.Time{}
			break
		}
		if r.state != "PLAYING" && r.state != "PAUSED_PLAYBACK" {
			code = 701 // transition not available while stopped or buffering
			break
		}
		target := parseHMS(a["Target"])
		if r.o.SeekPlays && r.state == "PAUSED_PLAYBACK" {
			r.later(func() bool {
				r.pos, r.posAt, r.state = max(target-time.Second, 0), time.Now(), "PLAYING"
				return true
			}, &notifyAVT)
			break
		}
		if r.o.SeekGlitch && r.state == "PLAYING" {
			r.state = "STOPPED"
			go r.notifyAVT()
			time.AfterFunc(300*time.Millisecond, func() {
				r.mu.Lock()
				r.pos, r.posAt, r.state = target, time.Now(), "PLAYING"
				r.mu.Unlock()
				r.notifyAVT()
			})
			break
		}
		r.later(func() bool {
			r.pos = target
			r.posAt = time.Now()
			return false
		}, &notifyAVT)
	case "avt/GetTransportInfo":
		out = [][2]string{{"CurrentTransportState", r.state}, {"CurrentTransportStatus", "OK"}, {"CurrentSpeed", "1"}}
	case "avt/GetPositionInfo":
		out = [][2]string{
			{"Track", "1"},
			{"TrackDuration", hms(r.duration)},
			{"TrackMetaData", r.meta},
			{"TrackURI", r.trackURI()},
			{"RelTime", hms(r.reportedPosition())},
			{"AbsTime", "NOT_IMPLEMENTED"},
			{"RelCount", "2147483647"},
			{"AbsCount", "2147483647"},
		}
	case "avt/GetMediaInfo":
		out = [][2]string{
			{"NrTracks", "1"},
			{"CurrentURI", r.uri},
			{"CurrentURIMetaData", r.meta},
			{"NextURI", r.nextURI},
			{"NextURIMetaData", r.nextMeta},
		}
	case "rc/GetVolume":
		out = [][2]string{{"CurrentVolume", strconv.Itoa(r.volume)}}
	case "rc/SetVolume":
		v, _ := strconv.Atoi(a["DesiredVolume"])
		r.later(func() bool { r.volume = v; return true }, &notifyRC)
	case "rc/GetMute":
		out = [][2]string{{"CurrentMute", boolStr(r.muted)}}
	case "rc/SetMute":
		m := a["DesiredMute"] == "1"
		r.later(func() bool {
			if r.muted && !m && r.state == "PLAYING" {
				r.audible = append(r.audible, r.position())
			}
			r.muted = m
			return true
		}, &notifyRC)
	case "cm/GetProtocolInfo":
		out = [][2]string{
			{"Source", ""},
			{"Sink", "http-get:*:audio/flac:*,http-get:*:audio/mpeg:*,http-get:*:audio/wav:*"},
		}
	default:
		code = 401
	}
	r.mu.Unlock()
	if notifyAVT {
		go r.notifyAVT()
	}
	if notifyRC {
		go r.notifyRC()
	}
	return out, code
}

// later applies a state change now, or after Options.Lag. It is called with r.mu
// held; fn reports whether subscribers should be notified. Delayed changes notify
// both services, which is harmless for the control point.
//
// Delayed changes take effect in the order the commands arrived, as on a real
// renderer. (Separate timers with the same delay may fire in any order, which once
// let an unmute overtake the seek before it.)
func (r *Renderer) later(fn func() bool, notify *bool) {
	if r.o.Lag <= 0 {
		*notify = fn()
		return
	}
	r.lagged = append(r.lagged, laggedChange{due: time.Now().Add(r.o.Lag), fn: fn})
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// applyLagged applies delayed changes one at a time, in order, each when it is due.
func (r *Renderer) applyLagged() {
	for {
		select {
		case <-r.stop:
			return
		case <-r.wake:
		}
		for {
			r.mu.Lock()
			if len(r.lagged) == 0 {
				r.mu.Unlock()
				break
			}
			c := r.lagged[0]
			r.mu.Unlock()
			select {
			case <-r.stop:
				return
			case <-time.After(time.Until(c.due)):
			}
			r.mu.Lock()
			r.lagged = r.lagged[1:]
			n := c.fn()
			r.mu.Unlock()
			if n {
				r.notifyAVT()
				r.notifyRC()
			}
		}
	}
}

func (r *Renderer) events(w http.ResponseWriter, req *http.Request) {
	svc := req.PathValue("svc")
	switch req.Method {
	case "SUBSCRIBE":
		if r.o.NoEvents {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if sid := req.Header.Get("SID"); sid != "" {
			w.Header().Set("SID", sid)
			w.Header().Set("TIMEOUT", "Second-300")
			return
		}
		cb := strings.Trim(req.Header.Get("CALLBACK"), "<>")
		r.mu.Lock()
		r.subs[svc] = cb
		r.mu.Unlock()
		w.Header().Set("SID", "uuid:sub-"+svc)
		w.Header().Set("TIMEOUT", "Second-300")
		// The initial event carries the current state (UDA 1.1, 4.2).
		go func() {
			time.Sleep(20 * time.Millisecond)
			switch svc {
			case "avt":
				r.notifyAVT()
			case "rc":
				r.notifyRC()
			}
		}()
	case "UNSUBSCRIBE":
		r.mu.Lock()
		delete(r.subs, svc)
		r.mu.Unlock()
	default:
		w.WriteHeader(http.StatusMethodNotAllowed)
	}
}

// trackURI is the URI reported as the current track (called with r.mu held).
func (r *Renderer) trackURI() string {
	if r.o.TrackURIPlaceholder != "" && strings.Contains(r.uri, "/stream/") {
		return r.o.TrackURIPlaceholder
	}
	return r.uri
}

func (r *Renderer) notifyAVT() {
	r.mu.Lock()
	lc := fmt.Sprintf(
		`<Event xmlns="urn:schemas-upnp-org:metadata-1-0/AVT/"><InstanceID val="0">`+
			`<TransportState val="%s"/><CurrentTrackURI val="%s"/><AVTransportURI val="%s"/>`+
			`<CurrentTrackDuration val="%s"/><NextAVTransportURI val="%s"/></InstanceID></Event>`,
		r.state,
		html.EscapeString(r.trackURI()),
		html.EscapeString(r.uri),
		hms(r.duration),
		html.EscapeString(r.nextURI),
	)
	r.mu.Unlock()
	r.notify("avt", lc)
}

func (r *Renderer) notifyRC() {
	r.mu.Lock()
	lc := fmt.Sprintf(`<Event xmlns="urn:schemas-upnp-org:metadata-1-0/RCS/"><InstanceID val="0">`+
		`<Volume channel="Master" val="%d"/><Mute channel="Master" val="%s"/></InstanceID></Event>`, r.volume, boolStr(r.muted))
	r.mu.Unlock()
	r.notify("rc", lc)
}

func (r *Renderer) notify(svc, lastChange string) {
	r.mu.Lock()
	cb := r.subs[svc]
	r.seq[svc]++
	seq := r.seq[svc] - 1
	r.mu.Unlock()
	if cb == "" {
		return
	}
	body := `<?xml version="1.0"?><e:propertyset xmlns:e="urn:schemas-upnp-org:event-1-0"><e:property><LastChange>` +
		html.EscapeString(lastChange) + `</LastChange></e:property></e:propertyset>`
	req, err := http.NewRequest("NOTIFY", cb, strings.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("NT", "upnp:event")
	req.Header.Set("NTS", "upnp:propchange")
	req.Header.Set("SID", "uuid:sub-"+svc)
	req.Header.Set("SEQ", strconv.Itoa(seq))
	if resp, err := http.DefaultClient.Do(req); err == nil {
		resp.Body.Close()
	}
}

var durRe = regexp.MustCompile(`duration="([0-9:.]+)"`)

func didlDuration(meta string) time.Duration {
	m := durRe.FindStringSubmatch(html.UnescapeString(meta))
	if m == nil {
		return 0
	}
	return parseHMS(m[1])
}

func parseHMS(s string) time.Duration {
	var h, m int
	var sec float64
	if _, err := fmt.Sscanf(s, "%d:%d:%f", &h, &m, &sec); err != nil {
		return 0
	}
	return time.Duration(h)*time.Hour + time.Duration(m)*time.Minute + time.Duration(sec*float64(time.Second))
}

func hms(d time.Duration) string {
	s := int(d / time.Second)
	return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
}

func boolStr(b bool) string {
	if b {
		return "1"
	}
	return "0"
}
