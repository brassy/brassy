package playback

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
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
func ParseStreamURL(raw string) (trackID int64, token string, seq int, ok bool) {
	u, err := url.Parse(raw)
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

func newToken() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
