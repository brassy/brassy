// Command slimprobe is a development tool for the Slimproto driver (milestone M6).
// It answers Squeezebox-protocol discovery on UDP 3483, accepts players on TCP 3483
// and logs everything they send, decoding the HELO introduction and STAT reports.
// It plays nothing: it only asks connected players for a status report now and then.
//
// The wire formats come from the public SlimProto protocol documentation and from
// traffic observed here; see docs/LICENSING.md for the clean-room rules.
package main

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/tallica/music-server/internal/netutil"
)

func main() {
	name := flag.String("name", "musicd", "server name sent in discovery replies")
	httpPort := flag.Int("http-port", 8080, "HTTP port sent in discovery replies")
	addr := flag.String("advertise", "", "IP address sent in discovery replies (default: auto)")
	play := flag.String("play", "", "comma-separated http:// URLs of FLAC files to play gaplessly on the first player that connects")
	httpLog := flag.Bool("http-log", false, "also listen on the HTTP port and log every request (answered with 404)")
	tcpLog := flag.String("tcp-log", "", "comma-separated TCP ports to listen on and log raw data from, such as 9000")
	cli := flag.Int("cli", 0, "TCP port to answer command-line requests on, such as 9090: serverstatus gets a minimal reply, other commands are echoed")
	flag.BoolVar(&prepare, "prepare", false, "send aude, strm q and strm f before playing")
	gain := flag.Float64("gain", 0.15, "linear gain sent with audg before playing (1 is full volume)")
	flag.Parse()
	if *play != "" {
		for _, u := range strings.Split(*play, ",") {
			t, err := parseTarget(u)
			if err != nil {
				log.Fatalf("-play %q: %v", u, err)
			}
			playlist = append(playlist, t)
		}
		playGain = *gain
	}
	log.SetFlags(log.Ltime | log.Lmicroseconds)

	ip, err := netutil.AdvertiseAddress(*addr)
	if err != nil {
		log.Fatalf("advertise address: %v", err)
	}
	log.Printf("slimprobe: %s on %s, HTTP port %d", *name, ip, *httpPort)
	go discovery(*name, ip, *httpPort)
	if *httpLog {
		go logHTTP(*httpPort)
	}
	if *cli != 0 {
		go answerCLI(*cli)
	}
	if *tcpLog != "" {
		for _, p := range strings.Split(*tcpLog, ",") {
			port, err := strconv.Atoi(strings.TrimSpace(p))
			if err != nil {
				log.Fatalf("-tcp-log %q: %v", p, err)
			}
			go logTCP(port)
		}
	}
	serve()
}

// discovery answers players looking for a server.
func discovery(name string, ip netip.Addr, httpPort int) {
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: 3483})
	if err != nil {
		log.Fatalf("listen udp 3483: %v", err)
	}
	uuid := make([]byte, 16)
	_, _ = rand.Read(uuid)
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFromUDP(buf)
		if err != nil {
			log.Printf("udp: %v", err)
			continue
		}
		pkt := append([]byte(nil), buf[:n]...)
		log.Printf("udp from %s: %d bytes %q\n%s", from, n, printable(pkt), hex.Dump(pkt))
		var reply []byte
		switch {
		case n > 0 && pkt[0] == 'e':
			reply = tlvReply(pkt[1:], map[string]string{
				"NAME": name,
				"IPAD": ip.String(),
				"JSON": fmt.Sprint(httpPort),
				"VERS": "8.0.0",
				"UUID": hex.EncodeToString(uuid),
			})
		case n > 0 && pkt[0] == 'd':
			// Older discovery: 'D' and the server name, padded to 17 bytes.
			reply = append([]byte{'D'}, []byte(fmt.Sprintf("%-17.17s", name))...)
		default:
			log.Printf("udp: unknown packet, not answered")
			continue
		}
		if _, err := conn.WriteToUDP(reply, from); err != nil {
			log.Printf("udp reply: %v", err)
			continue
		}
		log.Printf("udp reply to %s: %q", from, printable(reply))
	}
}

