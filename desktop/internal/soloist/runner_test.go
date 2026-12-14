package soloist

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// fakeEnv switches the test binary into a fake Soloist, which the runner launches by re-executing
// it. Its value is the fake's behaviour:
//
//   - serve: write ws.addr and ws.port, then serve the WebSocket until SIGTERM
//   - slow: as serve, after a pause that leaves time to see the starting state
//   - stubborn: as serve, but ignore SIGTERM
//   - expired: exit with exitExpired
//   - crash: print a reason and exit with 1
//   - crash-once: crash on the first start, serve after
//   - drop-once: as serve, but close the first WebSocket connection at once
//   - drop-always: as serve, but close every WebSocket connection at once
//   - format-early: as serve, signed in from the start, after logging a stream's format before
//     the WebSocket opens
//   - format-crash-once: on the first start, log a stream's format and exit with 1; serve signed
//     in after
//
// The served WebSocket answers get_auth_state with logged_in false, activate with logged_in true
// (standing in for pairing in the Spotify app), play with playback_changed playing, after
// logging the stream's format to stderr as Soloist does, and set_volume with volume_changed.
const fakeEnv = "SOLOIST_TEST_FAKE"

func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fakeSoloistMain(mode, os.Args[1:]))
	}
	os.Exit(m.Run())
}

func fakeSoloistMain(mode string, args []string) int {
	if len(args) > 0 && args[0] == "setup-api-key" {
		return fakeSetupAPIKey(mode, args[1:])
	}
	fs := flag.NewFlagSet("soloist", flag.ContinueOnError)
	name := fs.String("n", "", "")
	fs.String("k", "", "")
	dataDir := fs.String("D", "", "")
	fs.String("C", "", "")
	ws := fs.String("w", "", "")
	fs.Bool("v", false, "")
	fs.Int("i", 0, "")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	// A launch without -k needs the key stored by setup-api-key.
	if _, err := os.Stat(filepath.Join(*dataDir, fakeKeyFile)); err != nil {
		fmt.Fprintln(os.Stderr, "no API key")
		return 2
	}
	f, err := os.OpenFile(filepath.Join(*dataDir, "starts"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 2
	}
	_, _ = fmt.Fprintln(f, os.Getpid(), time.Now().UnixMilli(), strings.Join(args, " "))
	_ = f.Close()
	starts, _ := os.ReadFile(filepath.Join(*dataDir, "starts"))

	switch mode {
	case "expired":
		fmt.Fprintln(os.Stderr, "build expired")
		return exitExpired
	case "crash":
		fmt.Fprintln(os.Stderr, "data dir already in use")
		return 1
	case "crash-once":
		if strings.Count(string(starts), "\n") == 1 {
			fmt.Fprintln(os.Stderr, "data dir already in use")
			return 1
		}
	case "slow":
		time.Sleep(300 * time.Millisecond)
	case "format-early":
		logFormat()
	case "format-crash-once":
		if strings.Count(string(starts), "\n") == 1 {
			logFormat()
			return 1
		}
	}

	term := make(chan os.Signal, 1)
	if mode == "stubborn" {
		signal.Ignore(syscall.SIGTERM)
	} else {
		signal.Notify(term, syscall.SIGTERM)
	}
	ln, err := net.Listen("tcp", *ws)
	if err != nil {
		return 2
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	for file, value := range map[string]string{addrFile: host, portFile: port} {
		tmp := filepath.Join(*dataDir, file+".tmp")
		if os.WriteFile(tmp, []byte(value+"\n"), 0o600) != nil || os.Rename(tmp, filepath.Join(*dataDir, file)) != nil {
			return 2
		}
	}
	go func() { _ = http.Serve(ln, fakeHandler(*name, mode)) }()
	<-term
	_ = os.Remove(filepath.Join(*dataDir, addrFile))
	_ = os.Remove(filepath.Join(*dataDir, portFile))
	return 0
}

// fakeKeyFile is where the fake setup-api-key keeps the key it read.
const fakeKeyFile = "fake_api_key"

// fakeSetupAPIKey is the fake's setup-api-key: it reads one line from stdin into fakeKeyFile in
// the data dir, and fails on an empty one.
func fakeSetupAPIKey(mode string, args []string) int {
	fs := flag.NewFlagSet("setup-api-key", flag.ContinueOnError)
	dataDir := fs.String("data-dir", "", "")
	if err := fs.Parse(args); err != nil || *dataDir == "" {
		return 2
	}
	f, err := os.OpenFile(filepath.Join(*dataDir, "setups"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return 2
	}
	_, _ = fmt.Fprintln(f, time.Now().UnixMilli())
	_ = f.Close()
	switch mode {
	case "setup-fails":
		fmt.Fprintln(os.Stderr, "cannot write the key store")
		return 1
	case "setup-unknown":
		fmt.Fprintln(os.Stderr, "Unknown command: setup-api-key")
		fmt.Fprintln(os.Stderr, "Usage: soloist [options]")
		return 2
	case "setup-expired":
		fmt.Fprintln(os.Stderr, "build expired")
		return exitExpired
	}
	line, _ := bufio.NewReader(os.Stdin).ReadString('\n')
	key := strings.TrimSpace(line)
	if key == "" {
		fmt.Fprintln(os.Stderr, "empty key")
		return 1
	}
	if os.WriteFile(filepath.Join(*dataDir, fakeKeyFile), []byte(key), 0o600) != nil {
		return 2
	}
	return 0
}

// fakeHandler serves a fake Soloist's WebSocket.
func fakeHandler(name, mode string) http.Handler {
	var dropped atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		if mode == "drop-always" || mode == "drop-once" && !dropped.Swap(true) {
			_ = conn.Close(websocket.StatusGoingAway, "")
			return
		}
		ctx := context.Background()
		paired := mode == "format-early" || mode == "format-crash-once"
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var cmd struct {
				Command string
				Volume  int
			}
			_ = json.Unmarshal(data, &cmd)
			var reply string
			switch cmd.Command {
			case CmdActivate:
				paired = true
				fallthrough
			case CmdGetAuthState:
				reply = fmt.Sprintf(
					`{"type":"auth_state","logged_in":%t,"is_active":%t,"device_name":%q}`,
					paired,
					paired,
					name,
				)
			case CmdPlay:
				logFormat()
				reply = `{"type":"playback_changed","status":"playing"}`
			case CmdSetVolume:
				reply = fmt.Sprintf(`{"type":"volume_changed","volume":%d}`, cmd.Volume)
			default:
				continue
			}
			if conn.Write(ctx, websocket.MessageText, []byte(reply)) != nil {
				return
			}
		}
	})
}

