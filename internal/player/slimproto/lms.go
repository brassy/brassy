package slimproto

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/brassy/brassy/internal/playback"
)

// A WiiM's Squeezelite player only registers once the server answers serverstatus
// on the command line (TCP 9090), and then asks for what it plays over JSON-RPC
// on the HTTP port sent in discovery replies, where its app also sends the
// transport buttons. This file answers the commands it uses, from the driver's
// state and the player's session; see docs/PROTOCOLS.md.

// CLIPort is the TCP port of the line-based command line.
const CLIPort = 9090

// lmsVersion is the server version reported to players and controllers, which
// may check it.
const lmsVersion = "9.0.0"

// serveCLI answers command-line connections until ctx is cancelled.
func (s *Server) serveCLI(ctx context.Context, ln net.Listener) {
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() == nil && !errors.Is(err, net.ErrClosed) {
				s.log.Warn().Err(err).Msg("command line: accept")
			}
			return
		}
		if !s.allowed(c.RemoteAddr()) {
			s.log.Debug().Str("remote", c.RemoteAddr().String()).Msg("command line: not on the local network; closing")
			_ = c.Close()
			continue
		}
		go s.cliConn(ctx, c)
	}
}

// cliConn runs one command-line connection: a request per line, each answered
// with the request echoed and its results appended as key:value terms.
func (s *Server) cliConn(ctx context.Context, c net.Conn) {
	defer c.Close()
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	sc := bufio.NewScanner(c)
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		var args []string
		for f := range strings.FieldsSeq(line) {
			a, err := url.PathUnescape(f)
			if err != nil {
				a = f
			}
			args = append(args, a)
		}
		if len(args) == 0 {
			continue
		}
		if args[0] == "exit" {
			return
		}
		player := ""
		if _, err := net.ParseMAC(args[0]); err == nil {
			player, args = args[0], args[1:]
		}
		s.log.Debug().Str("remote", c.RemoteAddr().String()).Str("player", player).Strs("command", args).
			Msg("command line request")
		cctx, cancel := context.WithTimeout(ctx, commandTimeout)
		reply := line + cliTerms(s.command(cctx, player, args))
		cancel()
		_ = c.SetWriteDeadline(time.Now().Add(writeTimeout))
		if _, err := io.WriteString(c, reply+"\n"); err != nil {
			return
		}
	}
}