// tlvReply answers the tags a player asked for, or all of them if it asked for none.
// Requests and replies are a list of 4-byte tag, 1-byte length, value; a request
// with length 0 asks for that value.
func tlvReply(req []byte, values map[string]string) []byte {
	out := []byte{'E'}
	// A WiiM sends a bare "e": answer with everything we know.
	if len(req) == 0 {
		for _, tag := range []string{"NAME", "IPAD", "JSON", "VERS", "UUID"} {
			req = append(req, tag...)
			req = append(req, 0)
		}
	}
	for len(req) >= 5 {
		tag, n := string(req[:4]), int(req[4])
		if len(req) < 5+n {
			break
		}
		req = req[5+n:]
		v, ok := values[tag]
		if !ok {
			log.Printf("udp: asked for unknown tag %q", tag)
			continue
		}
		out = append(out, tag...)
		out = append(out, byte(len(v)))
		out = append(out, v...)
	}
	return out
}

func serve() {
	ln, err := net.Listen("tcp4", ":3483")
	if err != nil {
		log.Fatalf("listen tcp 3483: %v", err)
	}
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Printf("accept: %v", err)
			continue
		}
		go handle(c)
	}
}

// A playback test: tracks to play gaplessly, and the gain to set first.
var (
	playlist []target
	playGain float64
	prepare  bool
	// The test runs on each new connection until one of them has started a track.
	testMu  sync.Mutex
	started bool
)

type target struct {
	ip   netip.Addr
	port uint16
	path string
}

func parseTarget(raw string) (target, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "http" {
		return target{}, fmt.Errorf("want an http:// URL")
	}
	ap, err := netip.ParseAddrPort(u.Host)
	if err != nil {
		return target{}, fmt.Errorf("want an IP address and port: %w", err)
	}
	return target{ip: ap.Addr(), port: ap.Port(), path: u.RequestURI()}, nil
}

// conn is a player connection; sends may come from several goroutines.
type conn struct {
	net.Conn
	mu sync.Mutex
}

func (c *conn) send(op string, data []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	log.Printf("tcp %s: send %s %q", c.RemoteAddr(), op, printable(data))
	return send(c.Conn, op, data)
}

// handle logs a player's messages and asks it for status every few seconds.
func handle(nc net.Conn) {
	c := &conn{Conn: nc}
	defer c.Close()
	peer := c.RemoteAddr()
	log.Printf("tcp: player connected from %s", peer)
	stop := make(chan struct{})
	defer close(stop)
	var test *playTest
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				if err := send(c.Conn, "strm", strmStatus()); err != nil {
					return
				}
			}
		}
	}()
	r := bufio.NewReader(c)
	for {
		var head [8]byte
		if _, err := io.ReadFull(r, head[:]); err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("tcp %s: %v", peer, err)
			}
			log.Printf("tcp: player %s disconnected", peer)
			return
		}
		op, n := string(head[:4]), binary.BigEndian.Uint32(head[4:])
		if n > 1<<20 {
			log.Printf("tcp %s: frame %q of %d bytes is too large; closing", peer, op, n)
			return
		}
		data := make([]byte, n)
		if _, err := io.ReadFull(r, data); err != nil {
			log.Printf("tcp %s: %v", peer, err)
			return
		}
		switch op {
		case "HELO":
			logHELO(peer, data)
			testMu.Lock()
			if len(playlist) > 0 && !started {
				test = &playTest{c: c, start: time.Now(), began: make(chan struct{})}
				go test.begin(stop)
			}
			testMu.Unlock()
		case "STAT":
			logSTAT(peer, data)
			if test != nil && len(data) >= 4 {
				test.event(string(data[:4]))
			}
		default:
			log.Printf("tcp %s: %s, %d bytes %q\n%s", peer, op, n, printable(data), hex.Dump(data))
		}
	}
}

// send writes a server frame: 2-byte length (of opcode and data), opcode, data.
func send(c net.Conn, op string, data []byte) error {
	frame := make([]byte, 2, 6+len(data))
	binary.BigEndian.PutUint16(frame, uint16(4+len(data)))
	frame = append(frame, op...)
	frame = append(frame, data...)
	_ = c.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.Write(frame)
	return err
}

// strmStatus is a strm 't' (status request) with the current time as the timestamp
// the player echoes back.
func strmStatus() []byte {
	h := make([]byte, 24)
	h[0] = 't'                                                           // command
	h[1] = '0'                                                           // autostart
	copy(h[2:7], "m????")                                                // format, sample size, rate, channels, endianness
	binary.BigEndian.PutUint32(h[14:18], uint32(time.Now().UnixMilli())) // replay_gain field carries the timestamp
	return h
}

