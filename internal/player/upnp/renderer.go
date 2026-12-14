package upnp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/player/linkplay"
)

const (
	pollPlaying = time.Second
	pollIdle    = 5 * time.Second
	callTimeout = 5 * time.Second
	// pollFastFor is how long after a command the renderer is polled as often as
	// while playing: renderers change state then, sometimes on their own (a WiiM
	// Pro Plus starts playing when it seeks while paused).
	pollFastFor = 5 * time.Second
	// maxFailures consecutive failed polls mark the renderer as gone.
	maxFailures = 6
)

// Renderer drives one UPnP MediaRenderer as a playback.Player.
type Renderer struct {
	desc     *Description
	client   *http.Client
	log      zerolog.Logger
	hub      *eventHub
	callback string // base URL of our server as seen by the renderer
	lp       *linkplay.Client
	info     playback.PlayerInfo
	caps     playback.Capabilities
	status   chan playback.PlayerStatus
	onGone   func(*Renderer)

	closeOnce sync.Once
	mu        sync.Mutex
	cur       playback.PlayerStatus
	closed    bool
	subs      map[string]*subscription
	evented   map[string]bool // services with a live subscription
	wake      chan struct{}
	wakeNow   chan struct{}
	fastUntil atomic.Int64 // unix nanoseconds; see pollFastFor
	cancel    context.CancelFunc
	done      chan struct{}
}

// rendererOptions configure a new Renderer.
type rendererOptions struct {
	Client   *http.Client
	Log      zerolog.Logger
	Hub      *eventHub
	Callback string
	OnGone   func(*Renderer)
}

// newRenderer inspects the device (protocol info, SCPD) and starts its event and poll loops.
func newRenderer(ctx context.Context, desc *Description, o rendererOptions) *Renderer {
	host := ""
	if u, err := url.Parse(desc.Location); err == nil {
		host = u.Hostname()
	}
	r := &Renderer{
		desc:     desc,
		client:   o.Client,
		hub:      o.Hub,
		callback: strings.TrimSuffix(o.Callback, "/"),
		onGone:   o.OnGone,
		log:      o.Log.With().Str("renderer", desc.FriendlyName).Str("udn", desc.UDN).Logger(),
		status:   make(chan playback.PlayerStatus, 16),
		subs:     map[string]*subscription{},
		evented:  map[string]bool{},
		wake:     make(chan struct{}, 1),
		wakeNow:  make(chan struct{}, 1),
		done:     make(chan struct{}),
	}
	r.info = playback.PlayerInfo{
		ID:           desc.UDN,
		Name:         desc.FriendlyName,
		Driver:       "upnp",
		Model:        strings.TrimSpace(desc.ModelName + " " + desc.ModelNumber),
		Manufacturer: desc.Manufacturer,
		Address:      host,
	}
	if r.info.Name == "" {
		r.info.Name = desc.ModelName
	}
	r.cur.Volume = -1
	r.inspect(ctx)
	if linkplay.Matches(desc.Manufacturer, desc.ModelName) && host != "" {
		r.lp = linkplay.New(host)
	}
	loopCtx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	go r.loop(loopCtx)
	return r
}

// inspect reads the sink protocol list and the AVTransport actions.
func (r *Renderer) inspect(ctx context.Context) {
	r.caps = playback.Capabilities{Volume: r.has("RenderingControl"), Seek: true}
	if cm, ok := r.desc.Services["ConnectionManager"]; ok {
		c, cancel := context.WithTimeout(ctx, callTimeout)
		out, err := Call(c, r.client, cm.ControlURL, cm.Type, "GetProtocolInfo")
		cancel()
		if err == nil {
			r.caps.Formats = sinkMIMEs(out["Sink"])
		} else {
			r.log.Debug().Err(err).Msg("GetProtocolInfo")
		}
	}
	if avt, ok := r.desc.Services["AVTransport"]; ok && avt.SCPDURL != "" {
		c, cancel := context.WithTimeout(ctx, callTimeout)
		actions, err := FetchActions(c, r.client, avt.SCPDURL)
		cancel()
		if err == nil {
			r.caps.Gapless = actions["SetNextAVTransportURI"]
			r.caps.Seek = actions["Seek"]
		} else {
			// Without the SCPD, try gapless and fall back if the renderer rejects it.
			r.caps.Gapless = true
		}
	}
}