// logFormat logs a stream's format to stderr as Soloist does.
func logFormat() {
	for _, l := range []string{"codec: flac", "bitrate: 700000 bits/s", "sample rate: 44100 Hz"} {
		fmt.Fprintln(os.Stderr, "12:00:00.000 I [f:123   ]     "+l)
	}
}

// testRunner returns a runner with short backoffs, launching the test binary as a fake Soloist
// in mode.
func testRunner(t *testing.T, mode string) (*Runner, string) {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	r := NewRunner(Config{
		Mode:       ModeLaunch,
		Binary:     bin,
		APIKey:     "<soloist-api-key>",
		DeviceName: "Test speaker",
		DataDir:    filepath.Join(dir, "data"),
		CacheDir:   filepath.Join(dir, "cache"),
	})
	quick(r)
	r.goarch = "arm64"
	return r, filepath.Join(dir, "data")
}

func quick(r *Runner) {
	r.backoffMin = 20 * time.Millisecond
	r.backoffMax = 100 * time.Millisecond
}

// start runs r until the test ends; the returned channel closes when Run returns.
func start(t *testing.T, r *Runner) (context.CancelFunc, <-chan struct{}) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		r.Run(ctx)
		close(done)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return cancel, done
}

// waitState polls r until it is in state, and returns its status then.
func waitState(t *testing.T, r *Runner, state State) Status {
	t.Helper()
	// Each launch also runs setup-api-key, one more start of the test binary.
	deadline := time.Now().Add(20 * time.Second)
	for {
		st := r.Status()
		if st.State == state {
			return st
		}
		if time.Now().After(deadline) {
			t.Fatalf("state never became %s: %+v", state, st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// starts returns the pid, start time (Unix ms) and arguments of each start of the fake.
func starts(t *testing.T, dataDir string) [][]string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dataDir, "starts"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	var out [][]string
	for line := range strings.Lines(string(data)) {
		out = append(out, strings.Fields(line))
	}
	return out
}

func send(t *testing.T, r *Runner, name string) {
	t.Helper()
	if err := r.Send(context.Background(), Command{Name: name}); err != nil {
		t.Fatalf("send %s: %v", name, err)
	}
}

func TestLaunchStates(t *testing.T) {
	r, dataDir := testRunner(t, "slow")
	bin := r.cfg.Binary
	r.cfg.Binary = filepath.Join(t.TempDir(), "soloist")
	start(t, r)

	waitState(t, r, StateNotInstalled)
	if err := os.Symlink(bin, r.cfg.Binary); err != nil {
		t.Fatal(err)
	}
	waitState(t, r, StateStarting)
	st := waitState(t, r, StateNotPaired)
	if st.DeviceName != "Test speaker" || st.Snapshot == nil || st.Remote {
		t.Errorf("status = %+v", st)
	}
	send(t, r, CmdActivate)
	waitState(t, r, StateReady)
	send(t, r, CmdPlay)
	waitState(t, r, StatePlaying)

	got := starts(t, dataDir)
	if len(got) != 1 {
		t.Fatalf("started %d times, want 1", len(got))
	}
	want := "-n Test speaker -D " + dataDir + " -w 127.0.0.1:0 -v -C "
	if args := strings.Join(got[0][2:], " "); !strings.HasPrefix(args, want) {
		t.Errorf("args = %q, want prefix %q", args, want)
	}
}

func TestLaunchPassesKeyOnStdin(t *testing.T) {
	r, dataDir := testRunner(t, "serve")
	start(t, r)
	waitState(t, r, StateNotPaired)

	got := starts(t, dataDir)
	if len(got) != 1 {
		t.Fatalf("started %d times, want 1", len(got))
	}
	if args := strings.Join(
		got[0][2:],
		" ",
	); strings.Contains(args, "<soloist-api-key>") ||
		strings.Contains(args, "-k") {
		t.Errorf("the key is on the command line: %q", args)
	}
	key, err := os.ReadFile(filepath.Join(dataDir, fakeKeyFile))
	if err != nil || string(key) != "<soloist-api-key>" {
		t.Errorf("stored key %q, %v", key, err)
	}
}

func TestLaunchSetupFailureIsAnError(t *testing.T) {
	r, dataDir := testRunner(t, "setup-fails")
	start(t, r)
	st := waitState(t, r, StateError)
	if !strings.Contains(st.Message, "setup-api-key exited with status 1: cannot write the key store") {
		t.Errorf("message = %q", st.Message)
	}
	if n := len(starts(t, dataDir)); n != 0 {
		t.Errorf("Soloist started %d times after a failed setup", n)
	}
}

func TestLaunchOldBuildWithoutSetupIsAnError(t *testing.T) {
	r, dataDir := testRunner(t, "setup-unknown")
	start(t, r)
	st := waitState(t, r, StateError)
	if !strings.Contains(st.Message, "has no setup-api-key; download a newer one") {
		t.Errorf("message = %q", st.Message)
	}
	if n := len(starts(t, dataDir)); n != 0 {
		t.Errorf("Soloist started %d times without the key", n)
	}
}

func TestLaunchExpiredAtSetupIsExpired(t *testing.T) {
	r, _ := testRunner(t, "setup-expired")
	start(t, r)
	waitState(t, r, StateExpired)
}

func TestLaunchReportsStreamFormat(t *testing.T) {
	r, _ := testRunner(t, "serve")
	start(t, r)
	waitState(t, r, StateNotPaired)
	send(t, r, CmdActivate)
	waitState(t, r, StateReady)
	send(t, r, CmdPlay)
	waitState(t, r, StatePlaying)
	waitFormat(t, r)
}

func TestLaunchKeepsFormatLoggedBeforeConnecting(t *testing.T) {
	r, _ := testRunner(t, "format-early")
	start(t, r)
	waitState(t, r, StateReady)
	waitFormat(t, r)
}

func TestRelaunchForgetsFormat(t *testing.T) {
	r, dataDir := testRunner(t, "format-crash-once")
	start(t, r)
	st := waitState(t, r, StateReady)
	if n := len(starts(t, dataDir)); n != 2 {
		t.Fatalf("started %d times, want 2", n)
	}
	if st.Snapshot.Format != nil {
		t.Errorf("format after a relaunch = %+v, want nil", *st.Snapshot.Format)
	}
}

func TestRelaunchKeepsVolume(t *testing.T) {
	r, dataDir := testRunner(t, "serve")
	var mu sync.Mutex
	var seen []int
	r.cfg.OnVolume = func(v int) {
		mu.Lock()
		seen = append(seen, v)
		mu.Unlock()
	}
	cancel, done := start(t, r)
	waitState(t, r, StateNotPaired)
	for _, v := range []int{37, 37} {
		if err := r.Send(context.Background(), Command{Name: CmdSetVolume, Volume: new(v)}); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		mu.Lock()
		n := len(seen)
		mu.Unlock()
		if n > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("volume never reported")
		}
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if len(seen) != 1 || seen[0] != 37 {
		t.Errorf("volumes reported = %v, want [37] once", seen)
	}

	cfg := r.cfg
	cfg.InitialVolume = new(37)
	r2 := NewRunner(cfg)
	quick(r2)
	r2.goarch = r.goarch
	start(t, r2)
	waitState(t, r2, StateNotPaired)
	got := starts(t, dataDir)
	if len(got) != 2 {
		t.Fatalf("started %d times, want 2", len(got))
	}
	if strings.Contains(strings.Join(got[0], " "), " -i ") {
		t.Errorf("first launch args = %q, want no -i", got[0])
	}
	if args := strings.Join(got[1], " "); !strings.HasSuffix(args, " -i 37") {
		t.Errorf("relaunch args = %q, want -i 37", args)
	}
}

// waitFormat polls r until its snapshot has the format the fake logs.
func waitFormat(t *testing.T, r *Runner) {
	t.Helper()
	want := Format{Codec: "flac", Bitrate: 700000, SampleRate: 44100}
	deadline := time.Now().Add(10 * time.Second)
	for {
		st := r.Status()
		if st.Snapshot != nil && st.Snapshot.Format != nil {
			if *st.Snapshot.Format != want {
				t.Fatalf("format = %+v, want %+v", *st.Snapshot.Format, want)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no format reported: %+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestLaunchExpired(t *testing.T) {
	r, dataDir := testRunner(t, "expired")
	start(t, r)
	waitState(t, r, StateExpired)
	time.Sleep(10 * r.backoffMax)
	if n := len(starts(t, dataDir)); n != 1 {
		t.Errorf("started %d times, want 1: an expired build isn't restarted", n)
	}
	if st := r.Status(); st.State != StateExpired {
		t.Errorf("state = %s, want expired", st.State)
	}
}

func TestLaunchRestartsAfterCrash(t *testing.T) {
	r, dataDir := testRunner(t, "crash-once")
	start(t, r)
	waitState(t, r, StateNotPaired)
	if n := len(starts(t, dataDir)); n != 2 {
		t.Errorf("started %d times, want 2", n)
	}
}

func TestLaunchRestartIsNotDelayedByInstallWait(t *testing.T) {
	r, dataDir := testRunner(t, "crash-once")
	r.backoffMax = 10 * time.Second
	bin := r.cfg.Binary
	r.cfg.Binary = filepath.Join(t.TempDir(), "soloist")
	start(t, r)
	// Long enough for the install check to back off past a second.
	time.Sleep(1500 * time.Millisecond)
	if err := os.Symlink(bin, r.cfg.Binary); err != nil {
		t.Fatal(err)
	}
	waitState(t, r, StateNotPaired)
	got := starts(t, dataDir)
	if len(got) != 2 {
		t.Fatalf("started %d times, want 2", len(got))
	}
	// The second launch's setup-api-key runs right when the runner restarts; the second start
	// comes later, after a start of the test binary.
	setups, err := os.ReadFile(filepath.Join(dataDir, "setups"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(setups))
	if len(lines) != 2 {
		t.Fatalf("setup ran %d times, want 2", len(lines))
	}
	first, _ := strconv.ParseInt(got[0][1], 10, 64)
	second, _ := strconv.ParseInt(lines[1], 10, 64)
	if gap := time.Duration(second-first) * time.Millisecond; gap > 500*time.Millisecond {
		t.Errorf("restart came %s after the crash, want the first backoff step", gap)
	}
}

func TestLaunchRedialsWithoutRestart(t *testing.T) {
	r, dataDir := testRunner(t, "drop-once")
	start(t, r)
	waitState(t, r, StateNotPaired)
	if n := len(starts(t, dataDir)); n != 1 {
		t.Errorf("started %d times, want 1: a dropped connection is redialled", n)
	}
}

func TestLaunchUnusableConnectionIsAnError(t *testing.T) {
	r, dataDir := testRunner(t, "drop-always")
	// Shorter than one launch, which takes dialAttempts exit graces: the process outlives it,
	// but no connection does.
	r.stableAfter = time.Second
	cancel, done := start(t, r)
	waitState(t, r, StateError)
	cancel()
	<-done
	// The runner keeps restarting after it reports the error, so one more start may have begun.
	if n := len(starts(t, dataDir)); n < failuresBeforeError || n > failuresBeforeError+1 {
		t.Errorf("started %d times, want %d before the error", n, failuresBeforeError)
	}
}

func TestLaunchRepeatedCrashesAreAnError(t *testing.T) {
	r, _ := testRunner(t, "crash")
	start(t, r)
	st := waitState(t, r, StateError)
	if !strings.Contains(st.Message, "status 1: data dir already in use") {
		t.Errorf("message = %q", st.Message)
	}
}

func TestLaunchCancelStopsSoloist(t *testing.T) {
	for _, mode := range []string{"serve", "stubborn"} {
		t.Run(mode, func(t *testing.T) {
			r, dataDir := testRunner(t, mode)
			r.killGrace = 500 * time.Millisecond
			cancel, done := start(t, r)
			waitState(t, r, StateNotPaired)
			pid, err := strconv.Atoi(starts(t, dataDir)[0][0])
			if err != nil {
				t.Fatal(err)
			}

			began := time.Now()
			cancel()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("Run still running 3 s after cancel")
			}
			if mode == "stubborn" && time.Since(began) < r.killGrace {
				t.Errorf("stopped after %s, before the grace of %s", time.Since(began), r.killGrace)
			}
			if err := syscall.Kill(pid, 0); !errors.Is(err, syscall.ESRCH) {
				t.Errorf("Soloist (pid %d) still running after Run returned: %v", pid, err)
			}
			if err := r.Send(context.Background(), Command{Name: CmdPlay}); !errors.Is(err, ErrNotConnected) {
				t.Errorf("Send after stop = %v, want ErrNotConnected", err)
			}
		})
	}
}

func TestLaunchUnsupported(t *testing.T) {
	r, dataDir := testRunner(t, "serve")
	r.goarch = "amd64"
	start(t, r)
	waitState(t, r, StateUnsupported)
	if n := len(starts(t, dataDir)); n != 0 {
		t.Errorf("started %d times on an unsupported Mac", n)
	}
}

func TestCheckBinary(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "plain")
	if err := os.WriteFile(plain, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(dir, "exe")
	if err := os.WriteFile(exe, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for path, ok := range map[string]bool{
		"":                         false,
		filepath.Join(dir, "none"): false,
		dir:                        false,
		plain:                      false,
		exe:                        true,
	} {
		if err := checkBinary(path); (err == nil) != ok {
			t.Errorf("checkBinary(%q) = %v", path, err)
		}
	}
}

func TestReadAddr(t *testing.T) {
	cases := []struct {
		addr, port string
		want       string
	}{
		{"127.0.0.1\n", "54321\n", "127.0.0.1:54321"},
		{"127.0.0.1:54321", "", "127.0.0.1:54321"},
		{"::1", "9090", "[::1]:9090"},
		{"127.0.0.1", "", ""},
		{"127.0.0.1", "0", ""},
		{"", "9090", ""},
	}
	for _, tc := range cases {
		dir := t.TempDir()
		for file, value := range map[string]string{addrFile: tc.addr, portFile: tc.port} {
			if value == "" {
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, file), []byte(value), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if got, _ := readAddr(dir); got != tc.want {
			t.Errorf("readAddr(%q, %q) = %q, want %q", tc.addr, tc.port, got, tc.want)
		}
	}
}

// flakyServer is a WebSocket server, answering as a paired Soloist, that can be taken down and
// brought back at the same address.
type flakyServer struct {
	t    *testing.T
	addr string

	mu    sync.Mutex
	ln    net.Listener
	conns []*websocket.Conn
}

func (s *flakyServer) up() {
	s.t.Helper()
	addr := s.addr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		s.t.Fatal(err)
	}
	s.addr = ln.Addr().String()
	s.mu.Lock()
	s.ln = ln
	s.mu.Unlock()
	go func() {
		_ = http.Serve(ln, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				return
			}
			s.mu.Lock()
			s.conns = append(s.conns, conn)
			s.mu.Unlock()
			_ = conn.Write(context.Background(), websocket.MessageText,
				[]byte(`{"type":"auth_state","logged_in":true,"is_active":true,"device_name":"Pi speaker"}`))
			for {
				if _, _, err := conn.Read(context.Background()); err != nil {
					return
				}
			}
		}))
	}()
}

func (s *flakyServer) down() {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.ln.Close()
	for _, c := range s.conns {
		_ = c.CloseNow()
	}
	s.conns = nil
}

func TestConnectReconnects(t *testing.T) {
	s := &flakyServer{t: t}
	s.up()
	t.Cleanup(s.down)
	r := NewRunner(Config{Mode: ModeConnect, Addr: s.addr})
	quick(r)
	start(t, r)

	st := waitState(t, r, StateReady)
	if st.DeviceName != "Pi speaker" || st.Remote {
		t.Errorf("status = %+v", st)
	}
	s.down()
	st = waitState(t, r, StateUnreachable)
	if st.Message == "" || st.Snapshot != nil {
		t.Errorf("unreachable status = %+v", st)
	}
	s.up()
	waitState(t, r, StateReady)
}

func TestConnectBadAddress(t *testing.T) {
	for _, addr := range []string{"", "192.168.1.10", "ws://192.168.1.10:9090"} {
		r := NewRunner(Config{Mode: ModeConnect, Addr: addr})
		start(t, r)
		if st := waitState(t, r, StateError); st.Message == "" {
			t.Errorf("no message for address %q", addr)
		}
	}
}

func TestLaunchMissingSettings(t *testing.T) {
	for _, blank := range []func(*Config){
		func(c *Config) { c.APIKey = "" },
		func(c *Config) { c.DeviceName = " " },
		func(c *Config) { c.DataDir = "" },
	} {
		r, dataDir := testRunner(t, "serve")
		blank(&r.cfg)
		start(t, r)
		st := waitState(t, r, StateError)
		if n := len(starts(t, dataDir)); n != 0 || st.Message == "" {
			t.Errorf("status %+v after %d starts", st, n)
		}
	}
}

func TestOff(t *testing.T) {
	r := NewRunner(Config{})
	start(t, r)
	if st := r.Status(); st.Mode != ModeOff || st.State != StateOff {
		t.Errorf("status = %+v", st)
	}
	if err := r.Send(context.Background(), Command{Name: CmdPlay}); !errors.Is(err, ErrNotConnected) {
		t.Errorf("Send = %v, want ErrNotConnected", err)
	}
}

func TestRemote(t *testing.T) {
	for addr, want := range map[string]bool{
		"192.168.1.10:9090":  true,
		"soloist.local:9090": true,
		"127.0.0.1:9090":     false,
		"[::1]:9090":         false,
		"localhost:9090":     false,
	} {
		if got := NewRunner(Config{Mode: ModeConnect, Addr: addr}).Status().Remote; got != want {
			t.Errorf("Remote for %s = %t, want %t", addr, got, want)
		}
	}
}
