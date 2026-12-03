// Package slimproto is a player driver for Squeezebox-protocol (Slimproto) players,
// such as squeezelite and the Squeezelite client built into WiiM streamers. musicd
// acts as their server: it answers discovery on UDP 3483, accepts their control
// connection on TCP 3483 and tells them which /stream URL to fetch.
//
// The wire formats come from the public SlimProto protocol documentation and from
// traffic observed with cmd/slimprobe; see docs/LICENSING.md for the clean-room rules
// and docs/PROTOCOLS.md for what a WiiM does.
package slimproto

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"strconv"
	"strings"

	"github.com/tallica/music-server/internal/playback"
)

// Port is the Slimproto discovery (UDP) and control (TCP) port.
const Port = 3483

// maxFrame bounds a client frame; real ones are a few hundred bytes.
const maxFrame = 1 << 16

// readFrame reads one client frame: a 4-byte opcode, a 4-byte big-endian length
// and the data.
func readFrame(r io.Reader) (op string, data []byte, err error) {
	var head [8]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return "", nil, err
	}
	n := binary.BigEndian.Uint32(head[4:])
	if n > maxFrame {
		return "", nil, fmt.Errorf("slimproto: %q frame of %d bytes", head[:4], n)
	}
	data = make([]byte, n)
	if _, err := io.ReadFull(r, data); err != nil {
		return "", nil, err
	}
	return string(head[:4]), data, nil
}

// frame encodes a server frame: a 2-byte big-endian length of the opcode and data,
// the 4-byte opcode and the data.
func frame(op string, data []byte) []byte {
	out := make([]byte, 2, 6+len(data))
	binary.BigEndian.PutUint16(out, uint16(4+len(data)))
	out = append(out, op...)
	return append(out, data...)
}

// Hello is a player's HELO introduction.
type Hello struct {
	DeviceID byte
	Revision byte
	MAC      net.HardwareAddr
	// Capabilities are the comma-separated key=value pairs and codec names that
	// follow the fixed fields, such as "Model=squeezelite", "MaxSampleRate=192000"
	// and "flc".
	Capabilities map[string]string
	Codecs       []string
}

// parseHello decodes a HELO frame. The fixed part is 10, 20 or 36 bytes; the
// capability string follows the 36-byte form.
func parseHello(d []byte) (*Hello, error) {
	if len(d) < 10 {
		return nil, fmt.Errorf("slimproto: HELO of %d bytes", len(d))
	}
	h := &Hello{DeviceID: d[0], Revision: d[1], MAC: net.HardwareAddr(append([]byte(nil), d[2:8]...)),
		Capabilities: map[string]string{}}
	if len(d) > 36 {
		for _, part := range strings.Split(string(d[36:]), ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			if k, v, ok := strings.Cut(part, "="); ok {
				h.Capabilities[k] = v
			} else {
				h.Codecs = append(h.Codecs, part)
			}
		}
	}
	return h, nil
}

// Model is the player's model name, for display.
func (h *Hello) Model() string {
	if m := h.Capabilities["ModelName"]; m != "" {
		return m
	}
	if m := h.Capabilities["Model"]; m != "" {
		return m
	}
	return "Squeezebox player"
}

// MaxSampleRate is the highest sample rate the player announces, or 0.
func (h *Hello) MaxSampleRate() int {
	n, _ := strconv.Atoi(h.Capabilities["MaxSampleRate"])
	return n
}

// codecMIME maps announced codec names to the MIME types musicd streams them as.
var codecMIME = map[string][]string{
	"flc": {"audio/flac", "audio/x-flac"},
	"mp3": {"audio/mpeg"},
	"ogg": {"audio/ogg"},
	"ogf": {"audio/ogg"},
	"aac": {"audio/aac", "audio/mp4"}, // ADTS, or AAC in M4A
	"alc": {"audio/mp4"},              // ALAC in M4A
	"pcm": {"audio/wav", "audio/x-wav", "audio/L16"},
	"aif": {"audio/aiff", "audio/x-aiff"},
}

