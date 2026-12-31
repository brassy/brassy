package playback

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"sort"
	"time"

	"github.com/brassy/brassy/internal/events"
	"github.com/brassy/brassy/internal/library"
)

// SetMode changes shuffle and/or repeat.
func (s *Session) SetMode(ctx context.Context, shuffle *bool, repeat *string) error {
	return s.do(ctx, func() error {
		if repeat != nil {
			switch *repeat {
			case RepeatOff, RepeatOne, RepeatAll:
				s.repeat = *repeat
			default:
				return fmt.Errorf("%w: repeat must be off, one or all", ErrBadIndex)
			}
		}
		if shuffle != nil && *shuffle != s.shuffle {
			s.shuffle = *shuffle
			if s.shuffle {
				s.shuffleUpcoming(s.cur + 1)
			} else {
				s.unshuffle()
			}
			s.queueChanged()
		}
		s.dirtyState = true
		s.preloadNext()
		s.publish()
		return nil
	})
}

// shuffleUpcoming shuffles queue[from:].
func (s *Session) shuffleUpcoming(from int) {
	from = max(from, 0)
	up := s.queue[from:]
	rand.Shuffle(len(up), func(i, j int) { up[i], up[j] = up[j], up[i] })
}

// unshuffle restores the original order and keeps the current track current.
func (s *Session) unshuffle() {
	var curItem *QueueItem
	if s.cur >= 0 && s.cur < len(s.queue) {
		it := s.queue[s.cur]
		curItem = &it
	}
	sort.SliceStable(s.queue, func(i, j int) bool { return s.queue[i].Orig < s.queue[j].Orig })
	if curItem != nil {
		for i, it := range s.queue {
			if it == *curItem {
				s.cur = i
				break
			}
		}
	}
	s.renumber()
}

func (s *Session) renumber() {
	for i := range s.queue {
		s.queue[i].Orig = i
	}
}

func (s *Session) maxOrig() int {
	m := -1
	for _, it := range s.queue {
		m = max(m, it.Orig)
	}
	return m
}

func (s *Session) queueChanged() {
	s.version++
	s.dirtyQueue = true
	s.dirtyState = true
	if s.svc.bus != nil {
		s.svc.bus.Publish(events.Event{
			Type: events.QueueChanged, Key: events.QueueChanged + ":" + s.id, Device: s.id,
			Data: map[string]any{"deviceId": s.id, "version": s.version},
		})
	}
}

// Enqueue adds tracks. With play set, playback starts at startIndex (replace) or
// at the first added track (append, next).
func (s *Session) Enqueue(ctx context.Context, ids []int64, mode string, play bool, startIndex int) error {
	return s.do(ctx, func() error {
		if len(ids) == 0 {
			return ErrEmptyQueue
		}
		var playAt int
		switch mode {
		case ModeReplace, "":
			playAt = s.replaceQueue(ids, play, startIndex)
		case ModeAppend:
			playAt = s.appendQueue(ids)
		case ModeNext:
			playAt = s.insertNext(ids)
		default:
			return fmt.Errorf("%w: mode must be replace, append or next", ErrBadIndex)
		}
		s.queueChanged()
		if play {
			if s.player == nil {
				s.publish()
				return ErrOffline
			}
			return s.playFrom(playAt)
		}
		s.preloadNext()
		s.publish()
		return nil
	})
}

// replaceQueue makes ids the queue, stopping the player unless play, and returns the start index.
func (s *Session) replaceQueue(ids []int64, play bool, startIndex int) int {
	if startIndex < 0 || startIndex >= len(ids) {
		startIndex = 0
	}
	if s.player != nil && (s.state == StatePlaying || s.state == StatePaused || s.state == StateLoading) &&
		!play {
		s.expectStop = true
		c, cancel := s.playerCtx()
		_ = s.player.Stop(c)
		cancel()
		s.state = StateStopped
	}
	s.queue = make([]QueueItem, len(ids))
	for i, id := range ids {
		s.queue[i] = QueueItem{TrackID: id, Orig: i}
	}
	if s.shuffle {
		s.queue[0], s.queue[startIndex] = s.queue[startIndex], s.queue[0]
		s.shuffleUpcoming(1)
		startIndex = 0
	}
	s.cur = startIndex
	s.pos = 0
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	return startIndex
}

// appendQueue adds ids at the end of the queue and returns the index of the first.
func (s *Session) appendQueue(ids []int64) int {
	base := s.maxOrig() + 1
	at := len(s.queue)
	for i, id := range ids {
		s.queue = append(s.queue, QueueItem{TrackID: id, Orig: base + i})
	}
	if s.cur < 0 {
		s.cur = at
	}
	return at
}

// insertNext adds ids after the current entry and returns the index of the first.
func (s *Session) insertNext(ids []int64) int {
	at := s.cur + 1
	if s.cur < 0 {
		at = 0
	}
	items := make([]QueueItem, len(ids))
	base := s.maxOrig() + 1
	for i, id := range ids {
		items[i] = QueueItem{TrackID: id, Orig: base + i}
	}
	s.queue = slices.Insert(s.queue, at, items...)
	if !s.shuffle {
		s.renumber()
	}
	if s.cur < 0 {
		s.cur = 0
	}
	return at
}

