package playback

import (
	"context"
	"database/sql"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/rs/zerolog"

	"github.com/tallica/music-server/internal/events"
	"github.com/tallica/music-server/internal/library"
	"github.com/tallica/music-server/internal/store"
)

// Service owns every playback session.
type Service struct {
	ctx     context.Context
	db      *store.DB
	lib     *library.Service
	reg     *Registry
	bus     *events.Bus
	log     zerolog.Logger
	baseURL func(PlayerInfo) string

	mu       sync.Mutex
	sessions map[string]*Session
	wg       sync.WaitGroup
}

// NewService creates the playback service. baseURL returns the scheme, host and
// port that the given player can reach this server at (for stream and art URLs).
// Sessions stop when ctx is cancelled; call Wait to let them persist their state.
func NewService(ctx context.Context, db *store.DB, lib *library.Service, reg *Registry, bus *events.Bus,
	log zerolog.Logger, baseURL func(PlayerInfo) string) *Service {
	s := &Service{ctx: ctx, db: db, lib: lib, reg: reg, bus: bus, log: log.With().Str("component", "playback").Logger(),
		baseURL: baseURL, sessions: map[string]*Session{}}
	reg.OnChange(func(id string, p Player) {
		s.mu.Lock()
		sess, ok := s.sessions[id]
		s.mu.Unlock()
		if !ok {
			if p == nil {
				return
			}
			var err error
			if sess, err = s.Session(id); err != nil {
				return
			}
			return // Session attached the player already
		}
		go func() {
			_ = sess.do(s.ctx, func() error { sess.attach(p); return nil })
		}()
	})
	return s
}

// Registry returns the device registry.
func (s *Service) Registry() *Registry { return s.reg }

// Wait blocks until every session actor has stopped (after ctx is cancelled).
func (s *Service) Wait() { s.wg.Wait() }

func (s *Service) start(sess *Session) {
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		sess.run(s.ctx)
	}()
}

// Session returns the session for a device, creating it if the device is known.
func (s *Service) Session(id string) (*Session, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[id]; ok {
		return sess, nil
	}
	if _, ok := s.reg.Get(id); !ok {
		return nil, fmt.Errorf("%w: %s", ErrNoDevice, id)
	}
	sess := newSession(s, id)
	if p := s.reg.Player(id); p != nil {
		sess.attach(p)
	}
	s.sessions[id] = sess
	s.start(sess)
	return sess, nil
}

// Snapshots returns the state of every session.
func (s *Service) Snapshots() []Snapshot {
	s.mu.Lock()
	out := make([]Snapshot, 0, len(s.sessions))
	for _, sess := range s.sessions {
		out = append(out, sess.Snapshot())
	}
	s.mu.Unlock()
	sort.Slice(out, func(i, j int) bool { return out[i].DeviceID < out[j].DeviceID })
	return out
}

