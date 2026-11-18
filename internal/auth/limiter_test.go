package auth

import (
	"net/netip"
	"testing"
	"time"
)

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
	l.Fail(a, "bob")
	l.Succeed(a, "bob")
	if l.Check(a, "bob") != 0 {
		t.Fatal("success did not reset")
	}

	// 50 failures from one IP across usernames limit every login from it.
	c := netip.MustParseAddr("192.0.2.3")
	for i := range LoginLimitIP {
		l.Fail(c, "user"+string(rune('a'+i%26))+string(rune('a'+i/26)))
	}
	if l.Check(c, "someone-new") == 0 {
		t.Fatal("per-IP limit not applied")
	}

	// Full buckets are swept.
	now = now.Add(LoginWindow + time.Minute)
	l.Check(a, "x")
	if n := len(l.buckets); n != 0 {
		t.Fatalf("%d buckets left after the window", n)
	}
}