func logHELO(peer net.Addr, d []byte) {
	if len(d) < 10 {
		log.Printf("tcp %s: HELO too short (%d bytes) %x", peer, len(d), d)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "HELO, %d bytes: device id %d, revision %d, MAC %s", len(d), d[0], d[1], net.HardwareAddr(d[2:8]))
	rest := d[10:]
	if len(d) >= 36 {
		fmt.Fprintf(&b, ", uuid %x, wlan channels %#04x, bytes received %d, language %q",
			d[8:24], binary.BigEndian.Uint16(d[24:26]), binary.BigEndian.Uint64(d[26:34]), d[34:36])
		rest = d[36:]
	}
	if len(rest) > 0 {
		fmt.Fprintf(&b, "\n  capabilities: %s", rest)
	}
	log.Printf("tcp %s: %s\n%s", peer, b.String(), hex.Dump(d))
}

func logSTAT(peer net.Addr, d []byte) {
	if len(d) < 4 {
		log.Printf("tcp %s: STAT too short %x", peer, d)
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "STAT %s, %d bytes", d[:4], len(d))
	// Fields after the event code, as documented: crlf u8, mas init u8, mas mode u8,
	// stream buffer size u32, fullness u32, bytes received u64, signal u16, jiffies u32,
	// output buffer size u32, fullness u32, elapsed s u32, voltage u16, elapsed ms u32,
	// server timestamp u32, error code u16.
	if len(d) >= 53 {
		be := binary.BigEndian
		fmt.Fprintf(&b, ": buffer %d/%d, received %d, signal %d, jiffies %d, output %d/%d, elapsed %d s / %d ms, timestamp %d, error %d",
			be.Uint32(d[11:15]), be.Uint32(d[7:11]), be.Uint64(d[15:23]), be.Uint16(d[23:25]), be.Uint32(d[25:29]),
			be.Uint32(d[33:37]), be.Uint32(d[29:33]), be.Uint32(d[37:41]), be.Uint32(d[43:47]), be.Uint32(d[47:51]),
			be.Uint16(d[51:53]))
	} else {
		fmt.Fprintf(&b, " (shorter than documented)\n%s", hex.Dump(d))
	}
	log.Printf("tcp %s: %s", peer, b.String())
}

// printable shows a packet with non-printing bytes as dots.
func printable(p []byte) string {
	return string(bytes.Map(func(r rune) rune {
		if r < 128 && unicode.IsPrint(r) {
			return r
		}
		return '.'
	}, p))
}

// playTest plays the playlist gaplessly: the next track is sent when the player says
// its decoder is ready (STMd). Counting from the first track's start, it raises the
// gain from 10 s to 20 s, pauses for 3 s at 25 s, and stops when the last track has
// played out (STMu) or after two minutes.
type playTest struct {
	c       *conn
	start   time.Time
	mu      sync.Mutex
	next    int // index of the next track to send
	started int // tracks that have started (STMs)
	done    bool
	began   chan struct{} // closed when the first track starts
	at      time.Time     // when the first track started
}

// playing waits for the first track to start and returns when it did.
func (t *playTest) playing() time.Time {
	<-t.began
	return t.at
}

func (t *playTest) since() string { return time.Since(t.start).Round(time.Millisecond).String() }

func (t *playTest) begin(stop <-chan struct{}) {
	// With -prepare, switch the outputs on (S/PDIF and DAC) and stop and flush
	// the player before playing.
	if prepare {
		_ = t.c.send("aude", []byte{1, 1})
		// Clear whatever the player was doing before this connection.
		_ = t.c.send("strm", strmCommand('q', 0))
		_ = t.c.send("strm", strmCommand('f', 0))
		time.Sleep(500 * time.Millisecond)
	}
	_ = t.c.send("audg", audg(playGain))
	t.sendNext()
	// A WiiM can ignore strm s until its firmware has switched to Squeezelite:
	// send the first track again every 15 s until it starts.
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-t.began:
				return
			case <-time.After(15 * time.Second):
			}
			t.mu.Lock()
			t.next = 0
			t.mu.Unlock()
			log.Printf("test %s: not started yet; sending track 1 again", t.since())
			t.sendNext()
		}
	}()
	// The schedule: louder from 10 s to 20 s (to hear whether the player applies
	// audg), then a 3 s pause at 25 s.
	go func() {
		steps := []struct {
			at  time.Duration
			msg string
			fn  func()
		}{
			{10 * time.Second, "gain up", func() { _ = t.c.send("audg", audg(min(1, playGain*10/3))) }},
			{20 * time.Second, "gain back down", func() { _ = t.c.send("audg", audg(playGain)) }},
			{25 * time.Second, "pausing", func() { _ = t.c.send("strm", strmCommand('p', 0)) }},
			{28 * time.Second, "resuming", func() { _ = t.c.send("strm", strmCommand('u', 0)) }},
		}
		for _, st := range steps {
			select {
			case <-stop:
				return
			case <-time.After(time.Until(t.playing().Add(st.at))):
			}
			log.Printf("test %s: %s", t.since(), st.msg)
			st.fn()
		}
	}()
	go func() {
		select {
		case <-stop:
		case <-time.After(2 * time.Minute):
			log.Printf("test %s: safety stop", t.since())
			t.stop()
		}
	}()
}

