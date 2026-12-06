package admin

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/blacmusic/backend/internal/inquiry"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestWhatPeopleSendReachesTheTeam(t *testing.T) {
	f := setupFull(t)
	pool, ctx := f.h.pool, context.Background()
	if _, err := pool.Exec(ctx, `DELETE FROM inquiries`); err != nil {
		t.Fatal(err)
	}
	public := inquiry.NewHandler(pool)
	send := func(body map[string]string, want int) {
		t.Helper()
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		public.Submit(rec, httptest.NewRequest("POST", "/v1/inquiries", bytes.NewReader(b)))
		if rec.Code != want {
			t.Fatalf("send %v = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
	}
	good := func(changes ...string) map[string]string {
		m := map[string]string{"topic": "career_translator", "name": " Akello ", "email": "akello@example.com", "phone": "+256 700 000000",
			"link": "https://example.com/work", "message": "I translate Acholi songs.\r\nHere is some of my work."}
		for i := 0; i < len(changes); i += 2 {
			m[changes[i]] = changes[i+1]
		}
		return m
	}
	for field, bad := range map[string]string{"topic": "nonsense", "name": "  ", "email": "akello", "phone": "call me", "link": "javascript:alert(1)", "message": "hi"} {
		send(good(field, bad), 422)
	}
	send(good("email", "Akello <akello@example.com>"), 422)
	send(good("message", strings.Repeat("a", 4001)), 422)
	send(good("website", "https://spam.example"), 201) // a program: nothing is kept
	send(good(), 201)
	send(good(), 201) // pressed twice

	do := func(method, path string, body any, want int) map[string]any {
		t.Helper()
		code, out := call(f.r, method, path, f.adminT, body)
		if code != want {
			t.Fatalf("%s %s = %d %v, want %d", method, path, code, out, want)
		}
		return out
	}
	got := do("GET", "/admin/inquiries", nil, 200)
	list := got["inquiries"].([]any)
	if len(list) != 1 || got["total"] != 1.0 || got["counts"].(map[string]any)["new"] != 1.0 {
		t.Fatalf("list = %v", got)
	}
	first := list[0].(map[string]any)
	id := first["id"].(string)
	if first["name"] != "Akello" || first["topicLabel"] != "Job: Lyrics Translator & Cultural Interpreter" || strings.Contains(first["excerpt"].(string), "\n") {
		t.Fatalf("summary = %v", first)
	}
	d := do("GET", "/admin/inquiries/"+id, nil, 200)
	if d["phone"] != "+256 700 000000" || d["link"] != "https://example.com/work" || d["message"] != "I translate Acholi songs.\nHere is some of my work." {
		t.Fatalf("detail = %v", d)
	}
	for query, want := range map[string]int{"status=new": 1, "status=closed": 0, "topic=career_translator": 1, "topic=general": 0, "q=acholi": 1, "q=100%25": 0} {
		if n := len(do("GET", "/admin/inquiries?"+query, nil, 200)["inquiries"].([]any)); n != want {
			t.Fatalf("%s = %d, want %d", query, n, want)
		}
	}
	do("GET", "/admin/inquiries?status=done", nil, 422)
	do("PATCH", "/admin/inquiries/"+id, map[string]any{}, 422)
	do("PATCH", "/admin/inquiries/"+id, map[string]any{"status": "done"}, 422)
	if d := do("PATCH", "/admin/inquiries/"+id, map[string]any{"status": "closed", "note": "answered"}, 200); d["status"] != "closed" || d["note"] != "answered" || d["handledBy"] == "" {
		t.Fatalf("changed = %v", d)
	}
	if code, _ := call(f.r, "GET", "/admin/inquiries", testutil.Token(t, testutil.User(t, pool, "user", true)), nil); code != 403 {
		t.Fatalf("a listener = %d", code)
	}
	do("GET", "/admin/inquiries/nothing", nil, 404)
	do("DELETE", "/admin/inquiries/"+id, nil, 204)
	do("DELETE", "/admin/inquiries/"+id, nil, 404)
	var leaked int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM admin_audit_log WHERE target_id = $1 AND (target_label || details::text) ILIKE '%akello%'`, id).Scan(&leaked); err != nil {
		t.Fatal(err)
	}
	if f.audit("inquiry.update", id) != 1 || f.audit("inquiry.delete", id) != 1 || leaked != 0 {
		t.Fatal("changes are logged, without who wrote")
	}
}
