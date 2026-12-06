package admin

import (
	"context"
	"testing"

	"github.com/blacmusic/backend/internal/testutil"
)

func TestTheTeamCanSetASongsTempo(t *testing.T) {
	f := setupFull(t)
	owner := testutil.User(t, f.h.pool, "user", true)
	art := testutil.Artist(t, f.h.pool, owner, testutil.Unique("Tempo"), testutil.GiB)
	rel := testutil.Release(t, f.h.pool, art, "R", "single", "public")
	song, _ := testutil.ReadyTrack(t, f.h.pool, owner, art, rel, "S", 1, "public")
	path := "/admin/tracks/" + song + "/tempo"

	expect := func(what string, status string, bpm any) {
		t.Helper()
		code, b := call(f.r, "GET", path, f.adminT, nil)
		if code != 200 || b["status"] != status || b["bpm"] != bpm {
			t.Fatalf("%s: %d %v, want %s %v", what, code, b, status, bpm)
		}
	}
	measure := func(bpm, confidence any) {
		t.Helper()
		if _, err := f.h.pool.Exec(context.Background(), `UPDATE tracks SET tempo_bpm = $2, tempo_confidence = $3, tempo_checked_at = now() WHERE id = $1`,
			song, bpm, confidence); err != nil {
			t.Fatal(err)
		}
	}
	used := func() (bpm *float64, confidence float64) {
		t.Helper()
		if err := f.h.pool.QueryRow(context.Background(), `SELECT tempo_bpm, tempo_confidence FROM rec_track_features WHERE track_id = $1`, song).
			Scan(&bpm, &confidence); err != nil {
			t.Fatal(err)
		}
		return
	}

	expect("new", "waiting", nil)
	measure(nil, nil)
	expect("no beat", "none", nil)
	measure(171.4, 0.1)
	expect("too unsure", "unclear", nil)
	measure(171.4, 0.9)
	expect("measured", "clear", 171.4)

	code, b := call(f.r, "PUT", path, f.adminT, map[string]any{"bpm": 85.72})
	if code != 200 || b["status"] != "set" || b["bpm"] != 85.7 || b["estimate"] != 171.4 || b["setBy"] == nil {
		t.Fatalf("set = %d %v", code, b)
	}
	if v, c := used(); v == nil || *v < 85.69 || *v > 85.71 || c != 1 {
		t.Fatalf("the engine reads %v %v, want what the team set", v, c)
	}
	if code, b := call(f.r, "PUT", path, f.adminT, map[string]any{"bpm": nil}); code != 200 || b["status"] != "clear" || b["setBy"] != nil {
		t.Fatalf("cleared = %d %v", code, b)
	}

	for _, bad := range []any{5, 900} {
		if code, _ := call(f.r, "PUT", path, f.adminT, map[string]any{"bpm": bad}); code != 400 {
			t.Errorf("%v accepted: %d", bad, code)
		}
	}
	if code, _ := call(f.r, "GET", "/admin/tracks/trk_none/tempo", f.adminT, nil); code != 404 {
		t.Errorf("unknown song = %d", code)
	}
	if code, _ := call(f.r, "PUT", path, testutil.Token(t, owner), map[string]any{"bpm": 100}); code != 403 {
		t.Errorf("the artist can set it: %d", code)
	}

	code, b = call(f.r, "GET", "/admin/recommendations/readiness", f.adminT, nil)
	songs, _ := b["songs"].(map[string]any)
	if code != 200 || songs["withTempo"].(float64) < 1 {
		t.Fatalf("readiness = %d %v", code, b)
	}
}
