package sweeper

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/blacmusic/backend/internal/testutil"
)

func TestTheFirstSweeperIsAddedOnceAndServed(t *testing.T) {
	pool := testutil.Pool(t)
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	exec(`DELETE FROM sweepers`)
	exec(`UPDATE sweeper_settings SET seeded = false, every_songs = 5`)
	h := NewHandler(pool, "https://music.test")
	r := chi.NewRouter()
	r.Get("/v1/sweeper", h.Config)
	r.Get("/v1/sweeper/{file}", h.Audio)
	get := func(path, byteRange string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		if byteRange != "" {
			req.Header.Set("Range", byteRange)
		}
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, req)
		return rec
	}
	config := func() string { return strings.TrimSpace(get("/v1/sweeper", "").Body.String()) }
	const off = `{"everySongs":0,"sweeper":null,"sweepers":[]}`
	if got := config(); got != off {
		t.Fatalf("with none = %s", got)
	}
	for range 2 {
		if err := Seed(ctx, pool); err != nil {
			t.Fatal(err)
		}
	}
	if got := config(); !strings.Contains(got, `"everySongs":5`) || strings.Count(got, "https://music.test/v1/sweeper/"+firstID+".mp3") != 2 {
		t.Fatalf("seeded = %s", got)
	}
	path := "/v1/sweeper/" + firstID + ".mp3"
	whole := get(path, "")
	if whole.Code != 200 || whole.Header().Get("Content-Type") != "audio/mpeg" || whole.Body.Len() != len(firstAudio) {
		t.Fatalf("audio = %d %v %d", whole.Code, whole.Header(), whole.Body.Len())
	}
	if part := get(path, "bytes=0-1"); part.Code != 206 || part.Body.Len() != 2 {
		t.Fatalf("range = %d %d", part.Code, part.Body.Len())
	}
	for _, other := range []string{"/v1/sweeper/other.mp3", "/v1/sweeper/" + firstID} {
		if code := get(other, "").Code; code != 404 {
			t.Fatalf("%s = %d", other, code)
		}
	}
	exec(`UPDATE sweeper_settings SET every_songs = 0`)
	if got := config(); got != off {
		t.Fatalf("switched off = %s", got)
	}
	exec(`DELETE FROM sweepers`)
	if err := Seed(ctx, pool); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM sweepers`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("a deleted one must stay deleted: %d %v", n, err)
	}
	exec(`UPDATE sweeper_settings SET every_songs = 5`)
}
