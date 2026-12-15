package spotify

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	// leaseTTL is how long the poller keeps polling after the last GET /desktop/spotify/state,
	// for the page or for the background.
	leaseTTL = 10 * time.Second
	// playingEvery and idleEvery are how often the playback is polled for the page while
	// something plays, and while nothing does.
	playingEvery = 2 * time.Second
	idleEvery    = 5 * time.Second
	// bgPlayingEvery and bgIdleEvery are the same rates with only the background lease: the
	// player bar needs the playback, and less often.
	bgPlayingEvery = 10 * time.Second
	bgIdleEvery    = 30 * time.Second
	// devicesEvery is how often the device list is polled for the page, and bgDevicesEvery with
	// only the background lease: the player bar doesn't show it, but the page then opens with it.
	devicesEvery   = 15 * time.Second
	bgDevicesEvery = 60 * time.Second
	// A Soloist that just signed in takes a moment to show in the account's devices: for
	// expectFor after it reported its name, the devices are polled every expectEvery while
	// they lack it. A Soloist on another account never shows, hence the limit.
	expectFor   = time.Minute
	expectEvery = 5 * time.Second
	// After a command the playback is polled every settleEvery until it shows the change, for
	// at most settleFor: the Web API often reports the old track or device for a moment.
	settleFor   = 4 * time.Second
	settleEvery = 500 * time.Millisecond
	// For guardFor after a command, an empty reading is dropped as stale, and so is one of the
	// state from before it once the change has shown: right after a transfer, Spotify can answer
	// with nothing, or with the old device again.
	guardFor = 8 * time.Second
	// trackEndSlack is how long after the track should end the playback is polled, so the
	// next track shows without waiting for the regular poll.
	trackEndSlack = 500 * time.Millisecond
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
	// devicesFetched is set once the device list was fetched, so an empty one means none.
	devicesFetched bool
	user           *User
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
// leaseTTL of the last state request, at the rates above, often after a command until it shows,
// and when the track should end. A background request, for the player bar on other pages, keeps
// the playback and the devices polled at the slower rates, and not the account's name. It
// waits out a 429's Retry-After.
type poller struct {
	// api returns the current sign-in's Web API and its generation, or ErrDisconnected.
	api  func() (remote, uint64, error)
	now  func() time.Time
	wake chan struct{}

	mu sync.Mutex
	// lease is when the page last asked for the state, and bgLease when the background did.
	lease       time.Time
	bgLease     time.Time
	data        accountData
	nextPlayer  time.Time
	nextDevices time.Time
	retryAt     time.Time
	// settle is what the poller watches for after the last command.
	settle settle
	// expect is the name a connected Soloist reported, and expectSince when it did.
	expect      string
	expectSince time.Time
}

// settle is what the poller watches for after a command.
type settle struct {
	// until ends the fast polling, and guardUntil the dropping of stale readings.
	until, guardUntil time.Time
	// before is the playback when the command was sent.
	before playKey
	// target is the device a transfer moves the playback to, or "".
	target string
	// seen is set once a reading shows the change.
	seen bool
}

// playKey is what a command can change in the playback, to tell a reading from before it.
type playKey struct {
	device, track    string
	playing, shuffle bool
	repeat           string
	volume           int
}

func keyOf(pl *Player) playKey {
	if pl == nil {
		return playKey{volume: -1}
	}
	k := playKey{playing: pl.Playing, shuffle: pl.Shuffle, repeat: pl.Repeat, volume: -1}
	if pl.Device != nil {
		k.device = pl.Device.ID
		if pl.Device.Volume != nil {
			k.volume = *pl.Device.Volume
		}
	}
	if pl.Track != nil {
		k.track = pl.Track.URI
	}
	return k
}

func newPoller(api func() (remote, uint64, error)) *poller {
	return &poller{api: api, now: time.Now, wake: make(chan struct{}, 1)}
}

