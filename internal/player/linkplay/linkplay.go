// Package linkplay is a small client for the HTTP API of LinkPlay-based
// streamers such as the WiiM Pro. The API is unofficial; it is used only to
// enrich UPnP renderers, and every call is allowed to fail.
package linkplay

import (
	"context"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

var vendorRe = regexp.MustCompile(`(?i)linkplay|wiim`)

// Matches reports whether a UPnP manufacturer or model string looks like a LinkPlay device.
func Matches(manufacturer, model string) bool {
	return vendorRe.MatchString(manufacturer) || vendorRe.MatchString(model)
}

// Client talks to one device.
type Client struct {
	host   string
	client *http.Client

	mu     sync.Mutex
	scheme string // "https" or "http" once one has worked
}

// New returns a client for the device at host (an IP address).
func New(host string) *Client {
	tr := &http.Transport{
		// LinkPlay devices serve HTTPS with a self-signed certificate on the LAN.
		TLSClientConfig:     &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // see above
		MaxIdleConnsPerHost: 2,
		IdleConnTimeout:     30 * time.Second,
	}
	return &Client{host: host, client: &http.Client{Transport: tr, Timeout: 3 * time.Second}}
}

// Command runs a raw API command and returns the response body.
func (c *Client) Command(ctx context.Context, cmd string) ([]byte, error) {
	c.mu.Lock()
	schemes := []string{"https", "http"}
	if c.scheme == "http" {
		schemes = []string{"http", "https"}
	}
	c.mu.Unlock()
	var lastErr error
	for _, scheme := range schemes {
		u := fmt.Sprintf("%s://%s/httpapi.asp?command=%s", scheme, c.host, url.QueryEscape(cmd))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			lastErr = err
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
		resp.Body.Close()
		if err != nil {
			lastErr = err
			continue
		}
		if resp.StatusCode != http.StatusOK {
			lastErr = fmt.Errorf("linkplay %s: HTTP %d", cmd, resp.StatusCode)
			continue
		}
		c.mu.Lock()
		c.scheme = scheme
		c.mu.Unlock()
		return body, nil
	}
	return nil, lastErr
}

// DeviceInfo is the subset of getStatusEx that Brassy uses.
type DeviceInfo struct {
	Name     string `json:"DeviceName"`
	Firmware string `json:"firmware"`
	Project  string `json:"project"`
	UUID     string `json:"uuid"`
}

// StatusEx returns device information.
func (c *Client) StatusEx(ctx context.Context) (*DeviceInfo, error) {
	b, err := c.Command(ctx, "getStatusEx")
	if err != nil {
		return nil, err
	}
	var d DeviceInfo
	if err := json.Unmarshal(b, &d); err != nil {
		return nil, fmt.Errorf("linkplay getStatusEx: %w", err)
	}
	return &d, nil
}

// PlayerStatus is the subset of getPlayerStatus that Brassy uses.
type PlayerStatus struct {
	Mode    int
	Status  string // play | pause | stop | load
	Volume  int
	Muted   bool
	Title   string
	Artist  string
	PosMS   int64
	TotalMS int64
}

// Input modes reported in getPlayerStatus "mode" that mean another source owns the
// player. The values come from community documentation and are to be verified on hardware.
var otherSourceModes = map[int]string{
	1: "AirPlay", 31: "Spotify Connect", 32: "TIDAL Connect", 40: "line in", 41: "Bluetooth",
	43: "optical", 45: "coaxial", 49: "HDMI",
}

// OtherSource returns the name of the non-network input in use, or "".
func (s PlayerStatus) OtherSource() string { return otherSourceModes[s.Mode] }

// PlayerStatus returns the current player state.
func (c *Client) PlayerStatus(ctx context.Context) (*PlayerStatus, error) {
	b, err := c.Command(ctx, "getPlayerStatus")
	if err != nil {
		return nil, err
	}
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("linkplay getPlayerStatus: %w", err)
	}
	st := &PlayerStatus{
		Mode: atoi(raw["mode"]), Status: str(raw["status"]), Volume: atoi(raw["vol"]), Muted: atoi(raw["mute"]) == 1,
		Title: hexText(str(raw["Title"])), Artist: hexText(str(raw["Artist"])),
		PosMS: int64(atoi(raw["curpos"])), TotalMS: int64(atoi(raw["totlen"])),
	}
	return st, nil
}

// SetVolume sets the volume (0-100).
func (c *Client) SetVolume(ctx context.Context, pct int) error {
	if pct < 0 || pct > 100 {
		return errors.New("volume out of range")
	}
	_, err := c.Command(ctx, "setPlayerCmd:vol:"+strconv.Itoa(pct))
	return err
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func atoi(v any) int {
	switch x := v.(type) {
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(x))
		return n
	case float64:
		return int(x)
	}
	return 0
}

// hexText decodes the hex-encoded UTF-8 strings used for titles; other input is returned as is.
func hexText(s string) string {
	if s == "" || len(s)%2 != 0 {
		return s
	}
	b, err := hex.DecodeString(s)
	if err != nil {
		return s
	}
	return string(b)
}