func (r *Renderer) has(service string) bool {
	_, ok := r.desc.Services[service]
	return ok
}

// sinkMIMEs extracts MIME types from a GetProtocolInfo sink list.
func sinkMIMEs(sink string) []string {
	seen := map[string]bool{}
	var out []string
	for _, pi := range strings.Split(sink, ",") {
		parts := strings.Split(strings.TrimSpace(pi), ":")
		if len(parts) < 3 || !strings.HasPrefix(parts[0], "http-get") {
			continue
		}
		mime := strings.ToLower(strings.TrimSpace(parts[2]))
		if mime != "" && mime != "*" && !seen[mime] {
			seen[mime] = true
			out = append(out, mime)
		}
	}
	return out
}

// Description returns the parsed device description.
func (r *Renderer) Description() *Description { return r.desc }

func (r *Renderer) ID() string                          { return r.desc.UDN }
func (r *Renderer) Info() playback.PlayerInfo           { return r.info }
func (r *Renderer) Capabilities() playback.Capabilities { return r.caps }
func (r *Renderer) Status() <-chan playback.PlayerStatus {
	return r.status
}

func (r *Renderer) avt(ctx context.Context, action string, args ...Arg) (map[string]string, error) {
	svc := r.desc.Services["AVTransport"]
	return Call(ctx, r.client, svc.ControlURL, svc.Type, action, append([]Arg{{"InstanceID", "0"}}, args...)...)
}

func (r *Renderer) rc(ctx context.Context, action string, args ...Arg) (map[string]string, error) {
	svc, ok := r.desc.Services["RenderingControl"]
	if !ok {
		return nil, playback.ErrUnsupported
	}
	return Call(ctx, r.client, svc.ControlURL, svc.Type, action, append([]Arg{{"InstanceID", "0"}}, args...)...)
}

// Load sets the transport URI and optionally starts playback.
func (r *Renderer) Load(ctx context.Context, item playback.StreamItem, autoplay bool) error {
	_, err := r.avt(ctx, "SetAVTransportURI", Arg{"CurrentURI", item.URL}, Arg{"CurrentURIMetaData", DIDL(item)})
	if err != nil {
		return err
	}
	r.mu.Lock()
	r.cur.URI = item.URL
	r.cur.Position = 0
	r.cur.Duration = item.Duration
	r.cur.Detached = false // the input mode is re-read on a later poll
	r.mu.Unlock()
	if item.StartAt > 0 && r.caps.Seek {
		// Many renderers accept Seek on a loaded, stopped transport, so playback
		// starts at the right place. Those that refuse are sought by the session
		// once playing (muted in the meantime), so the error is not fatal.
		if _, err := r.avt(
			ctx,
			"Seek",
			Arg{"Unit", "REL_TIME"},
			Arg{"Target", formatTarget(item.StartAt)},
		); err != nil {
			r.log.Debug().Err(err).Msg("Seek before Play refused")
		}
	}
	if autoplay {
		if err := r.play(ctx); err != nil {
			return err
		}
	}
	r.poke()
	return nil
}

// play sends Play, retrying while the renderer is still transitioning (error 701).
func (r *Renderer) play(ctx context.Context) error {
	var err error
	for attempt := 0; attempt < 6; attempt++ {
		_, err = r.avt(ctx, "Play", Arg{"Speed", "1"})
		if err == nil || !IsUPnPError(err, ErrTransitionNotAvailable) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(300 * time.Millisecond):
		}
	}
	return err
}

