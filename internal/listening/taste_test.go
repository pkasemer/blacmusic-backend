package listening

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/blacmusic/backend/internal/auth"
	"github.com/blacmusic/backend/internal/recommend"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestTasteExclusions(t *testing.T) {
	pool := testutil.Pool(t)
	ctx := context.Background()
	h := NewHandler(pool)
	r := chi.NewRouter()
	r.Use(auth.Require(auth.NewTokenService(testutil.Secret, time.Minute)))
	r.Get("/x", h.TasteExclusions)
	r.Put("/x/{trackId}", h.ExcludeFromTaste)
	r.Delete("/x/{trackId}", h.IncludeInTaste)

	owner := testutil.User(t, pool, "user", true)
	artist := testutil.Artist(t, pool, owner, testutil.Unique("Excluded"), testutil.GiB)
	rel := testutil.Release(t, pool, artist, "R", "album", "public")
	var songs []string
	for range 3 {
		id, _ := testutil.ReadyTrack(t, pool, owner, artist, rel, "S", 10, "public")
		songs = append(songs, id)
	}
	user, other := testutil.User(t, pool, "user", true), testutil.User(t, pool, "user", true)
	call := func(who, method, path string, want int) []string {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set("Authorization", "Bearer "+testutil.Token(t, who))
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("%s %s = %d %s", method, path, rec.Code, rec.Body)
		}
		var out struct {
			TrackIDs []string `json:"trackIds"`
		}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		if want == 200 && out.TrackIDs == nil {
			t.Fatalf("trackIds must be a list: %s", rec.Body)
		}
		return out.TrackIDs
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	// everything a listener can do with a song
	var list string
	if err := pool.QueryRow(ctx, `INSERT INTO playlists (owner_id, name) VALUES ($1, 'Mine') RETURNING id`, user).Scan(&list); err != nil {
		t.Fatal(err)
	}
	for i, u := range []string{user, other} {
		exec(`INSERT INTO plays (user_id, track_id, artist_id, release_id, listened_sec) VALUES ($1, $2, $3, $4, 60)`, u, songs[0], artist, rel)
		exec(`INSERT INTO library_tracks (user_id, track_id) VALUES ($1, $2)`, u, songs[0])
		exec(`INSERT INTO listening_events (user_id, event_id, type, at, session_id, track_id, outcome, completion, capture)
			VALUES ($1, $2, 'listen', now(), 's', $3, 'completed', 100, 2)`, u, []string{"a", "b"}[i], songs[0])
	}
	exec(`INSERT INTO playlist_items (playlist_id, track_id, position, added_by) VALUES ($1, $2, 0, $3)`, list, songs[0], user)
	known := func(who string) bool {
		t.Helper()
		p, err := recommend.LoadProfile(ctx, pool, who)
		if err != nil {
			t.Fatal(err)
		}
		_, ok := p.History[songs[0]]
		return ok
	}
	offered := func(who string) bool {
		t.Helper()
		res, err := recommend.Mix(ctx, pool, who, songs[1], nil, 50, "t")
		if err != nil {
			t.Fatal(err)
		}
		return slices.ContainsFunc(res.Picks, func(p recommend.Pick) bool { return p.TrackID == songs[0] })
	}
	if !known(user) || !offered(user) {
		t.Fatal("before: it counts and can be suggested")
	}

	call(user, "DELETE", "/x/"+songs[0], 204) // not excluded
	for range 2 {
		call(user, "PUT", "/x/"+songs[0], 204)
	}
	call(user, "PUT", "/x/trk_nothing", 204)
	if got := call(user, "GET", "/x", 200); !slices.Equal(got, []string{songs[0]}) {
		t.Fatalf("list = %v", got)
	}
	if got := call(other, "GET", "/x", 200); len(got) != 0 {
		t.Fatalf("someone else's list = %v", got)
	}
	if known(user) || offered(user) {
		t.Fatal("excluded: it must not count or be suggested")
	}
	if !known(other) || !offered(other) {
		t.Fatal("other listeners are not affected")
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM plays WHERE user_id = $1) + (SELECT count(*) FROM library_tracks WHERE user_id = $1)
		+ (SELECT count(*) FROM playlist_items WHERE playlist_id = $2)`, user, list).Scan(&kept); err != nil || kept != 3 {
		t.Fatalf("plays, likes and playlists stay: %d %v", kept, err)
	}

	call(user, "DELETE", "/x/"+songs[0], 204)
	if !known(user) || !offered(user) {
		t.Fatal("included again: its history counts again")
	}
	call(user, "PUT", "/x/"+songs[0], 204)
	exec(`DELETE FROM users WHERE id = $1`, user)
	if got := call(user, "GET", "/x", 200); len(got) != 0 {
		t.Fatalf("goes with the account: %v", got)
	}
}
