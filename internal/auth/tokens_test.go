package auth

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestTokens(t *testing.T) {
	ctx := context.Background()
	s, _, c := newTest(t)
	u := mustUser(t, s, "frank", false)
	other := mustUser(t, s, "grace", false)
	secret, tok, err := s.CreateToken(ctx, u.ID, "  backup script ")
	if err != nil {
		t.Fatal(err)
	}
	if !IsToken(secret) || len(secret) != len(TokenPrefix)+43 || tok.Name != "backup script" {
		t.Fatalf("token = %q, %+v", secret, tok)
	}
	if _, _, err := s.CreateToken(ctx, u.ID, " "); err == nil {
		t.Fatal("empty name accepted")
	}

	got, gt, err := s.TokenUser(ctx, secret)
	if err != nil || got.ID != u.ID || gt.LastUsedAt == nil {
		t.Fatalf("TokenUser = %+v %+v %v", got, gt, err)
	}
	c.add(time.Minute)
	if _, gt, _ = s.TokenUser(ctx, secret); !gt.LastUsedAt.Equal(c.now().Add(-time.Minute)) {
		t.Errorf("last used moved within the hour: %v", gt.LastUsedAt)
	}

	if err := s.DeleteToken(ctx, other.ID, tok.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete someone else's token err = %v", err)
	}
	list, _ := s.Tokens(ctx, u.ID)
	if len(list) != 1 || list[0].ID != tok.ID {
		t.Fatalf("Tokens = %+v", list)
	}
	if err := s.DeleteToken(ctx, u.ID, tok.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.TokenUser(ctx, secret); !errors.Is(err, ErrNotFound) {
		t.Fatalf("revoked token err = %v", err)
	}
}
