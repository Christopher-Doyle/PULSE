package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestResetOwnerRemovesTheAccountAndItsSessionsOnly(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, err := s.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if had, err := s.ResetOwner(ctx); err != nil || had {
		t.Fatalf("reset without an owner = %v, %v", had, err)
	}
	if err := s.CreateOwner(ctx, Owner{Username: "owner", PasswordHash: "x"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	for _, se := range []Session{
		{IDHash: "owner-session", Kind: "owner", CSRFToken: "c", CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeen: now},
		{IDHash: "demo-session", Kind: "demo", CSRFToken: "c", CreatedAt: now, ExpiresAt: now.Add(time.Hour), LastSeen: now},
	} {
		if err := s.CreateSession(ctx, se); err != nil {
			t.Fatal(err)
		}
	}
	if had, err := s.ResetOwner(ctx); err != nil || !had {
		t.Fatalf("reset = %v, %v", had, err)
	}
	if _, err := s.GetOwner(ctx); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner after reset: %v", err)
	}
	if _, err := s.GetSession(ctx, "owner-session", now); !errors.Is(err, ErrNotFound) {
		t.Fatalf("owner session after reset: %v", err)
	}
	if _, err := s.GetSession(ctx, "demo-session", now); err != nil {
		t.Fatalf("demo session after reset: %v", err)
	}
	// Setup can run again.
	if err := s.CreateOwner(ctx, Owner{Username: "new", PasswordHash: "y"}); err != nil {
		t.Fatal(err)
	}
}
