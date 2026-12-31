package auth

import (
	"net/netip"
	"strings"
	"testing"
	"time"
)

// A huge username must not make a huge bucket key: the count of buckets is bounded, not their size.
func TestLoginLimiterKeySize(t *testing.T) {
	l := NewLoginLimiter(nil)
	ip := netip.MustParseAddr("192.0.2.1")
	long := strings.Repeat("x", 1<<20)
	l.Fail(ip, long)
	for _, k := range l.buckets.Keys() {
		if len(k) > 64 {
			t.Fatalf("bucket key is %d bytes", len(k))
		}
	}
	// Hashing keeps case folding: the other case clears the same bucket.
	l.Succeed(ip, strings.ToUpper(long))
	if n := l.buckets.Len(); n != 1 {
		t.Fatalf("%d buckets left, want only the IP bucket", n)
	}
}

func TestLoginLimiter(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLoginLimiter(func() time.Time { return now })
	a, b := netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.2")

	for i := range LoginLimitIPUser {
		if w := l.Check(a, "bob"); w != 0 {
			t.Fatalf("attempt %d refused (%v)", i+1, w)
		}
		l.Fail(a, "bob")
	}
	w := l.Check(a, "bob")
	if w <= 0 || w > LoginWindow/LoginLimitIPUser+time.Second {
		t.Fatalf("after %d failures wait = %v", LoginLimitIPUser, w)
	}
	// Same username from another IP, and another username from the same IP, are not limited;
	// case and Unicode folding do not give a fresh bucket.
	if l.Check(b, "bob") != 0 || l.Check(a, "carol") != 0 {
		t.Fatal("limit leaked to another IP or username")
	}
	if l.Check(a, "BOB") == 0 {
		t.Fatal("other case escaped the limit")
	}
	// One attempt comes back after LoginWindow/limit.
	now = now.Add(w)
	if l.Check(a, "bob") != 0 {
		t.Fatal("no attempt after waiting")
	}
	// A success clears that IP and username.
	l.Succeed(a, "bob")
	for range LoginLimitIPUser {
		if l.Fail(a, "bob") != 0 {
			t.Fatal("success did not reset")
		}
	}

	// 50 failures from one IP across usernames limit every login from it.
	c := netip.MustParseAddr("192.0.2.3")
	for i := range LoginLimitIP {
		l.Fail(c, "user"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if l.Check(c, "someone-new") == 0 {
		t.Fatal("per-IP limit not applied")
	}

	// Everything refills after the window.
	now = now.Add(LoginWindow)
	if l.Check(a, "bob") != 0 || l.Check(c, "someone-new") != 0 {
		t.Fatal("still limited after the window")
	}
}

// Attempts that all passed Check before any failed still get no more than the limit.
func TestLoginLimiterParallel(t *testing.T) {
	l := NewLoginLimiter(nil)
	ip := netip.MustParseAddr("192.0.2.1")
	const attempts = LoginLimitIP + 10
	for range attempts {
		if w := l.Check(ip, "bob"); w != 0 {
			t.Fatalf("refused before any failure (%v)", w)
		}
	}
	var counted int
	for range attempts {
		if l.Fail(ip, "bob") == 0 {
			counted++
		}
	}
	if counted != LoginLimitIPUser {
		t.Errorf("%d failures counted, want %d", counted, LoginLimitIPUser)
	}
	if w := l.Check(ip, "carol"); w != 0 {
		t.Errorf("guesses at bob limited carol (%v)", w)
	}
	if l.Succeed(ip, "bob") == 0 || l.Check(ip, "bob") == 0 {
		t.Error("a success over the limit reset it")
	}
}

// One host with an IPv6 /64 cannot get a fresh count by changing address.
func TestLoginLimiterIPv6Prefix(t *testing.T) {
	l := NewLoginLimiter(nil)
	for i := range LoginLimitIPUser {
		l.Fail(netip.AddrFrom16([16]byte{0x20, 0x01, 0x0d, 0xb8, 15: byte(i)}), "bob")
	}
	other := netip.MustParseAddr("2001:db8::ffff:1")
	if l.Check(other, "bob") == 0 {
		t.Fatal("another address in the same /64 was not limited")
	}
	if l.Check(netip.MustParseAddr("2001:db8:0:1::1"), "bob") != 0 {
		t.Fatal("another /64 was limited")
	}
	// IPv4-mapped addresses count as their IPv4 address.
	l.Fail(netip.MustParseAddr("::ffff:192.0.2.9"), "x")
	if !l.buckets.Contains(ipKey(netip.MustParseAddr("192.0.2.9"))) {
		t.Fatal("IPv4-mapped address not counted as IPv4")
	}
}

func TestLoginLimiterBounded(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	l := NewLoginLimiter(func() time.Time { return now })
	for i := range MaxLoginBuckets/2 + 10 { // two buckets per failure
		l.Fail(netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)}), "u")
	}
	if n := l.buckets.Len(); n > MaxLoginBuckets {
		t.Fatalf("%d buckets, more than %d", n, MaxLoginBuckets)
	}
	// The most recent failure survives eviction.
	i := MaxLoginBuckets/2 + 9
	last := netip.AddrFrom4([4]byte{10, byte(i >> 16), byte(i >> 8), byte(i)})
	if !l.buckets.Contains(ipKey(last)) {
		t.Fatal("the newest bucket was evicted")
	}
}