// cliTerms formats results as escaped key:value terms, in key order. Lists of
// items are left out; no command-line client seen asks for them.
func cliTerms(result map[string]any) string {
	keys := make([]string, 0, len(result))
	for k, v := range result {
		if _, list := v.([]map[string]any); !list {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteByte(' ')
		b.WriteString(cliEscape(fmt.Sprintf("%s:%v", strings.TrimPrefix(k, "_"), result[k])))
	}
	return b.String()
}

// cliEscape percent-encodes everything but unreserved characters, so spaces and
// colons inside a term cannot split it.
func cliEscape(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || strings.IndexByte("-_.~", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// JSONRPC answers slim.request calls on /jsonrpc.js. A WiiM sends them as GET
// requests with a body.
func (s *Server) JSONRPC() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any               `json:"id"`
			Method string            `json:"method"`
			Params []json.RawMessage `json:"params"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&req); err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var player string
		var args []any
		if len(req.Params) != 2 || req.Method != "slim.request" ||
			json.Unmarshal(req.Params[0], &player) != nil || json.Unmarshal(req.Params[1], &args) != nil {
			http.Error(w, "expected slim.request with a player and a command", http.StatusBadRequest)
			return
		}
		cmd := make([]string, len(args))
		for i, a := range args {
			cmd[i] = fmt.Sprint(a)
		}
		s.log.Trace().Str("player", player).Strs("command", cmd).Msg("JSON-RPC request")
		ctx, cancel := context.WithTimeout(r.Context(), commandTimeout)
		defer cancel()
		res := s.command(ctx, player, cmd)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": req.ID, "method": req.Method, "params": req.Params, "result": res,
		})
	})
}

// commandTimeout bounds how long a command waits for the player's session.
const commandTimeout = 5 * time.Second

// command runs a request for player (a MAC address, or empty for the server) and
// returns its results. Queries are answered from the driver and the session;
// transport and volume commands go to the session. stop and power 1 are ignored:
// a WiiM sends them when it is pointed at the server.
func (s *Server) command(ctx context.Context, player string, cmd []string) map[string]any {
	res := map[string]any{}
	if len(cmd) == 0 {
		return res
	}
	if cmd[0] == "serverstatus" {
		s.mu.Lock()
		n := len(s.players)
		s.mu.Unlock()
		res["version"], res["uuid"], res["player count"] = lmsVersion, s.uuid, n
		return res
	}
	p := s.player(player)
	if p == nil {
		return res
	}
	st, item := p.nowPlaying()
	var sess *playback.Session
	var snap *playback.Snapshot
	if s.o.Session != nil {
		if ss, err := s.o.Session(p.id); err == nil {
			sess = ss
			sn := ss.Snapshot()
			snap = &sn
		}
	}
	query := len(cmd) >= 2 && cmd[len(cmd)-1] == "?"
	switch {
	case cmd[0] == "status":
		return statusResult(p, st, item, snap, cmd[1:])
	case cmd[0] == "time" && query:
		res["_time"] = st.Position.Seconds()
	case cmd[0] == "mixer" && len(cmd) == 3 && cmd[1] == "volume" && query:
		res["_volume"] = lmsVolume(st)
	case cmd[0] == "power" && query:
		res["_power"] = 1
	case cmd[0] == "mode" && query:
		res["_mode"] = lmsMode(st.State)
	case cmd[0] == "playlist" && len(cmd) == 3 && cmd[1] == "repeat" && query:
		res["_repeat"] = lmsRepeat(snap)
	case cmd[0] == "playlist" && len(cmd) == 3 && cmd[1] == "shuffle" && query:
		res["_shuffle"] = lmsShuffle(snap)
	case sess == nil || query:
		s.log.Debug().Str("device", p.id).Strs("command", cmd).Msg("ignored player command")
	default:
		handled, err := control(ctx, sess, st, cmd)
		switch {
		case !handled:
			s.log.Debug().Str("device", p.id).Strs("command", cmd).Msg("ignored player command")
		case err != nil:
			s.log.Debug().Str("device", p.id).Strs("command", cmd).Err(err).Msg("player command failed")
		default:
			s.log.Debug().Str("device", p.id).Strs("command", cmd).Msg("player command")
		}
	}
	return res
}

// transport is the part of a playback session that the player's app drives.
type transport interface {
	Play(ctx context.Context, index *int) error
	Pause(ctx context.Context) error
	Next(ctx context.Context) error
	Previous(ctx context.Context) error
	Seek(ctx context.Context, pos time.Duration) error
	SetMode(ctx context.Context, shuffle *bool, repeat *string) error
	SetVolume(ctx context.Context, pct int) error
	SetMute(ctx context.Context, on bool) error
}

// control runs a transport command on the player's session, and reports whether
// it is one.
//
//nolint:gocognit,funlen // a dispatch with one branch per command or object kind; split up it reads worse
func control(ctx context.Context, sess transport, st playback.PlayerStatus, cmd []string) (bool, error) {
	arg := func(i int) string {
		if i < len(cmd) {
			return cmd[i]
		}
		return ""
	}
	switch {
	case cmd[0] == "button":
		switch arg(1) {
		case "fwd", "jump_fwd":
			return true, sess.Next(ctx)
		case "rew", "jump_rew":
			return true, sess.Previous(ctx)
		}
	case cmd[0] == "play":
		return true, sess.Play(ctx, nil)
	case cmd[0] == "power" && arg(1) == "0":
		// Switching the player off pauses what it plays; Brassy has no off state.
		if st.State == playback.StatePlaying || st.State == playback.StateLoading {
			return true, sess.Pause(ctx)
		}
	case cmd[0] == "pause":
		pause := st.State == playback.StatePlaying || st.State == playback.StateLoading
		switch arg(1) {
		case "1":
			pause = true
		case "0":
			pause = false
		}
		if pause {
			return true, sess.Pause(ctx)
		}
		return true, sess.Play(ctx, nil)
	case cmd[0] == "time" && arg(1) != "":
		v, err := strconv.ParseFloat(arg(1), 64)
		if err != nil {
			return true, err
		}
		pos := time.Duration(v * float64(time.Second))
		if a := arg(1); a[0] == '+' || a[0] == '-' {
			pos += st.Position
		}
		return true, sess.Seek(ctx, max(pos, 0))
	case cmd[0] == "playlist" && arg(1) == "index" && arg(2) != "":
		switch a := arg(2); a {
		case "+1":
			return true, sess.Next(ctx)
		case "-1":
			return true, sess.Previous(ctx)
		default:
			i, err := strconv.Atoi(a)
			if err != nil {
				return true, err
			}
			return true, sess.Play(ctx, &i)
		}
	case cmd[0] == "playlist" && arg(1) == "repeat" && arg(2) != "":
		repeat := map[string]string{"0": playback.RepeatOff, "1": playback.RepeatOne, "2": playback.RepeatAll}[arg(2)]
		if repeat == "" {
			return true, fmt.Errorf("repeat %q", arg(2))
		}
		return true, sess.SetMode(ctx, nil, &repeat)
	case cmd[0] == "mixer" && arg(1) == "volume" && arg(2) != "":
		v, err := strconv.Atoi(arg(2))
		if err != nil {
			return true, err
		}
		if a := arg(2); a[0] == '+' || a[0] == '-' {
			v += st.Volume
		}
		return true, sess.SetVolume(ctx, max(0, min(v, 100)))
	case cmd[0] == "mixer" && arg(1) == "muting":
		on := !st.Muted
		switch arg(2) {
		case "1":
			on = true
		case "0":
			on = false
		}
		return true, sess.SetMute(ctx, on)
	case cmd[0] == "playlist" && arg(1) == "shuffle" && arg(2) != "":
		on := arg(2) != "0"
		return true, sess.SetMode(ctx, &on, nil)
	}
	return false, nil
}

// lmsRepeat is the session's repeat mode as players expect it: 0 off, 1 the
// track, 2 the playlist.
func lmsRepeat(snap *playback.Snapshot) int {
	if snap == nil {
		return 0
	}
	switch snap.Repeat {
	case playback.RepeatOne:
		return 1
	case playback.RepeatAll:
		return 2
	}
	return 0
}

func lmsShuffle(snap *playback.Snapshot) int {
	if snap != nil && snap.Shuffle {
		return 1
	}
	return 0
}

// player returns the connected player with this MAC address.
func (s *Server) player(mac string) *Player {
	hw, err := net.ParseMAC(mac)
	if err != nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.players[hw.String()]
}

// statusResult answers status [start count] [tags:...]: the player's state, the
// session's modes and queue size, and the track the player plays as the only
// playlist entry, at the session's index. Every known field is sent, whatever
// the tags ask for.
func statusResult(p *Player, st playback.PlayerStatus, item *playback.StreamItem, snap *playback.Snapshot,
	args []string,
) map[string]any {
	res := map[string]any{
		"player_name": p.name, "player_connected": 1, "player_ip": p.addr.String(), "power": 1,
		"mode": lmsMode(st.State), "mixer volume": lmsVolume(st), "can_seek": 1, "rate": 1,
		"playlist repeat": lmsRepeat(snap), "playlist shuffle": lmsShuffle(snap), "playlist mode": "off",
		"playlist_tracks": 0,
	}
	if item == nil {
		return res
	}
	index, tracks := 0, 1
	if snap != nil && snap.Index >= 0 && snap.QueueLength > snap.Index {
		index, tracks = snap.Index, snap.QueueLength
	}
	res["time"] = st.Position.Seconds()
	res["duration"] = item.Duration.Seconds()
	res["playlist_cur_index"] = strconv.Itoa(index)
	res["playlist_tracks"] = tracks
	// The list starts at the current track ("-") or at an index; only the current
	// one is listed.
	if len(args) >= 2 && !strings.Contains(args[0], ":") && !strings.Contains(args[1], ":") {
		start, count := args[0], args[1]
		if n, err := strconv.Atoi(count); err == nil && n <= 0 {
			return res
		}
		if start != "-" && start != strconv.Itoa(index) {
			return res
		}
	}
	m := item.Meta
	t := map[string]any{
		"playlist index": index, "id": item.TrackID, "title": m.Title, "artist": m.Artist,
		"album": m.Album, "duration": item.Duration.Seconds(),
	}
	if m.AlbumArtist != "" {
		t["albumartist"] = m.AlbumArtist
	}
	if m.AlbumID != 0 {
		t["album_id"] = m.AlbumID
	}
	if m.TrackNo != 0 {
		t["tracknum"] = m.TrackNo
	}
	if m.Year != 0 {
		t["year"] = m.Year
	}
	if m.Genre != "" {
		t["genre"] = m.Genre
	}
	if m.SampleRate != 0 {
		t["samplerate"] = strconv.Itoa(m.SampleRate)
	}
	if m.BitDepth != 0 {
		t["samplesize"] = m.BitDepth
	}
	if m.Bitrate != 0 {
		t["bitrate"] = strconv.Itoa(m.Bitrate/1000) + "kbps"
	}
	if m.ArtworkID != 0 {
		// A path on this server's HTTP port; the WiiM Home app fetches it itself.
		t["coverid"] = CoverID(m.ArtworkID, m.ArtworkVer)
		t["artwork_url"] = CoverPath(m.ArtworkID, m.ArtworkVer)
	}
	res["playlist_loop"] = []map[string]any{t}
	return res
}

// CoverID names an image for a player that caches covers by id. The version
// makes it change with the bytes, since artwork ids can be reused.
func CoverID(id int64, version string) string {
	if version == "" {
		return strconv.FormatInt(id, 10)
	}
	return strconv.FormatInt(id, 10) + "-" + version
}

// ParseCoverID returns the artwork id in a CoverID.
func ParseCoverID(s string) (int64, bool) {
	n, _, _ := strings.Cut(s, "-")
	id, err := strconv.ParseInt(n, 10, 64)
	return id, err == nil && id > 0
}

// CoverPath is where a player's controller fetches artwork id; Brassy serves it
// at /music/{coverid}/{file}.
func CoverPath(id int64, version string) string {
	return "/music/" + CoverID(id, version) + "/cover.jpg"
}

// CoverSize returns the size a cover file name asks for, such as 300 for
// cover_300x300.jpg, or 0 for the full image.
func CoverSize(file string) int {
	name, _, _ := strings.Cut(file, ".")
	dims, ok := strings.CutPrefix(name, "cover_")
	if !ok {
		return 0
	}
	w, h, _ := strings.Cut(dims, "x")
	a, _ := strconv.Atoi(w)
	b, _ := strconv.Atoi(strings.TrimRightFunc(h, func(r rune) bool { return r < '0' || r > '9' }))
	return max(a, b, 0)
}

func lmsMode(s playback.State) string {
	switch s {
	case playback.StatePlaying, playback.StateLoading:
		return "play"
	case playback.StatePaused:
		return "pause"
	default:
		return "stop"
	}
}

// lmsVolume is the volume as players report it: negative while muted.
func lmsVolume(st playback.PlayerStatus) int {
	if st.Muted {
		return -st.Volume
	}
	return st.Volume
}
