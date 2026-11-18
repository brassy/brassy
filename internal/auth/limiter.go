package auth

import (
	"math"
	"net/netip"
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

func ipKey(ip netip.Addr) string { return "ip\x00" + ip.String() }

func ipUserKey(ip netip.Addr, username string) string {
	return "user\x00" + ip.String() + "\x00" + usernameKey(username)
}

func limitFor(burst int) rate.Limit { return rate.Limit(float64(burst) / LoginWindow.Seconds()) }

// bucket returns the bucket for key, creating a full one. l.mu must be held.
func (l *LoginLimiter) bucket(key string, burst int, now time.Time) *rate.Limiter {
	b, ok := l.buckets[key]
	if !ok {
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
	for k, b := range l.buckets {
		if b.TokensAt(now) >= float64(b.Burst()) {
			delete(l.buckets, k)
		}
	}
}
