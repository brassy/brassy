package auth

import (
	"crypto/sha256"
	"math"
	"net/netip"
	"sync"
	"time"

	lru "github.com/hashicorp/golang-lru/v2"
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

	// mu makes each Check, Fail and Succeed one step over both of its buckets.
	mu      sync.Mutex
	buckets *lru.Cache[string, *rate.Limiter]
}

// NewLoginLimiter returns an empty LoginLimiter. now may be nil for time.Now.
func NewLoginLimiter(now func() time.Time) *LoginLimiter {
	if now == nil {
		now = time.Now
	}
	buckets, _ := lru.New[string, *rate.Limiter](MaxLoginBuckets) // fails only for a size <= 0
	return &LoginLimiter{now: now, buckets: buckets}
}

// MaxLoginBuckets bounds the limiter's memory (a few hundred bytes a bucket). When it is
// reached, the bucket that failed least recently is dropped. A dropped bucket counts as full,
// which is what it would have refilled to anyway unless the client keeps failing.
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
	b, ok := l.buckets.Get(key)
	if !ok {
		b = rate.NewLimiter(limitFor(burst), burst)
		b.SetBurstAt(now, burst) // start full at the limiter's clock, not the wall clock
		l.buckets.Add(key, b)
	}
	return b
}

// Check returns 0 if a login from ip for username may be attempted, or how long the client must
// wait (for a Retry-After header). It is only the cheap gate before the password hash: attempts
// checked at the same time all pass, so Fail or Succeed settles each one.
func (l *LoginLimiter) Check(ip netip.Addr, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.wait(ip, username, l.now())
}

// wait is how long until ip may log in as username, 0 for now. l.mu must be held.
func (l *LoginLimiter) wait(ip netip.Addr, username string, now time.Time) time.Duration {
	var wait time.Duration
	for _, c := range []struct {
		key   string
		burst int
	}{{ipUserKey(ip, username), LoginLimitIPUser}, {ipKey(ip), LoginLimitIP}} {
		b, ok := l.buckets.Peek(c.key)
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

// Fail records a failed login from ip for username and returns 0. If a limit was used up since
// Check, it returns the wait and records nothing, so guesses at one username cannot use up the
// count of everyone behind the same address.
func (l *LoginLimiter) Fail(ip netip.Addr, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if wait := l.wait(ip, username, now); wait > 0 {
		return wait
	}
	l.bucket(ipUserKey(ip, username), LoginLimitIPUser, now).AllowN(now, 1)
	l.bucket(ipKey(ip), LoginLimitIP, now).AllowN(now, 1)
	return 0
}

// Succeed forgets the failures from ip for username and returns 0; the count for ip across
// usernames stays. If a limit was used up since Check, it returns the wait and forgets nothing.
func (l *LoginLimiter) Succeed(ip netip.Addr, username string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	if wait := l.wait(ip, username, l.now()); wait > 0 {
		return wait
	}
	l.buckets.Remove(ipUserKey(ip, username))
	return 0
}
