package spotify

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// leaseTTL is how long the poller keeps polling after the last GET /desktop/spotify/state.
	leaseTTL = 10 * time.Second
	// playingEvery and idleEvery are how often the playback is polled while something plays,
	// and while nothing does.
	playingEvery = 2 * time.Second
	idleEvery    = 5 * time.Second
	// devicesEvery is how often the device list is polled.
	devicesEvery = 15 * time.Second
	// fetchTimeout bounds one Web API request.
	fetchTimeout = 10 * time.Second
)

// remote is what the poller fetches from the Web API.
type remote interface {
	Player(ctx context.Context) (*Player, error)
	Devices(ctx context.Context) ([]Device, error)
	Me(ctx context.Context) (*User, error)
}

// fetchKind names what a fetch gets, so each keeps its own error.
type fetchKind int

const (
	fetchPlayer fetchKind = iota
	fetchDevices
	fetchMe
	fetchKinds
)

// accountData is what the poller last fetched for one sign-in.
type accountData struct {
	gen     uint64
	player  *Player
	devices []Device
	user    *User
	// errs says why each kind's last fetch failed; a fetch that succeeds clears only its own.
	errs [fetchKinds]string
}

// err is the first failure of the last fetches, for the page.
func (d accountData) err() string {
	for _, e := range d.errs {
		if e != "" {
			return e
		}
	}
	return ""
}

// poller fetches the account's playback and devices while the page asks for them: only within
// leaseTTL of the last state request, at the rates above, and right after a command. It waits
// out a 429's Retry-After.
type poller struct {
	// api returns the current sign-in's Web API and its generation, or ErrDisconnected.
	api  func() (remote, uint64, error)
	now  func() time.Time
	wake chan struct{}

	mu          sync.Mutex
	lease       time.Time
	data        accountData
	nextPlayer  time.Time
	nextDevices time.Time
	retryAt     time.Time
}

func newPoller(api func() (remote, uint64, error)) *poller {
	return &poller{api: api, now: time.Now, wake: make(chan struct{}, 1)}
}

// touch renews the lease, and lets the poller fetch what is due.
func (p *poller) touch() {
	p.mu.Lock()
	p.lease = p.now()
	p.mu.Unlock()
	p.poke()
}

// refresh makes the playback and devices due now, after a command changed them.
func (p *poller) refresh() {
	p.mu.Lock()
	p.nextPlayer, p.nextDevices = time.Time{}, time.Time{}
	p.mu.Unlock()
	p.poke()
}

func (p *poller) poke() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// snapshot returns what was fetched for the sign-in gen; nothing when it was for another.
func (p *poller) snapshot(gen uint64) accountData {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.data.gen != gen {
		return accountData{gen: gen}
	}
	d := p.data
	d.devices = append([]Device(nil), d.devices...)
	return d
}

func (p *poller) run(ctx context.Context) {
	for {
		wait, ok := p.step(ctx)
		var timer *time.Timer
		var tick <-chan time.Time
		if ok {
			timer = time.NewTimer(wait)
			tick = timer.C
		}
		select {
		case <-ctx.Done():
		case <-p.wake:
		case <-tick:
		}
		if timer != nil {
			timer.Stop()
		}
		if ctx.Err() != nil {
			return
		}
	}
}

// step fetches what is due and returns how long to wait for the next fetch; ok is false when
// nothing will be due until the poller is woken: the lease ran out or no account is connected.
func (p *poller) step(ctx context.Context) (wait time.Duration, ok bool) {
	now := p.now()
	p.mu.Lock()
	leased := !p.lease.IsZero() && now.Sub(p.lease) < leaseTTL
	p.mu.Unlock()
	if !leased {
		return 0, false
	}
	api, gen, err := p.api()
	p.mu.Lock()
	if gen != p.data.gen {
		p.data = accountData{gen: gen}
		p.nextPlayer, p.nextDevices, p.retryAt = time.Time{}, time.Time{}, time.Time{}
	}
	if err != nil {
		p.mu.Unlock()
		return 0, false
	}
	if now.Before(p.retryAt) {
		defer p.mu.Unlock()
		return p.retryAt.Sub(now), true
	}
	doPlayer := !now.Before(p.nextPlayer)
	doDevices := !now.Before(p.nextDevices)
	doMe := doDevices && p.data.user == nil
	p.mu.Unlock()

	var rl *RateLimitError
	if doPlayer {
		pl, err := fetch(ctx, api.Player)
		p.store(gen, now, fetchPlayer, err, func(d *accountData) {
			d.player = pl
			every := idleEvery
			if pl != nil && pl.Playing {
				every = playingEvery
			}
			p.nextPlayer = now.Add(every)
		})
		doDevices = doDevices && !errors.As(err, &rl)
		doMe = doMe && doDevices
	}
	if doDevices {
		devs, err := fetch(ctx, api.Devices)
		p.store(gen, now, fetchDevices, err, func(d *accountData) {
			d.devices = devs
			p.nextDevices = now.Add(devicesEvery)
		})
		doMe = doMe && !errors.As(err, &rl)
	}
	if doMe {
		// The name is only shown, so an error other than a disconnect or a 429 isn't reported.
		me, err := fetch(ctx, api.Me)
		switch {
		case err == nil, errors.Is(err, ErrDisconnected), errors.As(err, &rl):
			p.store(gen, now, fetchMe, err, func(d *accountData) { d.user = me })
		default:
			log.Debug().Err(err).Msg("spotify: fetch the account's name")
		}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	next := p.nextPlayer
	if p.nextDevices.Before(next) {
		next = p.nextDevices
	}
	if p.retryAt.After(next) {
		next = p.retryAt
	}
	return max(next.Sub(p.now()), 0), true
}

func fetch[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	return f(ctx)
}

// store keeps a fetch's result, unless the sign-in changed meanwhile. On success it runs ok and
// clears the kind's error; otherwise it keeps the error for the page, and after a 429 holds off
// until Retry-After. A failed fetch is tried again at the slower rate.
func (p *poller) store(gen uint64, now time.Time, kind fetchKind, err error, ok func(*accountData)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.data.gen != gen {
		return
	}
	var rl *RateLimitError
	switch {
	case err == nil:
		p.data.errs[kind] = ""
		ok(&p.data)
		return
	case errors.Is(err, ErrDisconnected):
		p.data = accountData{gen: gen}
		return
	case errors.As(err, &rl):
		p.holdOffLocked(now, rl.RetryAfter)
		p.data.errs[kind] = "Spotify asked to wait; trying again shortly"
		return
	case errors.Is(err, ErrForbidden):
		p.data.errs[kind] = "Spotify refused the account: Premium or allowlisting needed"
	default:
		log.Warn().Err(err).Msg("spotify: poll the Web API")
		p.data.errs[kind] = "Spotify didn't answer"
	}
	switch kind {
	case fetchPlayer:
		p.nextPlayer = now.Add(idleEvery)
	case fetchDevices:
		p.nextDevices = now.Add(devicesEvery)
	}
}

// holdOff keeps the poller, and the page's commands, from calling the Web API for d, after a
// command got a 429.
func (p *poller) holdOff(d time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.holdOffLocked(p.now(), d)
}

func (p *poller) holdOffLocked(now time.Time, d time.Duration) {
	if t := now.Add(d); t.After(p.retryAt) {
		p.retryAt = t
	}
}

// heldFor is how much longer Spotify asked to wait, or 0.
func (p *poller) heldFor() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	return max(p.retryAt.Sub(p.now()), 0)
}