func (t *playTest) sendNext() {
	t.mu.Lock()
	if t.next >= len(playlist) || t.done {
		t.mu.Unlock()
		return
	}
	tr := playlist[t.next]
	t.next++
	n := t.next
	t.mu.Unlock()
	log.Printf("test %s: sending track %d (%s)", t.since(), n, tr.path)
	_ = t.c.send("strm", strmStart(tr))
}

func (t *playTest) stop() {
	t.mu.Lock()
	if t.done {
		t.mu.Unlock()
		return
	}
	t.done = true
	t.mu.Unlock()
	_ = t.c.send("strm", strmCommand('q', 0))
	log.Printf("test %s: stopped", t.since())
}

func (t *playTest) event(code string) {
	switch code {
	case "STMt":
		return
	case "STMs":
		t.mu.Lock()
		t.started++
		n := t.started
		t.mu.Unlock()
		log.Printf("test %s: track %d started", t.since(), n)
		if n == 1 {
			t.at = time.Now()
			close(t.began)
			testMu.Lock()
			started = true
			testMu.Unlock()
		}
	case "STMd":
		log.Printf("test %s: decoder ready for the next track", t.since())
		t.sendNext()
	case "STMu":
		log.Printf("test %s: output underrun (end of playback)", t.since())
		t.stop()
	default:
		log.Printf("test %s: event %s", t.since(), code)
	}
}

// strmCommand is a strm with only a command letter, and a value in the replay_gain
// field (a timestamp or interval for some commands).
func strmCommand(cmd byte, value uint32) []byte {
	h := make([]byte, 24)
	h[0] = cmd
	h[1] = '0'
	copy(h[2:7], "f????")
	binary.BigEndian.PutUint32(h[14:18], value)
	return h
}

// strmStart asks the player to fetch a FLAC file over HTTP and start playing it.
func strmStart(t target) []byte {
	h := strmCommand('s', 0)
	h[1] = '1'  // autostart
	h[7] = 255  // input buffer threshold, KB
	h[8] = '0'  // S/PDIF auto
	h[10] = '0' // no transition
	binary.BigEndian.PutUint16(h[18:20], t.port)
	ip := t.ip.As4()
	copy(h[20:24], ip[:])
	req := fmt.Sprintf("GET %s HTTP/1.0\r\n\r\n", t.path)
	return append(h, req...)
}

// audg sets the volume: old-style 0-128 values, digital volume control on, full
// preamp, and the new-style 16.16 fixed-point gain for both channels.
func audg(gain float64) []byte {
	b := make([]byte, 18)
	old := uint32(gain * 128)
	fixed := uint32(gain * 65536)
	binary.BigEndian.PutUint32(b[0:4], old)
	binary.BigEndian.PutUint32(b[4:8], old)
	b[8] = 1
	b[9] = 255
	binary.BigEndian.PutUint32(b[10:14], fixed)
	binary.BigEndian.PutUint32(b[14:18], fixed)
	return b
}

// logHTTP logs requests to the HTTP port advertised in discovery, to see whether
// players use the server's HTTP API.
func logHTTP(port int) {
	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", port),
		ReadHeaderTimeout: 10 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
			log.Printf("http from %s: %s %s %q\n  headers: %v", r.RemoteAddr, r.Method, r.URL, body, r.Header)
			if r.URL.Path == "/jsonrpc.js" {
				answerJSONRPC(w, r, body)
				return
			}
			http.NotFound(w, r)
		}),
	}
	log.Printf("http: logging requests on %s", srv.Addr)
	if err := srv.ListenAndServe(); err != nil {
		log.Printf("http: %v", err)
	}
}