// touch renews the page's lease, or the background's, and lets the poller fetch what is due.
// A page that comes back after its lease ran out gets the playback and the devices at once,
// rather than on the background's slower schedule; the background, after both leases ran out,
// gets the playback at once.
func (p *poller) touch(background bool) {
	p.mu.Lock()
	now := p.now()
	if background {
		if !leasedAt(p.bgLease, now) && !leasedAt(p.lease, now) {
			p.nextPlayer = time.Time{}
		}
		p.bgLease = now
	} else {
		if !leasedAt(p.lease, now) {
			p.nextPlayer, p.nextDevices = time.Time{}, time.Time{}
		}
		p.lease = now
	}
	p.mu.Unlock()
	p.poke()
}

// expectDevice tells the poller the name the Soloist reported, or "" for none. A new name makes
// the devices due at once, and due again soon while they lack it, so a Soloist that just signed
// in shows without waiting for the slow background rate.
func (p *poller) expectDevice(name string) {
	p.mu.Lock()
	if name == p.expect {
		p.mu.Unlock()
		return
	}
	p.expect, p.expectSince = name, p.now()
	if name != "" {
		p.nextDevices = time.Time{}
	}
	p.mu.Unlock()
	p.poke()
}

// nextDevicesPollLocked is when to poll the devices next after fetching devs at now.
func (p *poller) nextDevicesPollLocked(now time.Time, devs []Device, background bool) time.Time {
	if p.expect != "" && now.Sub(p.expectSince) < expectFor &&
		!slices.ContainsFunc(devs, func(d Device) bool { return d.Name == p.expect }) {
		return now.Add(expectEvery)
	}
	return now.Add(devicesRate(background))
}

// leasedAt says whether a lease renewed at t still holds at now.
func leasedAt(t, now time.Time) bool {
	return !t.IsZero() && now.Sub(t) < leaseTTL
}

// current returns the playback as last fetched, for refresh's before: taken before the command
// is sent, since a poll that lands while it is sent may already show its effect.
func (p *poller) current() playKey {
	p.mu.Lock()
	defer p.mu.Unlock()
	return keyOf(p.data.player)
}

// refresh makes the playback due now after a command changed it, and polls it often until it
// shows the change. before is the playback from before the command, from current. target is the
// device a transfer moved the playback to, or "": the devices are fetched once the playback
// shows it there.
func (p *poller) refresh(before playKey, target string) {
	p.mu.Lock()
	now := p.now()
	p.nextPlayer = time.Time{}
	p.settle = settle{
		until:      now.Add(settleFor),
		guardUntil: now.Add(guardFor),
		before:     before,
		target:     target,
	}
	p.mu.Unlock()
	p.poke()
}