// Restore loads persisted sessions. They come back paused and are never auto-played.
func (s *Service) Restore(ctx context.Context) error {
	rows, err := s.db.R.QueryContext(ctx, `SELECT device_id, current_index, position_ms, shuffle, repeat,
		stream_token, stream_seq FROM session`)
	if err != nil {
		return err
	}
	type row struct {
		id string
		st persistedState
	}
	var list []row
	for rows.Next() {
		var r row
		var posMS int64
		if err := rows.Scan(&r.id, &r.st.cur, &posMS, &r.st.shuffle, &r.st.repeat, &r.st.token, &r.st.seq); err != nil {
			rows.Close()
			return err
		}
		r.st.pos = time.Duration(posMS) * time.Millisecond
		list = append(list, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range list {
		queue, err := s.loadQueue(ctx, r.id)
		if err != nil {
			return err
		}
		r.st.pos = s.validPosition(ctx, r.st, queue)
		s.mu.Lock()
		if _, exists := s.sessions[r.id]; exists {
			s.mu.Unlock()
			continue
		}
		sess := newSession(s, r.id)
		sess.restore(r.st, queue)
		if p := s.reg.Player(r.id); p != nil {
			sess.attach(p)
		}
		s.sessions[r.id] = sess
		s.start(sess)
		s.mu.Unlock()
		s.log.Debug().Str("device", r.id).Int("queue", len(queue)).Msg("restored session")
	}
	return nil
}

// validPosition returns the saved position, or 0 when it is at or past the end of
// the current track: such a position cannot be resumed (it was left by a bug that
// copied another track's position), and would show the track as finished.
func (s *Service) validPosition(ctx context.Context, st persistedState, queue []QueueItem) time.Duration {
	if st.pos <= 0 || st.cur < 0 || st.cur >= len(queue) {
		return st.pos
	}
	t, err := s.lib.Track(ctx, queue[st.cur].TrackID)
	if err != nil || t.DurationMS <= 0 {
		return st.pos
	}
	if st.pos >= time.Duration(t.DurationMS)*time.Millisecond {
		return 0
	}
	return st.pos
}

func (s *Service) loadQueue(ctx context.Context, id string) ([]QueueItem, error) {
	rows, err := s.db.R.QueryContext(ctx, `SELECT track_id, IFNULL(shuffle_pos, position) FROM queue_item
		WHERE device_id = ? ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var q []QueueItem
	for rows.Next() {
		var it QueueItem
		if err := rows.Scan(&it.TrackID, &it.Orig); err != nil {
			return nil, err
		}
		q = append(q, it)
	}
	return q, rows.Err()
}

func (s *Service) saveSession(id string, st persistedState, queue []QueueItem, writeQueue bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return s.db.InTx(ctx, func(tx *sql.Tx) error {
		ok, err := lookupDeviceRow(ctx, tx, id)
		if err != nil || !ok {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO session(device_id, current_index, position_ms, shuffle, repeat,
			stream_token, stream_seq, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(device_id) DO UPDATE SET current_index = excluded.current_index,
			position_ms = excluded.position_ms, shuffle = excluded.shuffle, repeat = excluded.repeat,
			stream_token = excluded.stream_token, stream_seq = excluded.stream_seq,
			updated_at = excluded.updated_at`,
			id, st.cur, st.pos.Milliseconds(), st.shuffle, st.repeat, st.token, st.seq, time.Now().Unix()); err != nil {
			return err
		}
		if !writeQueue {
			return nil
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM queue_item WHERE device_id = ?`, id); err != nil {
			return err
		}
		stmt, err := tx.PrepareContext(ctx, `INSERT INTO queue_item(device_id, position, track_id, shuffle_pos)
			SELECT ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM track WHERE id = ?)`)
		if err != nil {
			return err
		}
		defer stmt.Close()
		for i, it := range queue {
			if _, err := stmt.ExecContext(ctx, id, i, it.TrackID, it.Orig, it.TrackID); err != nil {
				return err
			}
		}
		return nil
	})
}

// recordPlay logs a play in the history and the track statistics.
func (s *Service) recordPlay(trackID int64, deviceID string) {
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		now := time.Now().Unix()
		err := s.db.InTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, `INSERT INTO play_history(track_id, device_id, played_at)
				SELECT ?, ?, ? WHERE EXISTS (SELECT 1 FROM track WHERE id = ?)`, trackID, deviceID, now, trackID); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, `INSERT INTO track_stats(track_id, play_count, last_played)
				SELECT ?, 1, ? WHERE EXISTS (SELECT 1 FROM track WHERE id = ?)
				ON CONFLICT(track_id) DO UPDATE SET play_count = play_count + 1, last_played = excluded.last_played`,
				trackID, now, trackID)
			return err
		})
		if err != nil {
			s.log.Warn().Err(err).Msg("record play")
		}
	}()
}

// streamItem builds what a player needs to play a track.
func (s *Service) streamItem(info PlayerInfo, t library.Track, token string, seq int) StreamItem {
	base := ""
	if s.baseURL != nil {
		base = s.baseURL(info)
	}
	meta := TrackMeta{
		Title: t.Title, Artist: t.Artist, Album: t.Album, AlbumArtist: t.AlbumArtist, TrackNo: t.TrackNo,
		DiscNo: t.DiscNo, Year: t.Year, AlbumID: t.AlbumID, SampleRate: t.SampleRate, BitDepth: t.BitDepth,
		Channels: t.Channels, Bitrate: t.Bitrate, Size: t.Size,
	}
	if len(t.Genres) > 0 {
		meta.Genre = t.Genres[0]
	}
	if t.Artwork != nil {
		meta.ArtURL = fmt.Sprintf("%s/art/%d?size=600", base, t.Artwork.ID)
	}
	return StreamItem{
		TrackID: t.ID, URL: StreamURL(base, t.ID, token, seq), MIME: t.MIME, Meta: meta,
		Duration: time.Duration(t.DurationMS) * time.Millisecond,
	}
}

// Transfer moves the queue and position from one player to another and starts
// playback there if that player is online, whether or not the source was playing
// at that moment (it may have paused because its browser tab reloaded).
func (s *Service) Transfer(ctx context.Context, from, to string) error {
	if from == to {
		return nil
	}
	src, err := s.Session(from)
	if err != nil {
		return err
	}
	dst, err := s.Session(to)
	if err != nil {
		return err
	}
	var ids []int64
	var cur int
	var pos time.Duration
	var shuffle bool
	var repeat string
	err = src.do(ctx, func() error {
		for _, it := range src.queue {
			ids = append(ids, it.TrackID)
		}
		cur, pos, shuffle, repeat = src.cur, src.position(), src.shuffle, src.repeat
		if src.player != nil && src.curURL != "" && src.state != StateStopped {
			src.expectStop = true
			c, cancel := src.playerCtx()
			_ = src.player.Stop(c)
			cancel()
			src.state = StateStopped
			src.pos = pos
			src.curURL, src.nextURL, src.nextPos = "", "", -1
			src.publish()
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(ids) == 0 {
		return ErrEmptyQueue
	}
	return dst.do(ctx, func() error {
		dst.queue = make([]QueueItem, len(ids))
		for i, id := range ids {
			dst.queue[i] = QueueItem{TrackID: id, Orig: i}
		}
		dst.shuffle, dst.repeat = shuffle, repeat
		dst.cur = max(cur, 0)
		dst.pos = pos
		dst.queueChanged()
		if dst.player == nil {
			dst.state = StatePaused
			dst.publish()
			return nil
		}
		return dst.loadFrom(dst.cur, pos)
	})
}
