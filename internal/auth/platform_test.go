package auth_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/blacmusic/backend/internal/auth"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestWhatPeopleJoinedOnIsOnlyWhatTheAppSays(t *testing.T) {
	pool := testutil.Pool(t)
	ctx := context.Background()
	tokens := auth.NewTokenService(testutil.Secret, time.Minute)
	h := auth.NewHandler(auth.NewService(pool, tokens, time.Hour))
	register := func(header, agent string) string {
		t.Helper()
		email := strings.ToLower(testutil.Unique("join")) + "@example.com"
		email = strings.ReplaceAll(email, " ", "")
		req := httptest.NewRequest("POST", "/auth/register", strings.NewReader(`{"email":"`+email+`","password":"a-long-test-password-1","displayName":"J"}`))
		if header != "" {
			req.Header.Set(auth.PlatformHeader, header)
		}
		req.Header.Set("User-Agent", agent)
		rec := httptest.NewRecorder()
		h.Register(rec, req)
		if rec.Code != 201 {
			t.Fatalf("register = %d %s", rec.Code, rec.Body)
		}
		var id string
		if err := pool.QueryRow(ctx, `SELECT id::text FROM users WHERE email = $1`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { pool.Exec(ctx, `DELETE FROM users WHERE id = $1`, id) }) //nolint:errcheck
		return id
	}
	state := func(id string) (joined string, seen int) {
		t.Helper()
		if err := pool.QueryRow(ctx, `SELECT signup_platform, (SELECT count(*) FROM user_platforms WHERE user_id = u.id) FROM users u WHERE id = $1`, id).
			Scan(&joined, &seen); err != nil {
			t.Fatal(err)
		}
		return joined, seen
	}
	if j, n := state(register("Android", "")); j != "android" || n != 1 {
		t.Fatalf("android = %q %d", j, n)
	}
	for _, said := range [][2]string{{"", "okhttp/4.9"}, {"windows", "iPhone"}} {
		if j, n := state(register(said[0], said[1])); j != "" || n != 0 {
			t.Fatalf("%v = %q %d, want unknown", said, j, n)
		}
	}

	// later use is noted, and never changes what they joined on
	id := register("android", "")
	seen := auth.PlatformSeen(pool)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(204) }))
	signedIn := auth.Require(tokens)(seen)
	for range 3 {
		req := httptest.NewRequest("GET", "/me", nil)
		req.Header.Set("Authorization", "Bearer "+testutil.Token(t, id))
		req.Header.Set(auth.PlatformHeader, "ios")
		rec := httptest.NewRecorder()
		signedIn.ServeHTTP(rec, req)
		if rec.Code != 204 {
			t.Fatalf("signed in = %d", rec.Code)
		}
	}
	if j, n := state(id); j != "android" || n != 2 {
		t.Fatalf("after using an iPhone = %q %d", j, n)
	}
}