// acceptPlayerLocked keeps a fetched playback unless it is stale after a command, and sets when
// to fetch the playback next.
func (p *poller) acceptPlayerLocked(now time.Time, pl *Player, background bool) {
	s := &p.settle
	if !now.Before(s.guardUntil) {
		p.data.player = pl
		p.nextPlayer = nextPlayerPoll(now, pl, false, background)
		return
	}
	k := keyOf(pl)
	var shows, stale bool
	if s.target != "" {
		shows = k.device == s.target
		stale = k.device == s.before.device
	} else {
		shows = k != s.before
		stale = !shows
	}
	switch {
	case pl == nil:
		// Nothing plays, for a moment, while the playback moves: keep what was there.
	case shows:
		if !s.seen && s.target != "" {
			p.nextDevices = now
		}
		s.seen = true
		p.data.player = pl
	case s.seen && stale:
		log.Debug().Msg("spotify: dropped a stale playback reading")
	default:
		p.data.player = pl
	}
	p.nextPlayer = nextPlayerPoll(now, p.data.player, !s.seen && now.Before(s.until), background)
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
// nothing will be due until the poller is woken: the leases ran out or no account is connected.
// With only the background lease, the account's name isn't fetched.
func (p *poller) step(ctx context.Context) (wait time.Duration, ok bool) {
	now := p.now()
	p.mu.Lock()
	page := leasedAt(p.lease, now)
	background := !page && leasedAt(p.bgLease, now)
	p.mu.Unlock()
	if !page && !background {
		return 0, false
	}
	api, gen, err := p.api()
	p.mu.Lock()
	if gen != p.data.gen {
		p.data = accountData{gen: gen}
		p.nextPlayer, p.nextDevices, p.retryAt = time.Time{}, time.Time{}, time.Time{}
		p.settle = settle{}
		// Another account lists the Soloist anew, once it signs in there.
		p.expectSince = now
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
	doMe := page && doDevices && p.data.user == nil
	p.mu.Unlock()

	var rl *RateLimitError
	if doPlayer {
		pl, err := fetch(ctx, api.Player)
		p.store(gen, now, fetchPlayer, err, background, func(*accountData) {
			p.acceptPlayerLocked(now, pl, background)
		})
		doDevices = doDevices && !errors.As(err, &rl)
		doMe = doMe && doDevices
	}
	if doDevices {
		devs, err := fetch(ctx, api.Devices)
		p.store(gen, now, fetchDevices, err, background, func(d *accountData) {
			d.devices, d.devicesFetched = devs, true
			p.nextDevices = p.nextDevicesPollLocked(now, devs, background)
		})
		doMe = doMe && !errors.As(err, &rl)
	}
	if doMe {
		// The name is only shown, so an error other than a disconnect or a 429 isn't reported.
		me, err := fetch(ctx, api.Me)
		switch {
		case err == nil, errors.Is(err, ErrDisconnected), errors.As(err, &rl):
			p.store(gen, now, fetchMe, err, background, func(d *accountData) { d.user = me })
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

// nextPlayerPoll is when to poll the playback next, after fetching pl at now: soon while
// waiting for a command to show, at the page's or the background's rate otherwise, and sooner
// when the track should end before then.
func nextPlayerPoll(now time.Time, pl *Player, settling, background bool) time.Time {
	every := idleRate(background)
	switch {
	case settling:
		every = settleEvery
	case pl != nil && pl.Playing && background:
		every = bgPlayingEvery
	case pl != nil && pl.Playing:
		every = playingEvery
	}
	next := now.Add(every)
	if pl != nil && pl.Playing && pl.Track != nil && pl.Track.DurationMS > 0 {
		// A reading at or past the end gets no earlier poll, so a stale one can't make it spin.
		left := time.Duration(pl.Track.DurationMS-pl.PositionMS) * time.Millisecond
		if end := now.Add(left + trackEndSlack); left > 0 && end.Before(next) {
			next = end
		}
	}
	return next
}

// idleRate is how often the playback is polled while nothing plays, or after it failed.
func idleRate(background bool) time.Duration {
	if background {
		return bgIdleEvery
	}
	return idleEvery
}

// devicesRate is how often the devices are polled, for the page or the background.
func devicesRate(background bool) time.Duration {
	if background {
		return bgDevicesEvery
	}
	return devicesEvery
}

func fetch[T any](ctx context.Context, f func(context.Context) (T, error)) (T, error) {
	ctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	return f(ctx)
}

// store keeps a fetch's result, unless the sign-in changed meanwhile. On success it runs ok and
// clears the kind's error; otherwise it keeps the error for the page, and after a 429 holds off
// until Retry-After. A failed fetch is tried again at the idle rate of the lease it was made for.
func (p *poller) store(gen uint64, now time.Time, kind fetchKind, err error, background bool, ok func(*accountData)) {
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
		p.nextPlayer = now.Add(idleRate(background))
	case fetchDevices:
		p.nextDevices = now.Add(devicesRate(background))
	default: // the account is fetched with the devices until it is known, not on its own schedule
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