// SetNext preloads the next track for gapless playback; nil clears it.
func (r *Renderer) SetNext(ctx context.Context, item *playback.StreamItem) error {
	if !r.caps.Gapless {
		return nil
	}
	var err error
	if item == nil {
		_, err = r.avt(ctx, "SetNextAVTransportURI", Arg{"NextURI", ""}, Arg{"NextURIMetaData", ""})
	} else {
		_, err = r.avt(ctx, "SetNextAVTransportURI", Arg{"NextURI", item.URL}, Arg{"NextURIMetaData", DIDL(*item)})
	}
	var se *SOAPError
	if errors.As(err, &se) && (se.Code == 401 || se.Code == 602) { // invalid or optional action not implemented
		r.log.Info().Msg("renderer does not support SetNextAVTransportURI; gapless disabled")
		r.caps.Gapless = false
	}
	return err
}

func (r *Renderer) Play(ctx context.Context) error {
	err := r.play(ctx)
	r.poke()
	return err
}

func (r *Renderer) Pause(ctx context.Context) error {
	_, err := r.avt(ctx, "Pause")
	r.poke()
	return err
}

func (r *Renderer) Stop(ctx context.Context) error {
	_, err := r.avt(ctx, "Stop")
	r.poke()
	return err
}

func (r *Renderer) Seek(ctx context.Context, pos time.Duration) error {
	_, err := r.avt(ctx, "Seek", Arg{"Unit", "REL_TIME"}, Arg{"Target", formatTarget(pos)})
	r.poke()
	return err
}

func (r *Renderer) SetVolume(ctx context.Context, pct int) error {
	_, err := r.rc(ctx, "SetVolume", Arg{"Channel", "Master"}, Arg{"DesiredVolume", strconv.Itoa(pct)})
	if err != nil && r.lp != nil {
		// Fall back to the LinkPlay API when RenderingControl misbehaves.
		if lerr := r.lp.SetVolume(ctx, pct); lerr == nil {
			err = nil
		}
	}
	if err == nil {
		r.mu.Lock()
		r.cur.Volume = pct
		r.mu.Unlock()
		r.publish()
	}
	return err
}

func (r *Renderer) SetMute(ctx context.Context, on bool) error {
	v := "0"
	if on {
		v = "1"
	}
	_, err := r.rc(ctx, "SetMute", Arg{"Channel", "Master"}, Arg{"DesiredMute", v})
	if err == nil {
		r.mu.Lock()
		r.cur.Muted = on
		r.mu.Unlock()
		r.publish()
	}
	return err
}

// Close stops the loops, unsubscribes and closes the status channel.
func (r *Renderer) Close() error {
	r.closeOnce.Do(func() {
		r.cancel()
		<-r.done
	})
	return nil
}

// pokeNow asks the poll loop to run immediately.
func (r *Renderer) pokeNow() {
	select {
	case r.wakeNow <- struct{}{}:
	default:
	}
}

func (r *Renderer) poke() {
	r.fastUntil.Store(time.Now().Add(pollFastFor).UnixNano())
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

// --- event and poll loop ----------------------------------------------------

func (r *Renderer) loop(ctx context.Context) {
	defer close(r.done)
	defer func() {
		r.mu.Lock()
		r.closed = true
		close(r.status)
		r.mu.Unlock()
	}()
	r.hub.register(r.desc.UDN, r.onEvent)
	defer r.hub.unregister(r.desc.UDN)
	defer r.unsubscribeAll()

	r.subscribeAll(ctx)
	renew := time.NewTimer(r.nextRenewal())
	defer renew.Stop()
	poll := time.NewTimer(0)
	defer poll.Stop()
	failures := 0
	tick := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-renew.C:
			r.subscribeAll(ctx)
			renew.Reset(r.nextRenewal())
		case <-r.wake:
			resetTimer(poll, 150*time.Millisecond)
		case <-r.wakeNow:
			resetTimer(poll, 0)
		case <-poll.C:
			tick++
			if err := r.pollOnce(ctx, tick); err != nil {
				failures++
				r.log.Debug().Err(err).Int("failures", failures).Msg("poll failed")
				if failures >= maxFailures && r.onGone != nil {
					go r.onGone(r)
				}
			} else {
				failures = 0
			}
			poll.Reset(r.pollInterval())
		}
	}
}

