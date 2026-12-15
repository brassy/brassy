package soloist

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// exitExpired is Soloist's exit code once its build is past its 90-day expiry.
	exitExpired = 10
	// failuresBeforeError is how many failed starts in a row turn starting into error.
	failuresBeforeError = 3
	// exitGrace is how long a launched Soloist gets to exit on its own after closing the
	// connection, before it is stopped.
	exitGrace = 500 * time.Millisecond
	// dialAttempts is how many times in a row the runner fails to stay connected to a launched
	// Soloist before it restarts it.
	dialAttempts = 3
)

// Soloist writes the address and port of its WebSocket to these files in its data dir when
// started with port 0, and removes them on shutdown.
const (
	addrFile = "ws.addr"
	portFile = "ws.port"
)

// ErrNotConnected is returned by Send while no Soloist is connected.
var ErrNotConnected = errors.New("soloist: not connected")

// Config is what the runner needs. Launch uses Binary, APIKey, DeviceName, DataDir, CacheDir,
// InitialVolume and OnVolume; connect uses Addr.
type Config struct {
	Mode       Mode
	Binary     string
	APIKey     string
	DeviceName string
	DataDir    string
	CacheDir   string
	Addr       string
	// InitialVolume, from 0 to 100, is what a launched Soloist starts at; nil leaves it at the
	// system's volume. Soloist keeps none between runs.
	InitialVolume *int
	// OnVolume, when set, gets each new volume a launched Soloist reports, to keep for the next
	// launch's InitialVolume.
	OnVolume func(int)
}

// Runner launches Soloist or connects to a running one, keeps it connected, and reports its
// status. Settings changes take a new Runner.
type Runner struct {
	cfg Config

	goarch      string
	backoffMin  time.Duration
	backoffMax  time.Duration
	stableAfter time.Duration
	addrWait    time.Duration
	killGrace   time.Duration

	mu      sync.Mutex
	state   State
	message string
	client  *Client
	// format is the stream a launched Soloist last logged, and formatAt when, kept while no
	// client is connected for the next one. A connected client holds it instead, so that its
	// clears (a track change, a sign-out) also hold for the next client.
	format   *Format
	formatAt time.Time
	// volume is the volume last passed to OnVolume or launched with, -1 before any.
	volume int
}

// NewRunner returns a runner for cfg. Nothing starts until Run.
func NewRunner(cfg Config) *Runner {
	if cfg.Mode == "" {
		cfg.Mode = ModeOff
	}
	r := &Runner{
		cfg:         cfg,
		goarch:      runtime.GOARCH,
		backoffMin:  time.Second,
		backoffMax:  time.Minute,
		stableAfter: time.Minute,
		addrWait:    10 * time.Second,
		killGrace:   3 * time.Second,
		state:       StateStarting,
		volume:      -1,
	}
	if cfg.Mode == ModeOff {
		r.state = StateOff
	}
	return r
}

// Run keeps Soloist launched or connected until ctx is cancelled. On return, a launched
// Soloist has exited.
func (r *Runner) Run(ctx context.Context) {
	switch r.cfg.Mode {
	case ModeOff:
	case ModeLaunch:
		r.runLaunch(ctx)
	case ModeConnect:
		r.runConnect(ctx)
	default:
		r.set(StateError, fmt.Sprintf("unknown Soloist mode %q", r.cfg.Mode))
	}
	<-ctx.Done()
}

// Status returns the runner's state; while connected, the state follows Soloist's snapshot.
func (r *Runner) Status() Status {
	r.mu.Lock()
	st := Status{Mode: r.cfg.Mode, State: r.state, Message: r.message, DeviceName: r.cfg.DeviceName}
	c := r.client
	r.mu.Unlock()
	if r.cfg.Mode == ModeConnect && r.cfg.Addr != "" {
		st.Remote = isRemote(r.cfg.Addr)
	}
	if c != nil {
		snap := c.Snapshot()
		st.Snapshot = &snap
		st.State = stateOf(snap)
		st.Message = ""
		if snap.DeviceName != "" {
			st.DeviceName = snap.DeviceName
		}
	}
	return st
}

// Send sends one command to the connected Soloist.
func (r *Runner) Send(ctx context.Context, cmd Command) error {
	r.mu.Lock()
	c := r.client
	r.mu.Unlock()
	if c == nil {
		return ErrNotConnected
	}
	return c.Send(ctx, cmd)
}

