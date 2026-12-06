package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/blacmusic/backend/internal/sweeper"
)

func TestTheTeamManagesSweepers(t *testing.T) {
	f := setupFull(t)
	pool, ctx := f.h.pool, context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM sweepers`); err != nil {
		t.Fatal(err)
	}
	mp3, err := os.ReadFile("../sweeper/sweeper.mp3")
	if err != nil {
		t.Fatal(err)
	}
	upload := func(filename, name string, data []byte, want int) map[string]any {
		t.Helper()
		var body bytes.Buffer
		form := multipart.NewWriter(&body)
		part, _ := form.CreateFormFile("file", filename)
		part.Write(data) //nolint:errcheck
		if name != "" {
			form.WriteField("name", name) //nolint:errcheck
		}
		form.Close()
		req := httptest.NewRequest("POST", "/admin/sweepers", &body)
		req.Header.Set("Content-Type", form.FormDataContentType())
		req.Header.Set("Authorization", "Bearer "+f.adminT)
		rec := httptest.NewRecorder()
		f.r.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Fatalf("upload %s = %d %s, want %d", filename, rec.Code, rec.Body, want)
		}
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	process := func() {
		t.Helper()
		if did, err := sweeper.ProcessOne(ctx, pool, "ffmpeg", "ffprobe"); !did || err != nil {
			t.Fatalf("process = %v %v", did, err)
		}
	}
	do := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		code, out := call(f.r, method, path, f.adminT, body)
		if code != want {
			t.Fatalf("%s %s = %d %v, want %d", method, path, code, out, want)
		}
		return out
	}
	first := func() map[string]any {
		t.Helper()
		list := do("GET", "/admin/sweepers", nil, 200)["sweepers"].([]any)
		return list[0].(map[string]any)
	}

	upload("big.mp3", "", make([]byte, maxSweeperBytes+1), 413)
	upload("empty.mp3", "", nil, 422)
	got := upload("Evening jingle.mp3", "", mp3, 202)
	id := got["id"].(string)
	if got["status"] != "processing" || got["name"] != "Evening jingle" || got["active"] != false || got["url"] != nil {
		t.Fatalf("uploaded = %v", got)
	}
	do("PATCH", "/admin/sweepers/"+id, map[string]any{"active": true}, 409)
	process()
	s := first()
	if s["status"] != "ready" || s["url"] != "http://api.test/v1/sweeper/"+id+".mp3" || s["durationMs"].(float64) < 6500 ||
		s["durationMs"].(float64) > 7500 || s["loudnessLufs"] == nil || s["active"] != false {
		t.Fatalf("converted = %v", s)
	}
	if s := do("PATCH", "/admin/sweepers/"+id, map[string]any{"active": true, "name": "Jingle"}, 200); s["active"] != true || s["name"] != "Jingle" {
		t.Fatalf("switched on = %v", s)
	}
	do("PATCH", "/admin/sweepers/"+id, map[string]any{}, 422)
	do("PATCH", "/admin/sweepers/nothing", map[string]any{"active": false}, 404)
	for _, bad := range []any{-1, 101, nil} {
		do("PUT", "/admin/sweepers/settings", map[string]any{"everySongs": bad}, 422)
	}
	do("PUT", "/admin/sweepers/settings", map[string]any{"everySongs": 3}, 200)
	if do("GET", "/admin/sweepers", nil, 200)["everySongs"] != 3.0 {
		t.Fatal("the setting was not kept")
	}
	do("PUT", "/admin/sweepers/settings", map[string]any{"everySongs": 5}, 200)
	do("DELETE", "/admin/sweepers/"+id, nil, 204)
	do("DELETE", "/admin/sweepers/"+id, nil, 404)
	if f.audit("sweeper.upload", id) != 1 || f.audit("sweeper.change", id) != 1 || f.audit("sweeper.delete", id) != 1 {
		t.Fatal("changes must be in the audit log")
	}

	upload("notes.mp3", "Not audio", []byte("these are words, not sound"), 202)
	process()
	if s := first(); s["status"] != "failed" || s["error"] == "" || s["url"] != nil {
		t.Fatalf("not audio = %v", s)
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sweepers`); err != nil {
		t.Fatal(err)
	}
}