// Formats lists the MIME types the player can play.
func (h *Hello) Formats() []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range h.Codecs {
		for _, m := range codecMIME[c] {
			if !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	return out
}

// Stat is a player's STAT report.
type Stat struct {
	Event          string // STMs, STMd, STMt, ...
	BufferSize     uint32
	BufferFullness uint32
	BytesReceived  uint64
	Jiffies        uint32
	OutputSize     uint32
	OutputFullness uint32
	ElapsedMS      uint32
	Timestamp      uint32 // echoed from strm t
}

// parseStat decodes a STAT frame (53 bytes in current players; older ones send
// less, and the missing fields stay zero).
func parseStat(d []byte) (*Stat, error) {
	if len(d) < 4 {
		return nil, errors.New("slimproto: short STAT")
	}
	s := &Stat{Event: string(d[:4])}
	be := binary.BigEndian
	if len(d) >= 15 {
		s.BufferSize, s.BufferFullness = be.Uint32(d[7:11]), be.Uint32(d[11:15])
	}
	if len(d) >= 23 {
		s.BytesReceived = be.Uint64(d[15:23])
	}
	if len(d) >= 29 {
		s.Jiffies = be.Uint32(d[25:29])
	}
	if len(d) >= 37 {
		s.OutputSize, s.OutputFullness = be.Uint32(d[29:33]), be.Uint32(d[33:37])
	}
	if len(d) >= 47 {
		s.ElapsedMS = be.Uint32(d[43:47])
	} else if len(d) >= 41 {
		s.ElapsedMS = be.Uint32(d[37:41]) * 1000
	}
	if len(d) >= 51 {
		s.Timestamp = be.Uint32(d[47:51])
	}
	return s, nil
}

// strm commands.
const (
	cmdStart   = 's'
	cmdPause   = 'p'
	cmdUnpause = 'u'
	cmdStop    = 'q'
	cmdStatus  = 't'
	cmdFlush   = 'f'
)

// strm builds a strm frame body: 24 bytes of parameters, then (for start) the HTTP
// request the player sends to fetch the audio. value is the replay gain for start
// and a time for the other commands.
func strm(cmd byte, autostart byte, format byte, value uint32, server netip.AddrPort, request string) []byte {
	b := make([]byte, 24, 24+len(request))
	b[0] = cmd
	b[1] = autostart
	b[2] = format
	copy(b[3:7], "????") // sample size, rate, channels and endianness come from the stream
	b[7] = 255           // input buffer threshold before starting, KB
	b[8] = '0'           // S/PDIF: auto
	b[9] = 0             // transition period
	b[10] = '0'          // transition: none
	binary.BigEndian.PutUint32(b[14:18], value)
	if server.IsValid() {
		binary.BigEndian.PutUint16(b[18:20], server.Port())
		ip := server.Addr().As4()
		copy(b[20:24], ip[:])
	}
	return append(b, request...)
}

// formatByte is the strm format code for a MIME type. MP4 needs the codec too:
// see streamFormat.
func formatByte(mime string) (byte, error) {
	switch strings.ToLower(mime) {
	case "audio/flac", "audio/x-flac":
		return 'f', nil
	case "audio/mpeg", "audio/mp3":
		return 'm', nil
	case "audio/ogg", "audio/vorbis":
		return 'o', nil
	case "audio/aac", "audio/aacp":
		return 'a', nil
	case "audio/wav", "audio/x-wav", "audio/aiff", "audio/x-aiff", "audio/l16":
		return 'p', nil
	}
	return 0, fmt.Errorf("slimproto: no stream format for %s", mime)
}

// streamFormat is the strm format code for a track, and the four fields after it
// as the stream needs them before any PCM format is known. An M4A file is AAC,
// with '5' (an MP4 container) as the sample size field, or ALAC.
func streamFormat(item playback.StreamItem) (byte, [4]byte, error) {
	fields := [4]byte{'?', '?', '?', '?'}
	if strings.EqualFold(item.MIME, "audio/mp4") {
		switch item.Codec {
		case "aac":
			fields[0] = '5'
			return 'a', fields, nil
		case "alac":
			return 'l', fields, nil
		}
		return 0, fields, fmt.Errorf("slimproto: no stream format for %q in MP4", item.Codec)
	}
	f, err := formatByte(item.MIME)
	return f, fields, err
}

// announced is the HELO codec name a player must list to be sent a strm format,
// for the formats that are only sent to players that list them.
func announced(format byte, fields [4]byte) string {
	switch {
	case format == 'l':
		return "alc"
	case format == 'a' && fields[0] == '5':
		return "aac"
	}
	return ""
}

// PCMFormat describes raw PCM samples for the strm fields that a stream started
// past its WAV or AIFF header needs, since the samples no longer describe themselves.
type PCMFormat struct {
	Bits      int // 8, 16, 24 or 32
	Rate      int
	Channels  int
	BigEndian bool
}

// pcmRates are the strm sample rate codes; squeezelite and other current players
// take the ones past '9'.
var pcmRates = map[int]byte{
	11025: '0', 22050: '1', 32000: '2', 44100: '3', 48000: '4', 8000: '5', 12000: '6', 16000: '7',
	24000: '8', 96000: '9', 88200: ':', 176400: ';', 192000: '<', 352800: '=', 384000: '>',
}

// fields encodes f as the strm sample size, rate, channels and endianness.
func (f PCMFormat) fields() ([4]byte, error) {
	var b [4]byte
	switch f.Bits {
	case 8, 16, 24, 32:
		b[0] = byte('0' + f.Bits/8 - 1)
	default:
		return b, fmt.Errorf("slimproto: no strm code for %d-bit PCM", f.Bits)
	}
	rate, ok := pcmRates[f.Rate]
	if !ok {
		return b, fmt.Errorf("slimproto: no strm code for %d Hz", f.Rate)
	}
	b[1] = rate
	if f.Channels != 1 && f.Channels != 2 {
		return b, fmt.Errorf("slimproto: no strm code for %d channels", f.Channels)
	}
	b[2] = byte('0' + f.Channels)
	b[3] = '1'
	if f.BigEndian {
		b[3] = '0'
	}
	return b, nil
}

// isMP4 reports whether a strm format is AAC or ALAC in an MP4 container.
func isMP4(format byte, fields [4]byte) bool {
	return format == 'l' || (format == 'a' && fields[0] == '5')
}

// resyncs reports whether a player's decoder for the strm format finds the next
// frame from any byte offset, so a seek may start the stream at an estimated one.
// AAC does only as ADTS: in MP4 its frames are found through the index at the
// start of the file.
func resyncs(format byte, fields [4]byte) bool {
	return format == 'f' || format == 'm' || (format == 'a' && !isMP4(format, fields))
}

// httpRequest is the request line and headers a player sends for a stream URL
// path, for the bytes from offset from (0 for the start) up to end (exclusive; 0
// for the end of the file).
func httpRequest(path string, from, end int64) string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "GET %s HTTP/1.0\r\n", path)
	switch {
	case end > from:
		fmt.Fprintf(&b, "Range: bytes=%d-%d\r\n", from, end-1)
	case from > 0:
		fmt.Fprintf(&b, "Range: bytes=%d-\r\n", from)
	}
	b.WriteString("\r\n")
	return b.String()
}

