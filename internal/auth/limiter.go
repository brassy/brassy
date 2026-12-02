package auth

import (
	"cmp"
	"crypto/sha256"
	"math"
	"net/netip"
	"slices"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Login limits (docs/AUTH.md, "Failed logins"). Each is a token bucket that holds this many
// failed attempts and refills over LoginWindow, so a client that has used them up gets one more
// attempt every LoginWindow/limit (90 s per username, 18 s per IP).
const (
	LoginWindow      = 15 * time.Minute
	LoginLimitIPUser = 10 // failures per source IP and username
	LoginLimitIP     = 50 // failures per source IP, across usernames
)

// LoginLimiter counts failed logins in memory. There is deliberately no limit per username
// alone: it would let anyone lock a user out, and would break Subsonic apps that are already
// working, since they send their credentials with every request.
type LoginLimiter struct {
	now func() time.Time

	mu        sync.Mutex
	buckets   map[string]*rate.Limiter
	lastSweep time.Time
}

// NewLoginLimiter returns an empty LoginLimiter. now may be nil for time.Now.
func NewLoginLimiter(now func() time.Time) *LoginLimiter {
	if now == nil {
		now = time.Now
	}
	return &LoginLimiter{now: now, buckets: map[string]*rate.Limiter{}}
}

// MaxLoginBuckets bounds the limiter's memory (about 200 bytes a bucket). When it is reached,
// full buckets are dropped at once, and then the fullest ones, which forgets the clients that
// failed least.
const MaxLoginBuckets = 50_000

// source is what a client is counted as: its IPv4 address, or the /64 of its IPv6 address,
// since one host usually has a whole /64 and could otherwise use a new address per attempt.
func source(ip netip.Addr) string {
	if ip.Is6() && !ip.Is4In6() {
		p, _ := ip.Prefix(64)
		return p.String()
	}
	return ip.Unmap().String()
}

func ipKey(ip netip.Addr) string { return "ip\x00" + source(ip) }

// ipUserKey hashes the username, so a key stays the same short size whatever the client sends:
// a login body may hold up to 1 MiB, and MaxLoginBuckets bounds the number of keys, not their size.
func ipUserKey(ip netip.Addr, username string) string {
	sum := sha256.Sum256([]byte(usernameKey(username)))
	return "user\x00" + source(ip) + "\x00" + string(sum[:16])
}

func limitFor(burst int) rate.Limit { return rate.Limit(float64(burst) / LoginWindow.Seconds()) }

// bucket returns the bucket for key, creating a full one. l.mu must be held.
func (l *LoginLimiter) bucket(key string, burst int, now time.Time) *rate.Limiter {
	b, ok := l.buckets[key]
	if !ok {
		if len(l.buckets) >= MaxLoginBuckets {
			l.evict(now)
		}
		b = rate.NewLimiter(limitFor(burst), burst)
		b.SetBurstAt(now, burst) // start full at the limiter's clock, not the wall clock
		l.buckets[key] = b
	}
	return b
}

// Check returns 0 if a login from ip for username may be attempted, or how long the client must
// wait (for a Retry-After header).
func (l *LoginLimiter) Check(ip netip.Addr, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.sweep(now)
	var wait time.Duration
	for _, c := range []struct {
		key   string
		burst int
	}{{ipUserKey(ip, username), LoginLimitIPUser}, {ipKey(ip), LoginLimitIP}} {
		b, ok := l.buckets[c.key]
		if !ok {
			continue
		}
		if tokens := b.TokensAt(now); tokens < 1 {
			secs := (1 - tokens) / float64(limitFor(c.burst))
			wait = max(wait, time.Duration(math.Ceil(secs))*time.Second)
		}
	}
	return wait
}

// Fail records a failed login from ip for username.
func (l *LoginLimiter) Fail(ip netip.Addr, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	l.bucket(ipUserKey(ip, username), LoginLimitIPUser, now).AllowN(now, 1)
	l.bucket(ipKey(ip), LoginLimitIP, now).AllowN(now, 1)
}

// Succeed forgets the failures from ip for username. The count for ip across usernames stays.
func (l *LoginLimiter) Succeed(ip netip.Addr, username string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.buckets, ipUserKey(ip, username))
}

// sweep drops buckets that have refilled completely, at most once a minute. l.mu must be held.
func (l *LoginLimiter) sweep(now time.Time) {
	if now.Sub(l.lastSweep) < time.Minute {
		return
	}
	l.lastSweep = now
	l.dropFull(now)
}

func (l *LoginLimiter) dropFull(now time.Time) {
	for k, b := range l.buckets {
		if b.TokensAt(now) >= float64(b.Burst()) {
			delete(l.buckets, k)
		}
	}
}

// evict makes room when MaxLoginBuckets is reached: it drops the full buckets and, if that is
// not a tenth of them, the fullest buckets until it is. l.mu must be held.
func (l *LoginLimiter) evict(now time.Time) {
	l.dropFull(now)
	target := MaxLoginBuckets - MaxLoginBuckets/10
	if len(l.buckets) <= target {
		return
	}
	type entry struct {
		key  string
		fill float64
	}
	all := make([]entry, 0, len(l.buckets))
	for k, b := range l.buckets {
		all = append(all, entry{k, b.TokensAt(now) / float64(b.Burst())})
	}
	slices.SortFunc(all, func(a, b entry) int { return cmp.Compare(b.fill, a.fill) })
	for _, e := range all[:len(all)-target] {
		delete(l.buckets, e.key)
	}
}