func (r *Runner) set(state State, message string) {
	r.mu.Lock()
	r.state, r.message = state, message
	r.mu.Unlock()
}

// setClient sets the connected client. The format passes from one client to the next through
// the runner: a stream opened before the first connection, or during a redial, is still the one
// playing.
func (r *Runner) setClient(c *Client) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if old := r.client; old != nil {
		r.format, r.formatAt = old.format()
	}
	r.client = c
	if c != nil && r.format != nil {
		c.setFormat(*r.format, r.formatAt)
		r.format = nil
	}
	if c != nil && r.cfg.Mode == ModeLaunch && r.cfg.OnVolume != nil {
		c.onVolume(r.volumeSeen)
	}
}

// volumeSeen passes a launched Soloist's volume to OnVolume, when it changed.
func (r *Runner) volumeSeen(vol int) {
	r.mu.Lock()
	changed := vol != r.volume
	r.volume = vol
	r.mu.Unlock()
	if changed {
		r.cfg.OnVolume(vol)
	}
}

// setFormat records a format from Soloist's log, on the connected client or else for the next.
func (r *Runner) setFormat(f Format) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.client != nil {
		r.client.setFormat(f, time.Now())
		return
	}
	r.format, r.formatAt = &f, time.Now()
}

func (r *Runner) runConnect(ctx context.Context) {
	if r.cfg.Addr == "" {
		r.set(StateError, "no Soloist address set")
		return
	}
	if _, _, err := net.SplitHostPort(r.cfg.Addr); err != nil {
		r.set(StateError, fmt.Sprintf("Soloist address %q is not host:port", r.cfg.Addr))
		return
	}
	b := backoff{min: r.backoffMin, max: r.backoffMax}
	for {
		started := time.Now()
		c, err := Dial(ctx, r.cfg.Addr)
		if err == nil {
			r.setClient(c)
			select {
			case <-c.Done():
			case <-ctx.Done():
			}
			r.setClient(nil)
			if ctx.Err() == nil {
				err = c.Err()
			}
		}
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= r.stableAfter {
			b.reset()
		}
		log.Debug().Err(err).Str("addr", r.cfg.Addr).Msg("soloist: not connected")
		r.set(StateUnreachable, err.Error())
		if !sleep(ctx, b.next()) {
			return
		}
	}
}

func (r *Runner) runLaunch(ctx context.Context) {
	if r.goarch != "arm64" {
		r.set(StateUnsupported, "Soloist runs on Apple Silicon Macs only")
		return
	}
	for _, f := range []struct{ value, missing string }{
		{r.cfg.APIKey, "no Soloist API key set"},
		{r.cfg.DeviceName, "no Soloist device name set"},
		{r.cfg.DataDir, "no Soloist data dir set"},
	} {
		if strings.TrimSpace(f.value) == "" {
			r.set(StateError, f.missing)
			return
		}
	}
	b := backoff{min: r.backoffMin, max: r.backoffMax}
	// The check for a missing binary has its own backoff, so a long wait for the install doesn't
	// delay the first restart after it.
	check := b
	failures := 0
	for {
		if err := checkBinary(r.cfg.Binary); err != nil {
			// Check again later, so a binary installed after the settings were saved is found.
			r.set(StateNotInstalled, err.Error())
			if !sleep(ctx, check.next()) {
				return
			}
			continue
		}
		expired, stable, err := r.launchOnce(ctx)
		if ctx.Err() != nil {
			return
		}
		if expired {
			r.set(StateExpired, "this Soloist build has expired; download a new one")
			return
		}
		// Counted on the connection, not the process: a Soloist that runs but can't be kept
		// connected is a failure too.
		if stable {
			b.reset()
			failures = 0
		}
		failures++
		log.Warn().Err(err).Msg("soloist: stopped; restarting")
		state := StateStarting
		if failures >= failuresBeforeError {
			state = StateError
		}
		r.set(state, err.Error())
		if !sleep(ctx, b.next()) {
			return
		}
	}
}

