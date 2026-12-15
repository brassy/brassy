// Package listenbrainz submits plays to ListenBrainz (https://listenbrainz.org).
//
// Plays are read from the play history, which every player and Subsonic app
// writes to, after a stored cursor. A play is sent once ListenBrainz accepts it,
// so plays made while ListenBrainz or the network is down are sent later.
// The API is one JSON POST with a user token, so Brassy talks to it directly
// instead of through a client library.
package listenbrainz

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/brassy/brassy/internal/store"
)

// DefaultURL is the ListenBrainz API.
const DefaultURL = "https://api.listenbrainz.org"

const (
	kvKey = "listenbrainz"
	// batchSize is how many plays go in one request; the API takes up to 1000.
	batchSize = 100
	// minListenedAt is the earliest timestamp ListenBrainz accepts (LISTEN_MINIMUM_TS).
	minListenedAt = 1033430400
	// poll is how often new plays are looked for.
	poll = 30 * time.Second
)

// pause keeps requests at most one a second, as the API asks.
const pause = time.Second

// ErrInvalidToken means ListenBrainz did not accept the user token.
var ErrInvalidToken = errors.New("ListenBrainz did not accept the token")

// Status is what the Settings page shows. The token itself is never returned.
type Status struct {
	Enabled bool   `json:"enabled"`
	User    string `json:"user,omitempty"`
	// Error is set when ListenBrainz stopped accepting the token; plays wait until
	// a new one is set.
	Error string `json:"error,omitempty"`
}

// state is stored in the kv table.
type state struct {
	Token string `json:"token"`
	User  string `json:"user"`
	// After is the last play_history id handled.
	After int64  `json:"after"`
	Error string `json:"error,omitempty"`
}

// Options configure a Service.
type Options struct {
	// URL is the API base URL; DefaultURL if empty.
	URL string
	// Version is reported as the submission client's version.
	Version string
	// HTTP is the client to use; a client with a 30 s timeout if nil.
	HTTP *http.Client
	// Poll is how often new plays are looked for; 30 s if zero.
	Poll time.Duration
	// Pause is the least time between two requests; 1 s if zero, as the API asks.
	Pause time.Duration
}

// Service submits plays in the background and keeps the token.
type Service struct {
	db   *store.DB
	log  zerolog.Logger
	opts Options
	// mu serialises changes to the stored state.
	mu   sync.Mutex
	wake chan struct{}
}

// New returns a service; Run starts submitting.
func New(db *store.DB, log zerolog.Logger, opts Options) *Service {
	if opts.URL == "" {
		opts.URL = DefaultURL
	}
	opts.URL = strings.TrimSuffix(opts.URL, "/")
	if opts.HTTP == nil {
		opts.HTTP = &http.Client{Timeout: 30 * time.Second}
	}
	if opts.Poll == 0 {
		opts.Poll = poll
	}
	if opts.Pause == 0 {
		opts.Pause = pause
	}
	return &Service{
		db: db, log: log.With().Str("component", "listenbrainz").Logger(), opts: opts,
		wake: make(chan struct{}, 1),
	}
}

func (s *Service) load(ctx context.Context) (state, error) {
	var st state
	v, err := store.GetKV(ctx, s.db.R, kvKey)
	if err != nil || v == "" {
		return st, err
	}
	return st, json.Unmarshal([]byte(v), &st)
}

func (s *Service) save(ctx context.Context, st state) error {
	if st.Token == "" {
		_, err := s.db.W.ExecContext(ctx, `DELETE FROM kv WHERE key = ?`, kvKey)
		return err
	}
	b, err := json.Marshal(st)
	if err != nil {
		return err
	}
	return store.SetKV(ctx, s.db.W, kvKey, string(b))
}

// Status reports whether plays are submitted, and as whom.
func (s *Service) Status(ctx context.Context) (Status, error) {
	st, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	return Status{Enabled: st.Token != "", User: st.User, Error: st.Error}, nil
}

// Checked is a token ListenBrainz accepted, ready for Connect.
type Checked struct {
	token, user string
}

// Check asks ListenBrainz whose token this is, without storing it, so callers
// can check it before changing anything else.
func (s *Service) Check(ctx context.Context, token string) (Checked, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return Checked{}, ErrInvalidToken
	}
	user, err := s.validate(ctx, token)
	return Checked{token: token, user: user}, err
}

// Disconnect stops submitting plays and forgets the token and the cursor, so a
// later Connect starts with the next play.
func (s *Service) Disconnect(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.save(ctx, state{})
}