// logTCP logs connections and raw data on a TCP port, to see whether players use
// another server interface, such as a command line on 9090. Nothing is answered.
func logTCP(port int) {
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if err != nil {
		log.Printf("tcp %d: %v", port, err)
		return
	}
	log.Printf("tcp: logging data on :%d", port)
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Printf("tcp %d: %v", port, err)
			return
		}
		go func() {
			defer c.Close()
			log.Printf("tcp %d: connection from %s", port, c.RemoteAddr())
			buf := make([]byte, 4096)
			for {
				n, err := c.Read(buf)
				if n > 0 {
					log.Printf("tcp %d from %s: %q", port, c.RemoteAddr(), buf[:n])
				}
				if err != nil {
					log.Printf("tcp %d: %s closed: %v", port, c.RemoteAddr(), err)
					return
				}
			}
		}()
	}
}

// answerCLI accepts line-based command-line connections and logs every request.
// A request is answered by echoing it, with a few results added for
// serverstatus, to see what players ask next.
func answerCLI(port int) {
	ln, err := net.Listen("tcp4", fmt.Sprintf(":%d", port))
	if err != nil {
		log.Printf("cli %d: %v", port, err)
		return
	}
	log.Printf("cli: answering on :%d", port)
	for {
		c, err := ln.Accept()
		if err != nil {
			log.Printf("cli %d: %v", port, err)
			return
		}
		go func() {
			defer c.Close()
			log.Printf("cli: connection from %s", c.RemoteAddr())
			sc := bufio.NewScanner(c)
			for sc.Scan() {
				line := strings.TrimRight(sc.Text(), "\r")
				log.Printf("cli from %s: %q", c.RemoteAddr(), line)
				reply := line
				if f := strings.Fields(line); len(f) > 0 && f[0] == "serverstatus" {
					reply += " version%3A9.0.0 uuid%3A00000000-0000-0000-0000-000000000000 player%20count%3A0"
				}
				log.Printf("cli to %s: %q", c.RemoteAddr(), reply)
				if _, err := io.WriteString(c, reply+"\n"); err != nil {
					return
				}
			}
			log.Printf("cli: %s closed: %v", c.RemoteAddr(), sc.Err())
		}()
	}
}

// answerJSONRPC answers slim.request calls: status gets a synthetic playing
// track, volume queries get 63, and other commands an empty result.
func answerJSONRPC(w http.ResponseWriter, r *http.Request, body []byte) {
	var req struct {
		ID     any    `json:"id"`
		Method string `json:"method"`
		Params []any  `json:"params"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var cmd []string
	if len(req.Params) == 2 {
		if a, ok := req.Params[1].([]any); ok {
			for _, v := range a {
				cmd = append(cmd, fmt.Sprint(v))
			}
		}
	}
	result := map[string]any{}
	switch {
	case len(cmd) >= 3 && cmd[0] == "mixer" && cmd[1] == "volume" && cmd[2] == "?":
		result["_volume"] = "63"
	case len(cmd) >= 1 && cmd[0] == "status":
		result = map[string]any{
			"mode": "play", "time": 10.5, "duration": 240.0, "power": 1, "mixer volume": 63,
			"playlist_cur_index": "0", "playlist_tracks": 1, "player_connected": 1,
			"current_title": "Probe Title",
			"remoteMeta": map[string]any{"title": "Probe Title", "artist": "Probe Artist", "album": "Probe Album",
				"artwork_url": "/music/287/cover.jpg", "coverid": "287", "duration": 240.0},
			"playlist_loop": []any{map[string]any{"playlist index": 0, "id": 287, "title": "Probe Title",
				"artist": "Probe Artist", "album": "Probe Album", "coverid": "287",
				"artwork_url": "/music/287/cover.jpg", "duration": 240.0}},
		}
	}
	resp := map[string]any{"id": req.ID, "method": req.Method, "params": req.Params, "result": result}
	b, _ := json.Marshal(resp)
	log.Printf("http to %s: %s", r.RemoteAddr, b)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}
