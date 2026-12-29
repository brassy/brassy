// Package nowplaying bridges the web UI's player bar, over the page's WebSocket, to macOS Now
// Playing and the media keys. docs/ARCHITECTURE.md has the messages and why the page decides.
package nowplaying

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/rs/zerolog/log"
)

// StatusReplaced closes a page's socket when a newer page connects; the page doesn't reconnect.
const StatusReplaced = websocket.StatusCode(4000)

const (
	artTimeout   = 5 * time.Second
	artMaxSize   = 4 << 20
	maxRedirects = 3
	// cmdBuffer is how many commands wait for the page before more are dropped.
	cmdBuffer = 8
	// maxTransit caps the time added for a state message's trip, against a page clock that is off.
	maxTransit = 5 * time.Second
)

// spotifyArtHosts are the hosts Spotify serves images from, as seen on the page; any other host's
// art is dropped.
var spotifyArtHosts = map[string]bool{
	"i.scdn.co":                   true,
	"mosaic.scdn.co":              true,
	"pickasso.spotifycdn.com":     true,
	"image-cdn-fa.spotifycdn.com": true,
	"image-cdn-ak.spotifycdn.com": true,
}

// Commands the system sends, as named on the socket.
const (
	CmdToggle   = "toggle"
	CmdPlay     = "play"
	CmdPause    = "pause"
	CmdNext     = "next"
	CmdPrevious = "previous"
	CmdSeek     = "seek"
)

// CmdOpen opens a page of the UI, for the app's menu.
const CmdOpen = "open"

// Command is a command for the page. Position is set for CmdSeek only and Page, a route name of
// the UI, for CmdOpen only.
type Command struct {
	Cmd      string
	Position time.Duration
	Page     string
}

func (c Command) MarshalJSON() ([]byte, error) {
	if c.Cmd == CmdSeek {
		return json.Marshal(struct {
			Cmd        string `json:"cmd"`
			PositionMs int64  `json:"positionMs"`
		}{c.Cmd, c.Position.Milliseconds()})
	}
	return json.Marshal(struct {
		Cmd  string `json:"cmd"`
		Page string `json:"page,omitempty"`
	}{c.Cmd, c.Page})
}

// Info is what Now Playing shows. Elapsed is the position when it was set.
type Info struct {
	Title, Artist, Album string
	Duration, Elapsed    time.Duration
	Playing              bool
	CanSeek              bool
	Disabled             bool // every command is disabled
}

// Native is the system's Now Playing. Its calls must not block on the main thread.
type Native interface {
	// Set publishes info, keeping the artwork.
	Set(info Info)
	// SetArt sets the artwork from an encoded image; nil removes it.
	SetArt(img []byte)
	// Clear removes the info and the artwork, and reports playback stopped.
	Clear()
	// Close clears and stops taking commands; on the main thread, before it returns.
	Close()
}

// stateMsg is the page's {"type":"state"} message.
type stateMsg struct {
	Type       string     `json:"type"`
	Title      nullString `json:"title"`
	Artist     string     `json:"artist"`
	Album      string     `json:"album"`
	DurationMs int64      `json:"durationMs"`
	PositionMs int64      `json:"positionMs"`
	SentAt     int64      `json:"sentAt"`
	Playing    bool       `json:"playing"`
	CanSeek    bool       `json:"canSeek"`
	Disabled   bool       `json:"disabled"`
	Art        *artRef    `json:"art"`
}

// nullString tells a JSON null, which clears Now Playing, from a missing field, which is refused.
type nullString struct {
	present bool
	value   *string
}

func (n *nullString) UnmarshalJSON(b []byte) error {
	n.present = true
	return json.Unmarshal(b, &n.value)
}

type artRef struct {
	BrassyID   *int64 `json:"brassyId"`
	SpotifyURL string `json:"spotifyUrl"`
}

// client is one page's connection.
type client struct {
	cmds chan Command
	// kick is closed to close the socket with code.
	kick chan struct{}
	code websocket.StatusCode
}

// Hub serves the page's WebSocket at /desktop/nowplaying and keeps Native in step with it. One
// page is served at a time: a newer one replaces the older.
type Hub struct {
	native  Native
	artBase string
	client  *http.Client
	now     func() time.Time

	cur atomic.Pointer[client]

	mu      sync.Mutex
	closed  bool
	artKey  string             // the art reference of the current state; "" for none
	artGen  int                // counts art reference changes, so a late image is dropped
	artStop context.CancelFunc // cancels the fetch under way
	cached  struct {
		key string
		img []byte
	}
}

// New returns a hub driving the Native that native returns. native is given the hub's Command,
// for the system's remote commands. Brassy art is fetched from artBase, the proxy's own loopback
// URL.
func New(native func(command func(Command) bool) Native, artBase string) *Hub {
	h := &Hub{
		artBase: artBase,
		client: &http.Client{
			Timeout: artTimeout,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) > maxRedirects || !spotifyArt(req.URL) {
					return errors.New("redirect not followed")
				}
				return nil
			},
		},
		now: time.Now,
	}
	h.native = native(h.Command)
	return h
}

// Command passes c to the page. It never blocks, and reports false when no page is connected or
// the page is behind on commands.
func (h *Hub) Command(c Command) bool {
	cl := h.cur.Load()
	if cl == nil {
		return false
	}
	select {
	case cl.cmds <- c:
		return true
	default:
		return false
	}
}

