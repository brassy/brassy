package soloist

import (
	"net"
	"strings"
)

// Mode says how the app reaches Soloist.
type Mode string

const (
	// ModeOff leaves Soloist alone.
	ModeOff Mode = "off"
	// ModeLaunch runs a user-installed Soloist binary on this Mac, bound to loopback.
	ModeLaunch Mode = "launch"
	// ModeConnect connects to a Soloist the user runs, on this Mac or another host.
	ModeConnect Mode = "connect"
)

// State is where the runner is, for the UI to say what to do next.
type State string

const (
	// StateOff: the mode is off.
	StateOff State = "off"
	// StateNotInstalled: launch, and the binary path is empty, missing or not executable.
	StateNotInstalled State = "not_installed"
	// StateUnsupported: launch on a Mac without a Soloist build (Intel).
	StateUnsupported State = "unsupported"
	// StateStarting: launch, the process started and the WebSocket isn't connected yet; or
	// connect, before the first dial has answered.
	StateStarting State = "starting"
	// StateUnreachable: connect, and nothing answers at the address.
	StateUnreachable State = "unreachable"
	// StateNotPaired: connected, but no account is logged in. Pick the device in the Spotify app.
	StateNotPaired State = "not_paired"
	// StateReady: logged in and not playing.
	StateReady State = "ready"
	// StatePlaying: logged in and playing.
	StatePlaying State = "playing"
	// StateExpired: launch, and Soloist exited with exitExpired. A new build is needed.
	StateExpired State = "expired"
	// StateError: repeated failures, or settings that can't work; Message says why.
	StateError State = "error"
)

// Status is the runner's state for the UI.
type Status struct {
	Mode    Mode   `json:"mode"`
	State   State  `json:"state"`
	Message string `json:"message,omitempty"`
	// DeviceName is the name Soloist reports, or the configured one until it reports.
	DeviceName string `json:"deviceName"`
	// Remote is true when a connect address isn't loopback: Soloist's WebSocket has no
	// authentication, so anyone on that network can control it.
	Remote bool `json:"remote"`
	// Snapshot is what Soloist reported; nil while not connected.
	Snapshot *Snapshot `json:"snapshot"`
}

// stateOf is the state of a connected Soloist.
func stateOf(s Snapshot) State {
	switch {
	case !s.LoggedIn:
		return StateNotPaired
	case s.Playing:
		return StatePlaying
	default:
		return StateReady
	}
}

// isRemote reports whether addr (host:port) is anything but loopback. A name other than
// localhost counts as remote, since it may resolve to a LAN address.
func isRemote(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	if strings.EqualFold(host, "localhost") {
		return false
	}
	ip := net.ParseIP(host)
	return ip == nil || !ip.IsLoopback()
}
