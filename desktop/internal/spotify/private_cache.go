package spotify

import (
	"context"
	"errors"
	"maps"
	"time"

	"github.com/rs/zerolog/log"
)

// How long an answer of the private API is kept, so that reloads and reopened pages send nothing.
const (
	privateAnswerTTL = 30 * time.Minute
	privateErrorTTL  = 5 * time.Minute
)

// privateCache limits what is sent to the private API: one request at a time, none for an answer
// or a failure it still keeps, and none at all until a 429's Retry-After has passed.
type privateCache struct {
	slot chan struct{}
	now  func() time.Time
	// The rest is used while holding the slot.
	entries   map[privateKey]privateEntry
	heldUntil time.Time
}

// privateKey names an answer: what was asked, by the sign-in gen.
type privateKey struct {
	gen  uint64
	what string
}

type privateEntry struct {
	value any
	err   error
	until time.Time
}

func newPrivateCache() *privateCache {
	return &privateCache{
		slot: make(chan struct{}, 1), now: time.Now, entries: map[privateKey]privateEntry{},
	}
}

// get returns the kept answer for key, or fetch's within commandTimeout. The caller must not change
// the answer.
func (c *privateCache) get(
	ctx context.Context,
	key privateKey,
	fetch func(context.Context) (any, error),
) (any, error) {
	select {
	case c.slot <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-c.slot }()
	now := c.now()
	if e, ok := c.entries[key]; ok && now.Before(e.until) {
		return e.value, e.err
	}
	if d := c.heldUntil.Sub(now); d > 0 {
		return nil, &RateLimitError{RetryAfter: d}
	}
	fetchCtx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	value, err := fetch(fetchCtx)
	if ctx.Err() != nil {
		return value, err
	}
	now = c.now()
	maps.DeleteFunc(c.entries, func(_ privateKey, e privateEntry) bool { return !now.Before(e.until) })
	var rl *RateLimitError
	switch {
	case errors.As(err, &rl):
		c.heldUntil = now.Add(rl.RetryAfter)
	case err != nil:
		c.entries[key] = privateEntry{err: err, until: now.Add(privateErrorTTL)}
	default:
		c.entries[key] = privateEntry{value: value, until: now.Add(privateAnswerTTL)}
	}
	if err != nil {
		log.Warn().Err(err).Str("asked", key.what).Msg("spotify: private API")
	}
	return value, err
}

// askPrivate returns what fetch reads from the private API, through the cache, or why there is
// nothing.
func askPrivate[T any](
	ctx context.Context,
	s *Service,
	what string,
	fetch func(ctx context.Context, addr, token string) (T, error),
) (out T, unavailable string) {
	a, unavailable := s.privateAccess()
	if unavailable != "" {
		return out, unavailable
	}
	v, err := s.privateCache.get(ctx, privateKey{a.gen, what}, func(ctx context.Context) (any, error) {
		return fetch(ctx, a.addr, a.token)
	})
	if errors.Is(err, errPrivateRefused) {
		return out, privateRefused
	}
	if err != nil {
		return out, privateFailed
	}
	return v.(T), ""
}