// maxReplayGain bounds the replay gain sent to a player (+24 dB).
const maxReplayGain = 16

// replayGain encodes a linear ReplayGain factor as the strm s field: 16.16 fixed
// point, where 0 means none. The player applies it on top of the volume from the
// moment the track starts playing, so it holds across gapless transitions.
func replayGain(gain float64) uint32 {
	if !(gain > 0) {
		return 0
	}
	return uint32(math.Round(math.Min(gain, maxReplayGain) * 65536))
}

// audg builds a volume frame body: old-style 0-128 levels, digital volume control
// on, full preamp, and the 16.16 fixed-point gain for both channels.
func audg(gain float64) []byte {
	gain = math.Max(0, math.Min(gain, 1))
	b := make([]byte, 18)
	old := uint32(math.Round(gain * 128))
	fixed := uint32(math.Round(gain * 65536))
	binary.BigEndian.PutUint32(b[0:4], old)
	binary.BigEndian.PutUint32(b[4:8], old)
	b[8] = 1
	b[9] = 255
	binary.BigEndian.PutUint32(b[10:14], fixed)
	binary.BigEndian.PutUint32(b[14:18], fixed)
	return b
}

// volumeRange is the attenuation at volume 1; 100 is 0 dB and 0 is silence.
const volumeRange = 50.0

// volumeGain maps a 0-100 volume to a linear gain on a decibel scale.
func volumeGain(pct int) float64 {
	if pct <= 0 {
		return 0
	}
	if pct >= 100 {
		return 1
	}
	db := -volumeRange * float64(100-pct) / 99
	return math.Pow(10, db/20)
}

// discoveryReply answers a discovery request. Requests and replies are "e"/"E"
// and a list of 4-byte tag, 1-byte length, value; a request tag with length 0 asks
// for that value, and a request without tags (as a WiiM sends) gets them all.
func discoveryReply(req []byte, values map[string]string) []byte {
	if len(req) == 0 || req[0] != 'e' {
		return nil
	}
	req = req[1:]
	var tags []string
	for len(req) >= 5 {
		n := int(req[4])
		if len(req) < 5+n {
			break
		}
		tags = append(tags, string(req[:4]))
		req = req[5+n:]
	}
	if len(tags) == 0 {
		tags = []string{"NAME", "IPAD", "JSON", "VERS", "UUID"}
	}
	out := []byte{'E'}
	for _, tag := range tags {
		v, ok := values[tag]
		if !ok || len(v) > 255 {
			continue
		}
		out = append(out, tag...)
		out = append(out, byte(len(v)))
		out = append(out, v...)
	}
	return out
}
