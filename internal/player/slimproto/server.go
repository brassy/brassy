package slimproto

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/netutil"
	"github.com/brassy/brassy/internal/playback"
)

// SeekPoint is where a track's stream must start to play from a position.
type SeekPoint struct {
	Offset int64 // byte offset to request
	End    int64 // where the requested range ends, before chunks such as tags; 0 for the file's end
	// AudioEnd is where the file's audio ends, when something follows it (tags, or
	// an index): a stream that got there was sent whole, for taking over a player
	// after a restart. 0 when the audio runs to the file's end.
	AudioEnd int64
	At       time.Duration // the time playback really starts at
	// PCM describes the samples from Offset on when the stream starts past a WAV
	// or AIFF header; nil leaves the format to the stream.
	PCM *PCMFormat
	// Query, when set, asks the stream handler for a stream that starts mid-file
	// but still decodes (Ogg Vorbis header pages, or a rebuilt M4A head, in front
	// of the audio from the position on), instead of a Range from Offset.
	Query url.Values
}

// Options configure the Slimproto server.
type Options struct {
	Log      zerolog.Logger
	Registry *playback.Registry
	// Name is the server name shown to players.
	Name string
	// Advertise and HTTPPort are sent in discovery replies.
	Advertise netip.Addr
	HTTPPort  int
	// Version is reported in discovery replies.
	Version string
	// LANOnly refuses players, command-line clients and discovery requests from
	// addresses outside the local network (lan_only).
	LANOnly bool
	// ListenAddr overrides ":3483" for both TCP and UDP (tests use a random port).
	ListenAddr string
	// CLIAddr overrides where the command line listens: port 9090 on ListenAddr's
	// host, or a random port when ListenAddr's is.
	CLIAddr string
	// Seek finds where a track's stream must start to play from pos. Without it,
	// or when it fails, the offset is estimated from the file size for formats
	// whose decoders find the next frame from anywhere (FLAC, MP3, AAC), and the
	// others start again from the beginning.
	Seek func(ctx context.Context, trackID int64, pos time.Duration) (SeekPoint, error)
	// FrameAt finds where a track's stream must start to continue one cut off at
	// byte off: the frame it was cut in, and that frame's time. Without it, playback
	// kept going across a restart is started again, with a short gap.
	FrameAt func(ctx context.Context, trackID int64, off int64) (int64, time.Duration, error)
	// Session returns a player's session, which the transport buttons of the
	// player's app drive. Without it, they are ignored.
	Session func(id string) (*playback.Session, error)
}

// volumeStore remembers each player's volume; Brassy applies it as gain, so the
// player does not keep it. The registry implements it.
type volumeStore interface {
	SavedVolume(id string) (int, bool)
	SaveVolume(ctx context.Context, id string, pct int) error
	LastDelivered(id string) (playback.Delivered, bool)
}

// Server answers discovery and accepts player connections.
type Server struct {
	o    Options
	log  zerolog.Logger
	uuid string

	mu      sync.Mutex
	addr    net.Addr           // the TCP listener's address, once listening
	cliAddr net.Addr           // the command line's address, once listening
	players map[string]*Player // connected players by MAC address
}

// New creates a server.
func New(o Options) *Server {
	if o.ListenAddr == "" {
		o.ListenAddr = ":" + strconv.Itoa(Port)
	}
	if o.CLIAddr == "" {
		host, port, _ := net.SplitHostPort(o.ListenAddr)
		if port != "0" {
			port = strconv.Itoa(CLIPort)
		}
		o.CLIAddr = net.JoinHostPort(host, port)
	}
	if o.Name == "" {
		o.Name = "Brassy"
	}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	return &Server{
		o: o, log: o.Log.With().Str("component", "slimproto").Logger(), uuid: hex.EncodeToString(id),
		players: map[string]*Player{},
	}
}

// Addr returns the TCP listener's address once Run is listening.
func (s *Server) Addr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.addr
}

// CLIAddr returns the command line's address once Run is listening on it.
func (s *Server) CLIAddr() net.Addr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cliAddr
}

// Run serves until ctx is cancelled.
func (s *Server) Run(ctx context.Context) error {
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp4", s.o.ListenAddr)
	if err != nil {
		return fmt.Errorf("slimproto: %w", err)
	}
	s.mu.Lock()
	s.addr = ln.Addr()
	s.mu.Unlock()
	udp, err := lc.ListenPacket(ctx, "udp4", s.o.ListenAddr)
	if err != nil {
		_ = ln.Close()
		return fmt.Errorf("slimproto: %w", err)
	}
	s.log.Info().Str("addr", ln.Addr().String()).Msg("Slimproto server listening")
	go s.discovery(udp)
	var wg sync.WaitGroup
	defer wg.Wait()
	// Without the command line, a WiiM still plays but shows no track info.
	cli, err := lc.Listen(ctx, "tcp4", s.o.CLIAddr)
	if err != nil {
		s.log.Warn().Err(err).Msg("command line unavailable; players such as a WiiM will not show what plays")
	} else {
		s.mu.Lock()
		s.cliAddr = cli.Addr()
		s.mu.Unlock()
		wg.Go(func() {
			s.serveCLI(ctx, cli)
		})
	}
	go func() {
		<-ctx.Done()
		_ = ln.Close()
		_ = udp.Close()
		if cli != nil {
			_ = cli.Close()
		}
	}()
	for {
		c, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			s.log.Warn().Err(err).Msg("accept")
			continue
		}
		if !s.allowed(c.RemoteAddr()) {
			s.log.Debug().Str("remote", c.RemoteAddr().String()).Msg("not on the local network; closing")
			_ = c.Close()
			continue
		}
		wg.Go(func() {
			s.serve(ctx, c)
		})
	}
}

