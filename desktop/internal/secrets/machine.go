package secrets

import (
	"context"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"time"
)

// ioregTimeout bounds reading the hardware UUID.
const ioregTimeout = 5 * time.Second

// platformUUID matches ioreg's line for the hardware UUID: "IOPlatformUUID" = "<uuid>".
var platformUUID = regexp.MustCompile(`"IOPlatformUUID" = "([0-9A-Fa-f-]+)"`)

// MachineKey derives a 32-byte key from this Mac's hardware UUID (IOPlatformUUID), with
// HKDF-SHA256. It is the same on every run on this Mac, and different on any other.
func MachineKey(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, ioregTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rd1", "-c", "IOPlatformExpertDevice").Output()
	if err != nil {
		return nil, fmt.Errorf("read the hardware UUID: %w", err)
	}
	uuid, err := parsePlatformUUID(out)
	if err != nil {
		return nil, err
	}
	return hkdf.Key(sha256.New, []byte(uuid), []byte("brassy-desktop"), "spotify.json secrets v1", 32)
}

// parsePlatformUUID returns the IOPlatformUUID in ioreg's output.
func parsePlatformUUID(out []byte) (string, error) {
	m := platformUUID.FindSubmatch(out)
	if m == nil {
		return "", errors.New("no IOPlatformUUID in ioreg's output")
	}
	return string(m[1]), nil
}