// Close clears Now Playing, closes the page's socket and refuses new ones.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closed = true
	h.dropArt()
	cl := h.cur.Swap(nil)
	h.mu.Unlock()
	h.native.Close()
	if cl != nil {
		cl.code = websocket.StatusGoingAway
		close(cl.kick)
	}
}

func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// The proxy has let only its own Host and Origin through; Accept checks they agree.
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	conn.SetReadLimit(16 << 10)

	c := &client{cmds: make(chan Command, cmdBuffer), kick: make(chan struct{})}
	if !h.attach(c) {
		_ = conn.Close(websocket.StatusGoingAway, "closing")
		return
	}
	defer h.detach(c)

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			h.receive(c, data)
		}
	}()

	for {
		select {
		case <-ctx.Done():
			return
		case <-c.kick:
			_ = conn.Close(c.code, "replaced")
			return
		case cmd := <-c.cmds:
			b, err := json.Marshal(cmd)
			if err != nil {
				continue
			}
			wctx, wcancel := context.WithTimeout(ctx, 5*time.Second)
			err = conn.Write(wctx, websocket.MessageText, b)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}

// attach makes c the current page, replacing the previous one.
func (h *Hub) attach(c *client) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	if old := h.cur.Swap(c); old != nil {
		old.code = StatusReplaced
		close(old.kick)
	}
	return true
}

// detach clears Now Playing when c, the current page, has gone.
func (h *Hub) detach(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.cur.CompareAndSwap(c, nil) {
		return
	}
	h.clear()
}

func (h *Hub) clear() {
	h.artKey = ""
	h.dropArt()
	h.native.Clear()
}

// receive applies a message from c, unless c has been replaced since.
func (h *Hub) receive(c *client, data []byte) {
	m, err := parseState(data)
	if err != nil {
		log.Warn().Err(err).Msg("now playing: message refused")
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || h.cur.Load() != c {
		return
	}
	if m.Title.value == nil {
		h.clear()
		return
	}
	h.native.Set(h.info(m))
	h.setArt(m.Art)
}

func (h *Hub) info(m stateMsg) Info {
	elapsed := time.Duration(m.PositionMs) * time.Millisecond
	if m.Playing && m.SentAt > 0 {
		transit := h.now().Sub(time.UnixMilli(m.SentAt))
		elapsed += min(max(transit, 0), maxTransit)
	}
	duration := time.Duration(m.DurationMs) * time.Millisecond
	if duration > 0 {
		elapsed = min(elapsed, duration)
	}
	return Info{
		Title: *m.Title.value, Artist: m.Artist, Album: m.Album,
		Duration: duration, Elapsed: elapsed,
		Playing: m.Playing, CanSeek: m.CanSeek, Disabled: m.Disabled,
	}
}

func parseState(data []byte) (stateMsg, error) {
	var m stateMsg
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, err
	}
	if dec.More() {
		return m, errors.New("trailing data")
	}
	switch {
	case m.Type != "state":
		return m, fmt.Errorf("type %q", m.Type)
	case !m.Title.present:
		return m, errors.New("no title")
	case m.DurationMs < 0 || m.PositionMs < 0:
		return m, errors.New("negative time")
	case m.Art != nil && (m.Art.BrassyID == nil) == (m.Art.SpotifyURL == ""):
		return m, errors.New("art needs one of brassyId and spotifyUrl")
	}
	return m, nil
}

// setArt starts fetching the art of a new reference. Called with h.mu held.
func (h *Hub) setArt(ref *artRef) {
	u := h.artURL(ref)
	if u == h.artKey {
		return
	}
	h.artKey = u
	h.dropArt()
	if u == "" {
		h.native.SetArt(nil)
		return
	}
	if h.cached.key == u {
		h.native.SetArt(h.cached.img)
		return
	}
	h.native.SetArt(nil)
	gen := h.artGen
	ctx, cancel := context.WithCancel(context.Background())
	h.artStop = cancel
	go func() {
		defer cancel()
		img, err := h.fetch(ctx, u)
		if err != nil {
			log.Debug().Err(err).Str("url", u).Msg("now playing: artwork")
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if gen != h.artGen {
			return
		}
		h.cached.key, h.cached.img = u, img
		h.native.SetArt(img)
	}()
}

// dropArt makes the art fetch under way, if any, come to nothing. Called with h.mu held.
func (h *Hub) dropArt() {
	h.artGen++
	if h.artStop != nil {
		h.artStop()
		h.artStop = nil
	}
}

// artURL is the URL to fetch ref from, or "" when there is no art or its host isn't allowed.
func (h *Hub) artURL(ref *artRef) string {
	switch {
	case ref == nil:
		return ""
	case ref.BrassyID != nil:
		return h.artBase + "/art/" + strconv.FormatInt(*ref.BrassyID, 10) + "?size=600"
	}
	u, err := url.Parse(ref.SpotifyURL)
	if err != nil || !spotifyArt(u) {
		log.Debug().Str("url", ref.SpotifyURL).Msg("now playing: artwork host not allowed")
		return ""
	}
	return u.String()
}

// spotifyArt reports whether u is on one of Spotify's image hosts, over https.
func spotifyArt(u *url.URL) bool {
	return u.Scheme == "https" && u.User == nil && u.Port() == "" && spotifyArtHosts[u.Host]
}

func (h *Hub) fetch(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	resp, err := h.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}
	img, err := io.ReadAll(io.LimitReader(resp.Body, artMaxSize+1))
	if err != nil {
		return nil, err
	}
	if len(img) > artMaxSize {
		return nil, errors.New("image too large")
	}
	return img, nil
}