// launchOnce runs Soloist once and stays connected to it until it exits, it can't be kept
// connected or ctx is cancelled. It returns once the process has exited; stable says whether a
// connection stayed up for stableAfter, and err says why it ended, nil after ctx was cancelled.
//
//nolint:funlen // wires the components up in order; split up it reads worse
func (r *Runner) launchOnce(ctx context.Context) (expired, stable bool, err error) {
	cfg := r.cfg
	for _, dir := range []string{cfg.DataDir, cfg.CacheDir} {
		if dir == "" {
			continue
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return false, false, err
		}
	}
	// Left behind by a Soloist that didn't shut down cleanly; they would point at a dead port.
	for _, name := range []string{addrFile, portFile} {
		if err := os.Remove(filepath.Join(cfg.DataDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, false, err
		}
	}

	// The key goes in on stdin, where other users of the Mac can't see it in the process list.
	if expired, err := setupAPIKey(ctx, cfg); expired || err != nil {
		return expired, false, err
	}

	actx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The WebSocket has no authentication, so a launched Soloist only listens on loopback.
	args := []string{"-n", cfg.DeviceName, "-D", cfg.DataDir, "-w", "127.0.0.1:0", "-v"}
	if cfg.CacheDir != "" {
		args = append(args, "-C", cfg.CacheDir)
	}
	if v := cfg.InitialVolume; v != nil && *v >= 0 && *v <= 100 {
		args = append(args, "-i", strconv.Itoa(*v))
		r.mu.Lock()
		r.volume = *v
		r.mu.Unlock()
	}
	cmd := exec.CommandContext(actx, cfg.Binary, args...)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = r.killGrace
	// A new process has opened no stream yet.
	r.mu.Lock()
	r.format = nil
	r.mu.Unlock()
	out := &logWriter{onFormat: r.setFormat}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return false, false, fmt.Errorf("start soloist: %w", err)
	}
	r.set(StateStarting, "")
	log.Info().Int("pid", cmd.Process.Pid).Msg("soloist: started")

	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	// stopped is true when the process exited on its own, before it was told to stop.
	stopped := func() bool {
		select {
		case <-exited:
			return true
		default:
			return false
		}
	}

	addr, err := r.waitForAddr(actx, exited)
	if err == nil {
		stable, err = r.stayConnected(actx, addr, exited)
	}
	exitedAlone := stopped()
	cancel()
	<-exited

	switch {
	case ctx.Err() != nil:
		return false, stable, nil
	case exitedAlone:
		code := 0
		if ee, ok := errors.AsType[*exec.ExitError](waitErr); ok {
			code = ee.ExitCode()
		} else if waitErr != nil {
			return false, stable, waitErr
		}
		if code == exitExpired {
			return true, stable, nil
		}
		msg := fmt.Sprintf("soloist exited with status %d", code)
		if last := out.lastLine(); last != "" {
			msg += ": " + last
		}
		return false, stable, errors.New(msg)
	case err != nil:
		return false, stable, err
	default:
		return false, stable, errors.New("soloist stopped")
	}
}

// setupTimeout bounds a run of setup-api-key.
const setupTimeout = 10 * time.Second

// setupAPIKey stores cfg.APIKey in Soloist's data dir with `soloist setup-api-key`, which reads it
// from stdin. Soloist 2.0.0.1 lists the command in --help; to verify that later builds keep it.
// expired says the build refused with the exit code of an expired build, to verify for this
// command.
func setupAPIKey(ctx context.Context, cfg Config) (expired bool, err error) {
	sctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()
	cmd := exec.CommandContext(sctx, cfg.Binary, "setup-api-key", "--data-dir", cfg.DataDir)
	cmd.Stdin = strings.NewReader(cfg.APIKey + "\n")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	if err == nil {
		return false, nil
	}
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	text := stripANSI(out.String())
	last := ""
	for line := range strings.Lines(text) {
		if line = strings.TrimSpace(line); line != "" {
			last = line
		}
	}
	if strings.Contains(text, "Unknown") || strings.Contains(text, "Usage") {
		return false, errors.New("this Soloist build has no setup-api-key; download a newer one")
	}
	if sctx.Err() != nil {
		return false, errors.New("soloist setup-api-key timed out")
	}
	msg := "soloist setup-api-key failed"
	if ee, ok := errors.AsType[*exec.ExitError](err); ok {
		if ee.ExitCode() == exitExpired {
			return true, nil
		}
		msg = fmt.Sprintf("soloist setup-api-key exited with status %d", ee.ExitCode())
	}
	if last != "" {
		msg += ": " + last
	}
	return false, errors.New(msg)
}

