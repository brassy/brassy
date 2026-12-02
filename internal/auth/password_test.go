package auth

import (
	"context"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestHasherRoundTrip(t *testing.T) {
	ctx := context.Background()
	h := NewHasher(cheap, 0)
	enc, err := h.Hash(ctx, "pässword")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(enc, "$argon2id$v=19$m=64,t=1,p=1$") {
		t.Fatalf("encoded = %q", enc)
	}
	if ok, rehash, err := h.Verify(ctx, "pässword", enc); !ok || rehash || err != nil {
		t.Fatalf("verify = %v %v %v", ok, rehash, err)
	}
	if ok, _, err := h.Verify(ctx, "password", enc); ok || err != nil {
		t.Fatalf("wrong password verified: %v %v", ok, err)
	}
	// Stronger parameters ask for a re-hash of a matching password.
	h2 := NewHasher(Params{Memory: 128, Time: 1, Threads: 1, SaltLen: 16, KeyLen: 32}, 0)
	if ok, rehash, _ := h2.Verify(ctx, "pässword", enc); !ok || !rehash {
		t.Fatalf("rehash not requested: %v %v", ok, rehash)
	}
}

// A known argon2id vector, cross-checked with OpenSSL:
//
//	openssl kdf -keylen 32 -kdfopt pass:password -kdfopt salt:somesalt -kdfopt iter:2 \
//	  -kdfopt memcost:65536 -kdfopt lanes:1 -kdfopt threads:1 ARGON2ID
func TestHasherKnownVector(t *testing.T) {
	const enc = "$argon2id$v=19$m=65536,t=2,p=1$c29tZXNhbHQ$CTFhFdXPJO1aFaMaO6Mm5c8y7cJHAph8ArZWb2GRPPc"
	ok, _, err := NewHasher(DefaultParams, 0).Verify(context.Background(), "password", enc)
	if !ok || err != nil {
		t.Fatalf("verify = %v, %v", ok, err)
	}
}

func TestDecodePHCRejectsMalformed(t *testing.T) {
	for _, s := range []string{
		"",
		"$argon2i$v=19$m=64,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=16$m=64,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1$c2FsdA",
		"$argon2id$v=19$m=0,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=99999999,t=1,p=1$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1,p=1,x=2$c2FsdA$aGFzaA",
		"$argon2id$v=19$m=64,t=1,p=1$!!$aGFzaA",
	} {
		if _, _, _, err := decodePHC(s); err == nil {
			t.Errorf("decodePHC(%q) accepted", s)
		}
	}
}

func TestHasherLimitsConcurrency(t *testing.T) {
	h := NewHasher(cheap, 2)
	var running, peak atomic.Int32
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			h.slots <- struct{}{}
			n := running.Add(1)
			for {
				p := peak.Load()
				if n <= p || peak.CompareAndSwap(p, n) {
					break
				}
			}
			time.Sleep(5 * time.Millisecond)
			running.Add(-1)
			<-h.slots
		})
	}
	wg.Wait()
	if peak.Load() > 2 {
		t.Fatalf("peak concurrency = %d", peak.Load())
	}

	// A full Hasher gives up when the context ends.
	h.slots <- struct{}{}
	h.slots <- struct{}{}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, err := h.Hash(ctx, "whatever"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
}