func resetTimer(t *time.Timer, d time.Duration) {
	if !t.Stop() {
		select {
		case <-t.C:
		default:
		}
	}
	t.Reset(d)
}

func (r *Renderer) pollInterval() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cur.State == playback.StatePlaying || r.cur.State == playback.StateLoading ||
		time.Now().UnixNano() < r.fastUntil.Load() {
		return pollPlaying
	}
	return pollIdle
}

func (r *Renderer) nextRenewal() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	next := time.Minute // retry failed subscriptions after a minute
	for _, s := range r.subs {
		if s.sid != "" {
			if d := time.Until(s.renewAt()); d < next {
				next = d
			}
		}
	}
	return max(next, 5*time.Second)
}

func (r *Renderer) subscribeAll(ctx context.Context) {
	if r.callback == "" {
		return
	}
	for _, name := range []string{"AVTransport", "RenderingControl"} {
		svc, ok := r.desc.Services[name]
		if !ok || svc.EventURL == "" {
			continue
		}
		r.mu.Lock()
		s := r.subs[name]
		if s == nil {
			s = &subscription{
				service: name, eventURL: svc.EventURL,
				callback: r.callback + EventPath + url.PathEscape(r.desc.UDN) + "/" + name,
			}
			r.subs[name] = s
		}
		r.mu.Unlock()
		c, cancel := context.WithTimeout(ctx, callTimeout)
		err := s.subscribe(c, r.client)
		if err != nil && s.sid == "" {
			// A failed renewal: start a fresh subscription.
			err = s.subscribe(c, r.client)
		}
		cancel()
		r.mu.Lock()
		r.evented[name] = err == nil
		r.mu.Unlock()
		if err != nil {
			r.log.Debug().Err(err).Str("service", name).Msg("GENA subscription failed; polling only")
		}
	}
}

func (r *Renderer) unsubscribeAll() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	r.mu.Lock()
	subs := make([]*subscription, 0, len(r.subs))
	for _, s := range r.subs {
		subs = append(subs, s)
	}
	r.mu.Unlock()
	for _, s := range subs {
		s.unsubscribe(ctx, r.client)
	}
}

// onEvent handles a GENA NOTIFY for this renderer.
func (r *Renderer) onEvent(service string, props map[string]string) {
	lc, ok := props["LastChange"]
	if !ok {
		return
	}
	vals := parseLastChange(lc)
	r.mu.Lock()
	switch service {
	case "AVTransport":
		if v, ok := vals["TransportState"]; ok {
			st := mapState(v)
			if st == playback.StateStopped && r.cur.State != playback.StateStopped {
				// Events carry no position, and whether a stop is the end of the
				// track depends on it: let an immediate poll report the stop with a
				// fresh position instead of the one from the last poll.
				r.mu.Unlock()
				r.pokeNow()
				return
			}
			r.cur.State = st
		}
		if uri := pickURI(vals["CurrentTrackURI"], vals["AVTransportURI"]); uri != "" {
			if uri != r.cur.URI {
				// A new item starts; the last polled position belongs to the old one.
				r.cur.Position = 0
			}
			r.cur.URI = uri
		}
		if v, ok := vals["CurrentTrackDuration"]; ok {
			if d := parseUPnPDuration(v); d > 0 {
				r.cur.Duration = d
			}
		}
	case "RenderingControl":
		if v, ok := vals["Volume/Master"]; ok {
			if n, err := strconv.Atoi(v); err == nil {
				r.cur.Volume = n
			}
		}
		if v, ok := vals["Mute/Master"]; ok {
			r.cur.Muted = v == "1" || strings.EqualFold(v, "true")
		}
	}
	r.mu.Unlock()
	r.publish()
	r.poke()
}