// discovery answers players looking for a server.
func (s *Server) discovery(conn net.PacketConn) {
	values := map[string]string{
		"NAME": s.o.Name,
		"JSON": strconv.Itoa(s.o.HTTPPort),
		"VERS": s.o.Version,
		"UUID": s.uuid,
	}
	if s.o.Advertise.IsValid() {
		values["IPAD"] = s.o.Advertise.String()
	}
	buf := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return
			}
			continue
		}
		if !s.allowed(from) {
			continue
		}
		reply := discoveryReply(buf[:n], values)
		if reply == nil {
			continue
		}
		s.log.Trace().Str("from", from.String()).Msg("discovery")
		_, _ = conn.WriteTo(reply, from)
	}
}

// serve runs one player connection: HELO first, then STAT reports until it closes.
//
//nolint:funlen // wires the components up in order; split up it reads worse
func (s *Server) serve(ctx context.Context, c net.Conn) {
	defer c.Close()
	// Shutting down closes the connection, which ends the read loop; otherwise the
	// player's replies to the status requests would keep it open.
	stop := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stop()
	r := bufio.NewReader(c)
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	op, data, err := readFrame(r)
	if err != nil || op != "HELO" {
		s.log.Debug().Err(err).Str("op", op).Str("remote", c.RemoteAddr().String()).Msg("no HELO; closing")
		return
	}
	h, err := parseHello(data)
	if err != nil {
		s.log.Debug().Err(err).Msg("bad HELO")
		return
	}
	// Players are named after their model; the registry renames one built into a
	// streamer after the streamer's UPnP renderer.
	p := newPlayer(c, h, h.Model(), s.log)
	p.seek = s.o.Seek
	p.frameAt = s.o.FrameAt
	s.log.Info().Str("device", p.id).Str("model", h.Model()).Strs("formats", h.Codecs).
		Int("maxSampleRate", h.MaxSampleRate()).Msg("player connected")

	// The volume set before, or full volume for a new player: its own volume control
	// sets the level, and the stream stays bit-perfect until Brassy's volume is
	// turned down.
	if s.o.Registry != nil {
		p.volumes = s.o.Registry
		if v, ok := s.o.Registry.SavedVolume(p.id); ok {
			p.volume = max(0, min(v, 100))
		}
	}
	_ = p.send("audg", audg(volumeGain(p.volume)))
	mac := h.MAC.String()
	s.mu.Lock()
	s.players[mac] = p
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		if s.players[mac] == p {
			delete(s.players, mac)
		}
		s.mu.Unlock()
	}()
	if s.o.Registry != nil {
		s.o.Registry.Online(ctx, p)
		defer s.o.Registry.Offline(p.id, p)
	}
	defer p.Close()

	go s.tick(p)
	if p.otherInput != nil {
		go watchInput(p)
	}
	for {
		_ = c.SetReadDeadline(time.Now().Add(readTimeout))
		op, data, err := readFrame(r)
		if err != nil {
			s.log.Info().Str("device", p.id).Err(err).Msg("player disconnected")
			return
		}
		switch op {
		case "STAT":
			st, err := parseStat(data)
			if err != nil {
				continue
			}
			if st.Event != "STMt" {
				s.log.Debug().
					Str("device", p.id).
					Str("event", st.Event).
					Uint32("elapsedMs", st.ElapsedMS).
					Msg("player event")
			} else {
				s.log.Trace().
					Str("device", p.id).
					Uint32("buffer", st.BufferFullness).
					Uint32("bufferSize", st.BufferSize).
					Uint32("output", st.OutputFullness).
					Uint32("elapsedMs", st.ElapsedMS).
					Msg("player status")
			}
			p.handleStat(st)
		case "BYE!":
			s.log.Info().Str("device", p.id).Msg("player said goodbye")
			return
		default:
			s.log.Trace().Str("device", p.id).Str("op", op).Int("bytes", len(data)).Msg("ignored message")
		}
	}
}

// tick asks an idle player for status and resends unacknowledged starts.
func (s *Server) tick(p *Player) {
	status := time.NewTicker(statusInterval)
	// Check for an unacknowledged start often, so it is resent close to startRetry
	// after it was sent.
	retry := time.NewTicker(startRetry / 4)
	defer status.Stop()
	defer retry.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-status.C:
			_ = p.send("strm", strm(cmdStatus, '0', 'f', uint32(time.Now().UnixMilli()), netip.AddrPort{}, ""))
		case <-retry.C:
			p.retryStart()
		}
	}
}

// watchInput reads, every inputEvery, which input owns a player that can tell.
func watchInput(p *Player) {
	t := time.NewTicker(inputEvery)
	defer t.Stop()
	for {
		select {
		case <-p.done:
			return
		case <-t.C:
			p.checkInput()
		}
	}
}

// allowed reports whether a connection or datagram from addr may be served: always,
// unless LANOnly is set and addr is outside the local network.
func (s *Server) allowed(addr net.Addr) bool {
	return !s.o.LANOnly || isLAN(addr)
}

// isLAN reports whether addr, a TCP or UDP address, is on the local network.
func isLAN(addr net.Addr) bool {
	var ip net.IP
	switch a := addr.(type) {
	case *net.TCPAddr:
		ip = a.IP
	case *net.UDPAddr:
		ip = a.IP
	default:
		return false
	}
	a, ok := netip.AddrFromSlice(ip)
	return ok && netutil.IsLAN(a)
}