// Connect stores a checked token. Plays from now on are submitted, earlier ones
// are not. After the token was refused, a new token for the same user carries on
// with the plays that waited.
func (s *Service) Connect(ctx context.Context, c Checked) (Status, error) {
	token, user := c.token, c.user
	if token == "" {
		return Status{}, ErrInvalidToken
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.load(ctx)
	if err != nil {
		return Status{}, err
	}
	st := state{Token: token, User: user, After: old.After}
	// A new account starts with the next play; the same one carries on where it stopped.
	if old.Token == "" || !strings.EqualFold(old.User, user) {
		if err := s.db.R.QueryRowContext(ctx, `SELECT IFNULL(MAX(id), 0) FROM play_history`).
			Scan(&st.After); err != nil {
			return Status{}, err
		}
	}
	if err := s.save(ctx, st); err != nil {
		return Status{}, err
	}
	s.log.Info().Str("user", user).Msg("submitting plays to ListenBrainz")
	s.Notify()
	return Status{Enabled: true, User: user}, nil
}

// Notify makes Run look for new plays now.
func (s *Service) Notify() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// validate returns the user name the token belongs to.
func (s *Service) validate(ctx context.Context, token string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.opts.URL+"/1/validate-token", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Token "+token)
	resp, err := s.opts.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("reach ListenBrainz: %w", err)
	}
	defer resp.Body.Close()
	var body struct {
		Valid    bool   `json:"valid"`
		UserName string `json:"user_name"`
	}
	// A malformed token gets a 400 rather than a 401; only rate limits and server
	// errors mean the token could not be checked.
	if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusTooManyRequests {
		return "", ErrInvalidToken
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("ListenBrainz answered %s", resp.Status)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&body); err != nil {
		return "", fmt.Errorf("read ListenBrainz answer: %w", err)
	}
	if !body.Valid || body.UserName == "" {
		return "", ErrInvalidToken
	}
	return body.UserName, nil
}

// Run submits new plays until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		wait := s.flush(ctx)
		if !t.Stop() {
			select {
			case <-t.C:
			default:
			}
		}
		t.Reset(wait)
	}
}

// flush submits waiting plays and returns how long to wait before the next try.
func (s *Service) flush(ctx context.Context) time.Duration {
	for {
		more, wait, err := s.submitBatch(ctx)
		if err != nil {
			if ctx.Err() == nil {
				s.log.Warn().Err(err).Msg("submit plays; retrying later")
			}
			return max(wait, s.opts.Poll)
		}
		if !more {
			return max(wait, s.opts.Poll)
		}
		if sleep(ctx, max(wait, s.opts.Pause)) != nil {
			return s.opts.Poll
		}
	}
}

// listen is one entry of a submit-listens payload.
type listen struct {
	ListenedAt int64         `json:"listened_at"`
	Track      trackMetadata `json:"track_metadata"`
}

type trackMetadata struct {
	Artist  string         `json:"artist_name"`
	Track   string         `json:"track_name"`
	Release string         `json:"release_name,omitempty"`
	Info    additionalInfo `json:"additional_info"`
}

type additionalInfo struct {
	MediaPlayer      string `json:"media_player"`
	Client           string `json:"submission_client"`
	ClientVersion    string `json:"submission_client_version,omitempty"`
	DurationMS       int64  `json:"duration_ms,omitempty"`
	TrackNumber      string `json:"tracknumber,omitempty"`
	RecordingMBID    string `json:"recording_mbid,omitempty"`
	ReleaseMBID      string `json:"release_mbid,omitempty"`
	ReleaseGroupMBID string `json:"release_group_mbid,omitempty"`
}

type play struct {
	id     int64
	listen listen
}

// sendable reports whether ListenBrainz would take the play at all.
func (p play) sendable() bool {
	return p.listen.Track.Artist != "" && p.listen.Track.Track != "" && p.listen.ListenedAt >= minListenedAt
}

// submitBatch sends the next plays after the cursor. more is true when a full
// batch was handled; wait is how long ListenBrainz asked to wait. The lock is
// held only to read and save the state, so Connect never waits on the network.
func (s *Service) submitBatch(ctx context.Context) (more bool, wait time.Duration, err error) {
	s.mu.Lock()
	st, err := s.load(ctx)
	s.mu.Unlock()
	if err != nil || st.Token == "" || st.Error != "" {
		return false, 0, err
	}
	plays, err := s.plays(ctx, st.After)
	if err != nil || len(plays) == 0 {
		return false, 0, err
	}
	var send []listen
	var sent play
	for _, p := range plays {
		if p.sendable() {
			send = append(send, p.listen)
			sent = p
		} else {
			s.log.Debug().Int64("play", p.id).Str("title", p.listen.Track.Track).
				Msg("play has no artist, no title or a date ListenBrainz refuses; skipping it")
		}
	}
	last := plays[len(plays)-1].id
	if len(send) > 0 {
		status, w, err := s.submit(ctx, st.Token, send)
		wait = w
		switch {
		case err != nil:
			return false, wait, err
		case status == http.StatusUnauthorized:
			return false, wait, s.advance(ctx, st, st.After, true)
		case status == http.StatusBadRequest && len(send) > 1:
			// One bad play would block the rest: send them one at a time.
			done, w, err := s.submitEach(ctx, st, plays)
			return err == nil && len(plays) == batchSize, w, errors.Join(err, s.advance(ctx, st, done, false))
		case status == http.StatusBadRequest:
			s.log.Warn().
				Int64("play", sent.id).
				Str("title", sent.listen.Track.Track).
				Msg("ListenBrainz refused a play; skipping it")
		case status != http.StatusOK:
			return false, wait, fmt.Errorf("ListenBrainz answered %d", status)
		}
	}
	return len(plays) == batchSize, wait, s.advance(ctx, st, last, false)
}