// pollOnce reads transport, position and (periodically) volume.
func (r *Renderer) pollOnce(ctx context.Context, tick int) error {
	c, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	ti, err := r.avt(c, "GetTransportInfo")
	if err != nil {
		return err
	}
	pi, err := r.avt(c, "GetPositionInfo")
	if err != nil {
		return err
	}
	uri := pickURI(pi["TrackURI"])
	if uri == "" && pi["TrackURI"] != "" {
		// A placeholder such as "THIRD-DLNA": ask for the transport URI instead.
		if mi, err := r.avt(c, "GetMediaInfo"); err == nil {
			uri = pickURI(mi["CurrentURI"])
		}
	}
	r.mu.Lock()
	r.cur.State = mapState(ti["CurrentTransportState"])
	if uri != "" {
		r.cur.URI = uri
	}
	r.cur.Position = parseUPnPDuration(pi["RelTime"])
	if d := parseUPnPDuration(pi["TrackDuration"]); d > 0 {
		r.cur.Duration = d
	}
	evented := r.evented["RenderingControl"]
	r.mu.Unlock()

	if r.has("RenderingControl") && (!evented || tick%10 == 1) {
		if out, err := r.rc(c, "GetVolume", Arg{"Channel", "Master"}); err == nil {
			if n, err := strconv.Atoi(out["CurrentVolume"]); err == nil {
				r.mu.Lock()
				r.cur.Volume = n
				r.mu.Unlock()
			}
		}
		if out, err := r.rc(c, "GetMute", Arg{"Channel", "Master"}); err == nil {
			r.mu.Lock()
			r.cur.Muted = out["CurrentMute"] == "1" || strings.EqualFold(out["CurrentMute"], "true")
			r.mu.Unlock()
		}
	}
	if r.lp != nil && tick%5 == 1 {
		if st, err := r.lp.PlayerStatus(c); err == nil {
			r.mu.Lock()
			r.cur.Detached = st.OtherSource() != ""
			r.mu.Unlock()
		}
	}
	r.publish()
	return nil
}

// pickURI returns the first candidate that is a real URI. Some renderers report a
// placeholder instead of the track URI while playing a DLNA stream (a WiiM Pro Plus
// reports "THIRD-DLNA"); such values must not be mistaken for another source.
func pickURI(candidates ...string) string {
	for _, c := range candidates {
		if IsURI(c) {
			return strings.TrimSpace(c)
		}
	}
	return ""
}

// IsURI reports whether s has a URI scheme ("http://…", "spotify:track:…").
func IsURI(s string) bool {
	s = strings.TrimSpace(s)
	i := strings.IndexByte(s, ':')
	if i <= 0 {
		return false
	}
	// RFC 3986: scheme = ALPHA *( ALPHA / DIGIT / "+" / "-" / "." )
	for j, c := range s[:i] {
		letter := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
		other := c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
		if !letter && (j == 0 || !other) {
			return false
		}
	}
	return true
}

func mapState(s string) playback.State {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "PLAYING":
		return playback.StatePlaying
	case "PAUSED_PLAYBACK", "PAUSED_RECORDING":
		return playback.StatePaused
	case "TRANSITIONING":
		return playback.StateLoading
	default: // STOPPED, NO_MEDIA_PRESENT
		return playback.StateStopped
	}
}

// publish hands the merged status to the session. The send happens under the
// lock so that it can never race with the channel being closed.
func (r *Renderer) publish() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return
	}
	st := r.cur
	select {
	case r.status <- st:
	default:
		// The session is slow; drop the oldest update and keep the newest.
		select {
		case <-r.status:
		default:
		}
		select {
		case r.status <- st:
		default:
		}
	}
}