// Move moves the item at from to to.
func (s *Session) Move(ctx context.Context, from, to int) error {
	return s.do(ctx, func() error {
		n := len(s.queue)
		if from < 0 || from >= n || to < 0 || to >= n {
			return ErrBadIndex
		}
		it := s.queue[from]
		s.queue = append(s.queue[:from], s.queue[from+1:]...)
		s.queue = append(s.queue[:to], append([]QueueItem{it}, s.queue[to:]...)...)
		switch {
		case s.cur == from:
			s.cur = to
		case from < s.cur && to >= s.cur:
			s.cur--
		case from > s.cur && to <= s.cur:
			s.cur++
		}
		if !s.shuffle {
			s.renumber()
		}
		s.queueChanged()
		s.preloadNext()
		s.publish()
		return nil
	})
}

// Remove deletes the items at the given positions.
func (s *Session) Remove(ctx context.Context, positions []int) error {
	return s.do(ctx, func() error {
		drop := map[int]bool{}
		for _, p := range positions {
			if p < 0 || p >= len(s.queue) {
				return ErrBadIndex
			}
			drop[p] = true
		}
		removedCurrent := drop[s.cur]
		s.queue, s.cur = keepItems(s.queue, s.cur, drop)
		if !s.shuffle {
			s.renumber()
		}
		s.queueChanged()
		if removedCurrent {
			if played, err := s.currentRemoved(); played {
				return err
			}
		}
		s.preloadNext()
		s.publish()
		return nil
	})
}

// keepItems drops items and returns the new cur; a dropped cur passes to the item that followed.
func keepItems(queue []QueueItem, cur int, drop map[int]bool) ([]QueueItem, int) {
	kept := make([]QueueItem, 0, len(queue))
	newCur := -1
	for i, it := range queue {
		if drop[i] {
			continue
		}
		if i == cur {
			newCur = len(kept)
		}
		kept = append(kept, it)
	}
	if drop[cur] {
		newCur = 0
		for i := range cur {
			if !drop[i] {
				newCur++
			}
		}
		if newCur >= len(kept) {
			newCur = len(kept) - 1
		}
	}
	return kept, newCur
}

// currentRemoved plays the new current entry if the player was playing, or stops;
// played means playFrom ran and its err is final.
func (s *Session) currentRemoved() (played bool, err error) {
	active := s.player != nil && (s.state == StatePlaying || s.state == StateLoading)
	if active && s.cur >= 0 {
		// The removal stands even when nothing left can be played;
		// playFrom has then stopped playback.
		if err := s.playFrom(s.cur); !errors.Is(err, errNothingPlayable) {
			return true, err
		}
		return true, nil
	}
	if s.player != nil && s.curURL != "" {
		s.expectStop = true
		c, cancel := s.playerCtx()
		_ = s.player.Stop(c)
		cancel()
	}
	s.state = StateStopped
	s.curURL, s.nextURL, s.nextPos = "", "", -1
	return false, nil
}

// Clear empties the queue and stops playback.
func (s *Session) Clear(ctx context.Context) error {
	return s.do(ctx, func() error {
		if s.player != nil && s.curURL != "" && s.state != StateStopped {
			s.expectStop = true
			c, cancel := s.playerCtx()
			_ = s.player.Stop(c)
			cancel()
		}
		s.queue = nil
		s.cur = -1
		s.state = StateStopped
		s.pos = 0
		s.curURL, s.nextURL, s.nextPos = "", "", -1
		s.queueChanged()
		s.publish()
		return nil
	})
}

// QueuePage is a page of queue items.
type QueuePage struct {
	Items   []QueueEntry `json:"items"`
	Next    *string      `json:"next"`
	Total   int          `json:"total"`
	Version int64        `json:"version"`
	Index   int          `json:"index"`
}

// QueueEntry is one queue row.
type QueueEntry struct {
	Position int           `json:"position"`
	Track    library.Track `json:"track"`
}

// Queue returns a page of the queue.
func (s *Session) Queue(ctx context.Context, offset, limit int) (QueuePage, error) {
	var ids []int64
	var total, cur int
	var version int64
	err := s.do(ctx, func() error {
		total = len(s.queue)
		cur = s.cur
		version = s.version
		end := min(offset+limit, total)
		for i := offset; i < end; i++ {
			ids = append(ids, s.queue[i].TrackID)
		}
		return nil
	})
	if err != nil {
		return QueuePage{}, err
	}
	page := QueuePage{Items: []QueueEntry{}, Total: total, Version: version, Index: cur}
	tracks, err := s.svc.lib.Tracks(ctx, uniqueIDs(ids))
	if err != nil {
		return QueuePage{}, err
	}
	byID := map[int64]library.Track{}
	for _, t := range tracks {
		byID[t.ID] = t
	}
	for i, id := range ids {
		t, ok := byID[id]
		if !ok {
			t = library.Track{ID: id, Title: "(missing track)"}
		}
		page.Items = append(page.Items, QueueEntry{Position: offset + i, Track: t})
	}
	if offset+len(ids) < total {
		c := library.EncodeCursor(offset + len(ids))
		page.Next = &c
	}
	return page, nil
}

// TrackIDs returns the whole queue, the current index and position.
func (s *Session) TrackIDs(ctx context.Context) (ids []int64, cur int, pos time.Duration, err error) {
	err = s.do(ctx, func() error {
		for _, it := range s.queue {
			ids = append(ids, it.TrackID)
		}
		cur = s.cur
		pos = s.position()
		return nil
	})
	return ids, cur, pos, err
}

func uniqueIDs(ids []int64) []int64 {
	seen := map[int64]bool{}
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
