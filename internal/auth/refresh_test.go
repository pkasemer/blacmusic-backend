package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/blacmusic/backend/internal/auth"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestALostNewRefreshTokenDoesNotSignAnyoneOut(t *testing.T) {
	pool := testutil.Pool(t)
	ctx := context.Background()
	s := auth.NewService(pool, auth.NewTokenService(testutil.Secret, time.Minute), time.Hour)
	user := testutil.User(t, pool, "user", true)
	signIn := func() string {
		t.Helper()
		p, err := s.Issue(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		return p.RefreshToken
	}
	ok := func(what, token string) string {
		t.Helper()
		p, err := s.Refresh(ctx, token)
		if err != nil {
			t.Fatalf("%s = %v", what, err)
		}
		return p.RefreshToken
	}
	refused := func(what, token string) {
		t.Helper()
		if _, err := s.Refresh(ctx, token); !errors.Is(err, auth.ErrInvalidToken) {
			t.Fatalf("%s = %v, want refused", what, err)
		}
	}
	other := signIn() // another phone: nothing below may touch it

	first := signIn()
	lost := ok("first exchange", first)
	again := ok("the new token never arrived: the old one works", first)
	twice := ok("and again", first)
	next := ok("using one of them", twice)
	refused("the old token ends once a successor is used", first)
	refused("so do the other successors", lost)
	refused("both of them", again)
	ok("the session goes on", next)

	// a token two steps old is dead
	a := signIn()
	b := ok("a", a)
	ok("b", b)
	refused("two steps old", a)

	// signing out ends the grace too, whichever token signs out
	for _, which := range []int{0, 1} {
		old := signIn()
		fresh := ok("exchange", old)
		extra := ok("replay", old)
		if err := s.Logout(ctx, []string{old, fresh}[which]); err != nil {
			t.Fatal(err)
		}
		refused("old after sign-out", old)
		refused("new after sign-out", fresh)
		refused("other new after sign-out", extra)
	}

	// anything that revokes a user's sessions (a ban) leaves nothing to replay
	d := signIn()
	ok("exchange", d)
	keep := ok("the other phone still works", other)
	if _, err := pool.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, user); err != nil {
		t.Fatal(err)
	}
	refused("after all sessions were revoked", d)
	refused("the other phone too", keep)

	// only for a while
	e := signIn()
	ok("exchange", e)
	if _, err := pool.Exec(ctx, `UPDATE refresh_tokens SET replaced_at = now() - interval '8 days' WHERE token_hash = $1`, auth.HashRefresh(e)); err != nil {
		t.Fatal(err)
	}
	refused("after the window", e)
	refused("a made-up token", "nonsense")

	// a suspended account is told so, whatever state its token is in; afterwards the old tokens stay dead
	banned := signIn()
	if _, err := pool.Exec(ctx, `UPDATE users SET banned_at = now() WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE refresh_tokens SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, user); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{banned, e} {
		if _, err := s.Refresh(ctx, token); !errors.Is(err, auth.ErrAccountBanned) {
			t.Fatalf("suspended = %v", err)
		}
	}
	refused("a made-up token while suspended", "nonsense")
	if _, err := pool.Exec(ctx, `UPDATE users SET banned_at = NULL WHERE id = $1`, user); err != nil {
		t.Fatal(err)
	}
	refused("a token revoked by the ban, afterwards", banned)

	// the same token sent many times at once: whichever answer the app keeps works
	f := signIn()
	var wg sync.WaitGroup
	got := make([]string, 6)
	for i := range got {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if p, err := s.Refresh(ctx, f); err == nil {
				got[i] = p.RefreshToken
			}
		}()
	}
	wg.Wait()
	for i, token := range got {
		if token == "" {
			t.Fatalf("parallel exchange %d was refused", i)
		}
	}
	ok("any one of them", got[3])
	refused("then the others end", got[0])
}