// submitEach sends plays one by one, skipping those ListenBrainz refuses. It returns
// the id of the last play handled, and the wait ListenBrainz asked for.
func (s *Service) submitEach(ctx context.Context, st state, plays []play) (done int64, wait time.Duration, err error) {
	done = st.After
	for _, p := range plays {
		if p.sendable() {
			if err := sleep(ctx, max(wait, s.opts.Pause)); err != nil {
				return done, 0, err
			}
			var status int
			status, wait, err = s.submit(ctx, st.Token, []listen{p.listen})
			switch {
			case err != nil:
				return done, wait, err
			case status == http.StatusUnauthorized:
				return done, wait, s.advance(ctx, st, done, true)
			case status == http.StatusBadRequest:
				s.log.Warn().
					Int64("play", p.id).
					Str("title", p.listen.Track.Track).
					Msg("ListenBrainz refused a play; skipping it")
			case status != http.StatusOK:
				return done, wait, fmt.Errorf("ListenBrainz answered %d", status)
			}
		}
		done = p.id
	}
	return done, wait, nil
}

// advance moves the cursor to after, or marks the token refused, unless the token
// was changed or removed while the plays were being sent.
func (s *Service) advance(ctx context.Context, sent state, after int64, refused bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	st, err := s.load(ctx)
	if err != nil || st.Token != sent.Token {
		return err
	}
	if refused {
		if st.Error != "" {
			return nil
		}
		st.Error = ErrInvalidToken.Error()
		s.log.Warn().Str("user", st.User).Msg("ListenBrainz no longer accepts the token; set a new one in Settings")
	}
	st.After = max(st.After, after)
	return s.save(ctx, st)
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// plays reads the plays after the cursor with their tags. Plays of deleted tracks
// are gone with them; plays of switched-off folders are still sent.
func (s *Service) plays(ctx context.Context, after int64) ([]play, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT h.id, h.played_at, t.title, t.artist, IFNULL(a.title, ''),
		IFNULL(t.duration_ms, 0), IFNULL(t.track_no, 0), IFNULL(t.mbid, ''), IFNULL(a.mbid, ''),
		IFNULL(a.release_group_mbid, '')
		FROM play_history h JOIN track t ON t.id = h.track_id LEFT JOIN album a ON a.id = t.album_id
		WHERE h.id > ? ORDER BY h.id LIMIT ?`, after, batchSize)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []play
	for rows.Next() {
		var p play
		var title, artist sql.NullString
		var trackNo int
		md := &p.listen.Track
		if err := rows.Scan(&p.id, &p.listen.ListenedAt, &title, &artist, &md.Release, &md.Info.DurationMS,
			&trackNo, &md.Info.RecordingMBID, &md.Info.ReleaseMBID, &md.Info.ReleaseGroupMBID); err != nil {
			return nil, err
		}
		md.Track, md.Artist = strings.TrimSpace(title.String), strings.TrimSpace(artist.String)
		md.Info.MediaPlayer, md.Info.Client, md.Info.ClientVersion = "Brassy", "Brassy", s.opts.Version
		if trackNo > 0 {
			md.Info.TrackNumber = strconv.Itoa(trackNo)
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// submit posts listens and returns the HTTP status and the wait ListenBrainz asks for.
func (s *Service) submit(ctx context.Context, token string, ls []listen) (int, time.Duration, error) {
	typ := "import"
	if len(ls) == 1 {
		typ = "single"
	}
	body, err := json.Marshal(map[string]any{"listen_type": typ, "payload": ls})
	if err != nil {
		return 0, 0, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.opts.URL+"/1/submit-listens", bytes.NewReader(body))
	if err != nil {
		return 0, 0, err
	}
	req.Header.Set("Authorization", "Token "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.opts.HTTP.Do(req)
	if err != nil {
		return 0, 0, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	var wait time.Duration
	if resp.StatusCode == http.StatusTooManyRequests || resp.Header.Get("X-RateLimit-Remaining") == "0" {
		if n, err := strconv.Atoi(resp.Header.Get("X-RateLimit-Reset-In")); err == nil && n > 0 {
			wait = time.Duration(n) * time.Second
		}
	}
	return resp.StatusCode, wait, nil
}
