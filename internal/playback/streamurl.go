package playback

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"html"
	"net/url"
	"strconv"
	"strings"
)

// StreamURL builds the URL a player fetches. The token identifies the session and
// seq the queue entry, so a renderer's CurrentTrackURI maps back to a queue item
// without ambiguity, even when the same track is queued twice.
func StreamURL(base string, trackID int64, token string, seq int) string {
	return fmt.Sprintf("%s/stream/%d?s=%s&n=%d", strings.TrimSuffix(base, "/"), trackID, token, seq)
}

// ParseStreamURL extracts the track id, session token and sequence number from a stream URL.
// It tolerates renderers that report the URL with XML entities left in ("&amp;").
func ParseStreamURL(raw string) (trackID int64, token string, seq int, ok bool) {
	u, err := url.Parse(html.UnescapeString(strings.TrimSpace(raw)))
	if err != nil {
		return 0, "", 0, false
	}
	rest, found := strings.CutPrefix(u.Path, "/stream/")
	if !found {
		return 0, "", 0, false
	}
	trackID, err = strconv.ParseInt(rest, 10, 64)
	if err != nil {
		return 0, "", 0, false
	}
	q := u.Query()
	seq, _ = strconv.Atoi(q.Get("n"))
	return trackID, q.Get("s"), seq, true
}

// SameStream reports whether two stream URLs refer to the same queue entry. Renderers
// do not always echo the URL byte for byte (escaping, host spelling), so stream URLs
// are compared by track id, token and sequence number.
func SameStream(a, b string) bool {
	if a == b {
		return true
	}
	ida, ta, sa, oka := ParseStreamURL(a)
	idb, tb, sb, okb := ParseStreamURL(b)
	return oka && okb && ida == idb && ta == tb && sa == sb
}

// hasScheme reports whether s looks like a URI ("scheme:...").
func hasScheme(s string) bool {
	u, err := url.Parse(strings.TrimSpace(s))
	return err == nil && u.Scheme != ""
}

func newToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
