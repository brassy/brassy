package slimproto

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/playback"
	"github.com/brassy/brassy/internal/store"
)

func TestLMSInterface(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	reg := playback.NewRegistry(db, nil, zerolog.Nop())
	online := make(chan playback.Player, 1)
	reg.OnChange(func(_ string, p playback.Player) {
		if p != nil {
			online <- p
		}
	})
	srv := New(Options{Log: zerolog.Nop(), Registry: reg, ListenAddr: "127.0.0.1:0", Version: "test"})
	go func() { _ = srv.Run(ctx) }()
	for srv.Addr() == nil || srv.CLIAddr() == nil {
		time.Sleep(10 * time.Millisecond)
	}
	rpc := httptest.NewServer(srv.JSONRPC())
	defer rpc.Close()
	const mac = "02:00:00:00:00:07"
	call := func(cmd ...any) map[string]any {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"id": 1, "method": "slim.request", "params": []any{mac, cmd}})
		// A WiiM sends its requests as GET with a body.
		req, _ := http.NewRequest(http.MethodGet, rpc.URL, strings.NewReader(string(body)))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct {
			ID     int            `json:"id"`
			Result map[string]any `json:"result"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.ID != 1 {
			t.Fatalf("%v: %v %+v", cmd, err, out)
		}
		return out.Result
	}

	// An unknown player gets empty results.
	if r := call("status", "0", "1"); len(r) != 0 {
		t.Errorf("unknown player: %v", r)
	}

	hw, _ := net.ParseMAC(mac)
	f := dialFake(t, srv.Addr(), hw)
	f.expect("audg", 0)
	p := <-online

	// The command line: serverstatus is answered, other requests echoed.
	c, err := net.Dial("tcp", srv.CLIAddr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	r := bufio.NewReader(c)
	_, _ = c.Write([]byte("serverstatus\r\n" + mac + " mode ?\n"))
	line, _ := r.ReadString('\n')
	if !strings.HasPrefix(line, "serverstatus ") || !strings.Contains(line, " player%20count%3A1") ||
		!strings.Contains(line, " version%3A9.0.0") {
		t.Errorf("serverstatus: %q", line)
	}
	if line, _ := r.ReadString('\n'); line != mac+" mode ? mode%3Astop\n" {
		t.Errorf("mode: %q", line)
	}

	if r := call("status", "0", "1", "tags:acdeIlKsT"); r["mode"] != "stop" || r["playlist_loop"] != nil {
		t.Errorf("idle status: %v", r)
	}

	item := playback.StreamItem{
		TrackID: 42, URL: "http://192.168.1.10:8080/stream/42?s=tok", MIME: "audio/flac",
		Duration: 200 * time.Second, Meta: playback.TrackMeta{
			Title: "Song", Artist: "Artist", Album: "Album",
			ArtworkID: 7, SampleRate: 44100, BitDepth: 16,
		},
	}
	if err := p.Load(ctx, item, true); err != nil {
		t.Fatal(err)
	}
	f.expect("strm", cmdStop)
	f.expect("strm", cmdStart)
	f.event("STMs", 0)
	f.event("STMt", 12500)
	waitStatus(t, p.Status(), "playing at 12.5 s", func(s playback.PlayerStatus) bool {
		return s.State == playback.StatePlaying && s.Position == 12500*time.Millisecond
	})

	st := call("status", "0", "1", "tags:acdeIlKsT")
	loop, _ := st["playlist_loop"].([]any)
	if st["mode"] != "play" || st["time"] != 12.5 || st["duration"] != 200.0 || len(loop) != 1 {
		t.Fatalf("status: %v", st)
	}
	tr := loop[0].(map[string]any)
	if tr["title"] != "Song" || tr["artist"] != "Artist" || tr["album"] != "Album" || tr["coverid"] != "7" ||
		tr["artwork_url"] != "/music/7/cover.jpg" || tr["samplerate"] != "44100" || tr["id"] != 42.0 {
		t.Errorf("track: %v", tr)
	}
	if r := call("time", "?"); r["_time"] != 12.5 {
		t.Errorf("time: %v", r)
	}
	if r := call("mixer", "volume", "?"); r["_volume"] != 100.0 {
		t.Errorf("volume: %v", r)
	}

	// stop is ignored: a WiiM sends it when it is pointed at the server.
	call("stop")
	if r := call("mode", "?"); r["_mode"] != "play" {
		t.Errorf("after stop: %v", r)
	}
}

// fakeTransport records the session calls control makes.
type fakeTransport struct{ calls []string }

func (f *fakeTransport) Play(_ context.Context, i *int) error {
	if i != nil {
		f.calls = append(f.calls, fmt.Sprintf("play %d", *i))
	} else {
		f.calls = append(f.calls, "play")
	}
	return nil
}

func (f *fakeTransport) Pause(context.Context) error { f.calls = append(f.calls, "pause"); return nil }

func (f *fakeTransport) Next(context.Context) error { f.calls = append(f.calls, "next"); return nil }

func (f *fakeTransport) Previous(context.Context) error {
	f.calls = append(f.calls, "previous")
	return nil
}

func (f *fakeTransport) Seek(_ context.Context, pos time.Duration) error {
	f.calls = append(f.calls, "seek "+pos.String())
	return nil
}

func (f *fakeTransport) SetVolume(_ context.Context, v int) error {
	f.calls = append(f.calls, fmt.Sprintf("volume %d", v))
	return nil
}

func (f *fakeTransport) SetMute(_ context.Context, on bool) error {
	f.calls = append(f.calls, fmt.Sprintf("mute %v", on))
	return nil
}

func (f *fakeTransport) SetMode(_ context.Context, shuffle *bool, repeat *string) error {
	if shuffle != nil {
		f.calls = append(f.calls, fmt.Sprintf("shuffle %v", *shuffle))
	}
	if repeat != nil {
		f.calls = append(f.calls, "repeat "+*repeat)
	}
	return nil
}

// The commands a WiiM Home app sends for its buttons.
func TestControl(t *testing.T) {
	playing := playback.PlayerStatus{State: playback.StatePlaying, Position: 30 * time.Second, Volume: 50}
	paused := playback.PlayerStatus{State: playback.StatePaused, Position: 30 * time.Second}
	for _, c := range []struct {
		st   playback.PlayerStatus
		cmd  string
		want string // "" for a command control does not handle
	}{
		{playing, "button fwd", "next"},
		{playing, "button rew", "previous"},
		{playing, "playlist index +1", "next"},
		{playing, "playlist index -1", "previous"},
		{playing, "playlist index 4", "play 4"},
		{playing, "pause 1", "pause"},
		{paused, "pause 0", "play"},
		{playing, "pause", "pause"},
		{paused, "pause", "play"},
		{paused, "play", "play"},
		{playing, "time 276", "seek 4m36s"},
		{playing, "time +10", "seek 40s"},
		{playing, "time -45", "seek 0s"},
		{playing, "playlist repeat 0", "repeat off"},
		{playing, "playlist repeat 1", "repeat one"},
		{playing, "playlist repeat 2", "repeat all"},
		{playing, "playlist shuffle 1", "shuffle true"},
		{playing, "playlist shuffle 0", "shuffle false"},
		{playing, "stop", ""},
		{playing, "power 1", ""},
		{playing, "power 0", "pause"},
		{paused, "power 0", ""},
		{playing, "mixer volume 63", "volume 63"},
		{playing, "mixer volume +10", "volume 60"},
		{playing, "mixer volume -60", "volume 0"},
		{playing, "mixer muting 1", "mute true"},
		{playing, "mixer muting", "mute true"},
	} {
		f := &fakeTransport{}
		handled, err := control(context.Background(), f, c.st, strings.Fields(c.cmd))
		got := strings.Join(f.calls, ",")
		if err != nil || handled != (c.want != "") || got != c.want {
			t.Errorf("%q: handled %v, calls %q, err %v; want %q", c.cmd, handled, got, err, c.want)
		}
	}
}

func TestCoverSize(t *testing.T) {
	for file, want := range map[string]int{
		"cover.jpg": 0, "cover_300x300.jpg": 300, "cover_150x200_o.png": 200,
		"cover_500.jpg": 500, "thumb.jpg": 0,
	} {
		if got := CoverSize(file); got != want {
			t.Errorf("CoverSize(%q) = %d, want %d", file, got, want)
		}
	}
}
