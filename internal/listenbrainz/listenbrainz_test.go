package listenbrainz

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/store"
)

// fakeLB is a ListenBrainz API that accepts the token "good".
type fakeLB struct {
	mu sync.Mutex
	// status, if set, answers the next submissions instead of 200.
	status []int
	// refuse makes a single listen with this track name a 400.
	refuse string
	got    []submission
}

type submission struct {
	Type    string   `json:"listen_type"`
	Payload []listen `json:"payload"`
}

func (f *fakeLB) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") == "Token malformed" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Header.Get("Authorization") != "Token good" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code": 401, "error": "Invalid authorization token."}`))
		return
	}
	switch r.URL.Path {
	case "/1/validate-token":
		_, _ = w.Write([]byte(`{"code": 200, "message": "Token valid.", "valid": true, "user_name": "tester"}`))
	case "/1/submit-listens":
		var sub submission
		if err := json.NewDecoder(r.Body).Decode(&sub); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(f.status) > 0 {
			st := f.status[0]
			f.status = f.status[1:]
			w.WriteHeader(st)
			return
		}
		for _, l := range sub.Payload {
			if l.Track.Track == f.refuse {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		f.got = append(f.got, sub)
		_, _ = w.Write([]byte(`{"status": "ok"}`))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// sent returns the track names received, in order.
func (f *fakeLB) sent() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, s := range f.got {
		for _, l := range s.Payload {
			out = append(out, l.Track.Track)
		}
	}
	return out
}

func setup(t *testing.T) (*Service, *fakeLB, func(title string)) {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.W.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO library_root(id, path, name) VALUES (1, '/m', 'm')`)
	exec(`INSERT INTO album(id, title, sort_title, album_artist, group_key, mbid, added_at, updated_at)
		VALUES (1, 'Record', 'Record', 'Band', 'k', 'rel-mbid', 0, 0)`)
	n := 0
	play := func(title string) {
		t.Helper()
		n++
		exec(`INSERT INTO track(id, root_id, path, rel_dir, size, mtime, album_id, title, artist, track_no, duration_ms,
			codec, container, mime, lossless, mbid, added_at, updated_at)
			VALUES (?, 1, ?, '', 1, 0, 1, ?, 'Band', ?, 61000, 'flac', 'flac', 'audio/flac', 1, 'rec-mbid', 0, 0)`,
			n, filepath.Join("/m", title+".flac"), title, n)
		exec(`INSERT INTO play_history(track_id, played_at) VALUES (?, ?)`, n, 1700000000+n)
	}
	fake := &fakeLB{}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	return New(db, zerolog.Nop(), Options{URL: srv.URL, Version: "1.2.3", Pause: time.Millisecond}), fake, play
}

func TestSubmit(t *testing.T) {
	ctx := context.Background()
	s, fake, play := setup(t)
	play("before")

	connect := func(token string) (Status, error) {
		c, err := s.Check(ctx, token)
		if err != nil {
			return Status{}, err
		}
		return s.Connect(ctx, c)
	}
	for _, token := range []string{"bad", "malformed", " "} {
		if _, err := connect(token); !errors.Is(err, ErrInvalidToken) {
			t.Fatalf("token %q: %v", token, err)
		}
	}
	st, err := connect(" good ")
	if err != nil || !st.Enabled || st.User != "tester" {
		t.Fatalf("connect: %+v, %v", st, err)
	}
	play("one")
	play("two")
	s.flush(ctx)
	if got := fake.sent(); len(got) != 2 || got[0] != "one" || got[1] != "two" {
		t.Fatalf("sent %v, want the plays after connecting", got)
	}
	sub := fake.got[0]
	l := sub.Payload[0]
	if sub.Type != "import" || l.ListenedAt != 1700000002 || l.Track.Artist != "Band" || l.Track.Release != "Record" ||
		l.Track.Info.DurationMS != 61000 || l.Track.Info.TrackNumber != "2" || l.Track.Info.RecordingMBID != "rec-mbid" ||
		l.Track.Info.ReleaseMBID != "rel-mbid" || l.Track.Info.Client != "musicd" || l.Track.Info.ClientVersion != "1.2.3" {
		t.Errorf("submission: %+v", sub)
	}

	// Sent plays are not sent again; a failed submission is retried.
	fake.status = []int{http.StatusServiceUnavailable}
	play("three")
	s.flush(ctx)
	s.flush(ctx)
	if got := fake.sent(); len(got) != 3 || got[2] != "three" || fake.got[1].Type != "single" {
		t.Fatalf("after a retry: %v", got)
	}

	// A play ListenBrainz refuses is skipped, and the others still go.
	fake.refuse = "bad"
	play("four")
	play("bad")
	play("five")
	s.flush(ctx)
	if got := fake.sent(); len(got) != 5 || got[3] != "four" || got[4] != "five" {
		t.Fatalf("after a refused play: %v", got)
	}

	// A revoked token stops submitting until a new one is set.
	fake.status = []int{http.StatusUnauthorized}
	play("six")
	s.flush(ctx)
	if st, _ := s.Status(ctx); !st.Enabled || st.Error == "" {
		t.Errorf("after 401: %+v", st)
	}
	s.flush(ctx)
	if got := fake.sent(); len(got) != 5 {
		t.Fatalf("sent with a revoked token: %v", got)
	}
	if _, err := connect("good"); err != nil {
		t.Fatal(err)
	}
	s.flush(ctx)
	if got := fake.sent(); len(got) != 6 || got[5] != "six" {
		t.Errorf("reconnecting the same user carries on: %v", got)
	}

	if err := s.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if st, err := s.Status(ctx); err != nil || st.Enabled {
		t.Errorf("disconnect: %+v, %v", st, err)
	}
	play("seven")
	s.flush(ctx)
	if got := fake.sent(); len(got) != 6 {
		t.Errorf("sent while off: %v", got)
	}
}