// stayConnected keeps the runner connected to a launched Soloist at addr until it exits or ctx
// is cancelled, and returns nil then. A failed dial or a closed connection is retried while the
// process runs; dialAttempts failures in a row, without a connection that stayed up for
// stableAfter, return the last error, and the caller restarts Soloist. stable says whether any
// connection stayed up that long.
func (r *Runner) stayConnected(ctx context.Context, addr string, exited <-chan struct{}) (stable bool, err error) {
	for failed := 0; failed < dialAttempts; failed++ {
		var c *Client
		if c, err = Dial(ctx, addr); err == nil {
			up := time.Now()
			r.setClient(c)
			select {
			case <-c.Done():
				err = c.Err()
			case <-exited:
			case <-ctx.Done():
			}
			r.setClient(nil)
			if time.Since(up) >= r.stableAfter {
				stable = true
				failed = 0
			}
		}
		// A failure usually means Soloist is exiting: give it a moment, so its exit code is
		// seen rather than the stop the runner would send.
		select {
		case <-exited:
			return stable, nil
		case <-ctx.Done():
			return stable, nil
		case <-time.After(exitGrace):
		}
	}
	return stable, err
}

// waitForAddr waits for the WebSocket address Soloist writes to its data dir.
func (r *Runner) waitForAddr(ctx context.Context, exited <-chan struct{}) (string, error) {
	deadline := time.NewTimer(r.addrWait)
	defer deadline.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		if addr, ok := readAddr(r.cfg.DataDir); ok {
			return addr, nil
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-exited:
			return "", errors.New("soloist exited before it opened its WebSocket")
		case <-deadline.C:
			return "", fmt.Errorf("soloist did not write %s within %s", portFile, r.addrWait)
		case <-tick.C:
		}
	}
}

// readAddr reads the address from ws.addr and ws.port. The format is not documented: ws.addr
// may hold the host alone or host:port.
func readAddr(dir string) (string, bool) {
	host, err := os.ReadFile(filepath.Join(dir, addrFile))
	if err != nil {
		return "", false
	}
	h := strings.TrimSpace(string(host))
	if _, _, err := net.SplitHostPort(h); err == nil {
		return h, true
	}
	port, err := os.ReadFile(filepath.Join(dir, portFile))
	if err != nil {
		return "", false
	}
	p, err := strconv.Atoi(strings.TrimSpace(string(port)))
	if h == "" || err != nil || p <= 0 || p > 65535 {
		return "", false
	}
	return net.JoinHostPort(h, strconv.Itoa(p)), true
}

// checkBinary says why path can't be run as Soloist, or nil.
func checkBinary(path string) error {
	if path == "" {
		return errors.New("no Soloist binary set")
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("no Soloist binary at %s", path)
	case err != nil:
		return err
	case fi.IsDir() || fi.Mode().Perm()&0o111 == 0:
		return fmt.Errorf("%s is not an executable", path)
	}
	return nil
}

// backoff doubles from min to max between restarts.
type backoff struct {
	min, max, cur time.Duration
}

func (b *backoff) next() time.Duration {
	if b.cur == 0 {
		b.cur = b.min
	} else {
		b.cur = min(2*b.cur, b.max)
	}
	return b.cur
}

func (b *backoff) reset() { b.cur = 0 }

// sleep waits for d, and returns false if ctx was cancelled first.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}

// logWriter logs Soloist's output line by line at debug level and keeps the last line, which
// says why it exited. It passes each stream format it reads to onFormat, when set.
type logWriter struct {
	mu       sync.Mutex
	buf      []byte
	last     string
	format   formatParser
	onFormat func(Format)
}

// maxLine bounds a line kept in the buffer; a longer one is logged in pieces.
const maxLine = 64 << 10

func (w *logWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	for {
		i := bytes.IndexByte(w.buf, '\n')
		if i < 0 {
			if len(w.buf) < maxLine {
				break
			}
			i = len(w.buf)
		}
		w.line(w.buf[:i])
		w.buf = w.buf[min(i+1, len(w.buf)):]
	}
	return len(p), nil
}

func (w *logWriter) line(b []byte) {
	s := strings.TrimSpace(stripANSI(string(b)))
	if s == "" {
		return
	}
	log.Debug().Str("line", s).Msg("soloist")
	w.last = s
	if f, ok := w.format.feed(s); ok && w.onFormat != nil {
		w.onFormat(f)
	}
}

func (w *logWriter) lastLine() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	if s := strings.TrimSpace(string(w.buf)); s != "" {
		return s
	}
	return w.last
}
