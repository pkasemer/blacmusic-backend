package appeal

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/blacmusic/backend/internal/auth"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestASuspendedPersonCanSeeWhyAndAskAgain(t *testing.T) {
	pool := testutil.Pool(t)
	ctx := context.Background()
	s := New(pool, testutil.Secret, "https://music.test")
	user := testutil.User(t, pool, "user", true)
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(ctx, q, args...); err != nil {
			t.Fatal(err)
		}
	}
	call := func(h http.HandlerFunc, body map[string]string, want int) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		rec := httptest.NewRecorder()
		h(rec, httptest.NewRequest("POST", "/", bytes.NewReader(b)))
		if rec.Code != want {
			t.Fatalf("%v = %d %s, want %d", body, rec.Code, rec.Body, want)
		}
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return out
	}
	if u := s.URL(ctx, user); u != "" {
		t.Fatalf("no link without a suspension: %s", u)
	}
	exec(`UPDATE users SET banned_at = now(), ban_reason = 'internal: spam farm', ban_public_reason = 'Repeated spam' WHERE id = $1`, user)

	// every refusal of a proven account carries the link
	tokens := auth.NewTokenService(testutil.Secret, time.Minute)
	bans := auth.NewBanCache(pool, time.Minute)
	bans.Appeal = s.URL
	access, _, _ := tokens.NewAccess(user)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", "/me", nil)
	req.Header.Set("Authorization", "Bearer "+access)
	auth.RequireWith(tokens, bans)(http.NotFoundHandler()).ServeHTTP(rec, req)
	var refusal struct {
		Error struct {
			Code    string `json:"code"`
			Details struct {
				AppealURL string `json:"appealUrl"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &refusal)
	link := refusal.Error.Details.AppealURL
	if rec.Code != 403 || refusal.Error.Code != "account_banned" || !strings.HasPrefix(link, "https://music.test/appeal#") {
		t.Fatalf("refusal = %d %s", rec.Code, rec.Body)
	}
	token := link[strings.Index(link, "#")+1:]

	got := call(s.Status, map[string]string{"token": token}, 200)
	raw, _ := json.Marshal(got)
	if got["reason"] != "Repeated spam" || got["canSend"] != true || got["request"] != nil || strings.Contains(string(raw), "internal") {
		t.Fatalf("status = %s", raw)
	}
	for _, bad := range []string{"", "x.y", token + "a", token[1:], access, New(pool, "another-secret-of-enough-length-000", "x").token(user, time.Now(), time.Now().Add(time.Hour))} {
		call(s.Status, map[string]string{"token": bad}, 404)
	}
	call(s.Submit, map[string]string{"token": token, "message": "no"}, 422)
	call(s.Submit, map[string]string{"token": token, "message": "Please look again, this was a mistake."}, 201)
	call(s.Submit, map[string]string{"token": token, "message": "Please look again, once more."}, 409)
	if got := call(s.Status, map[string]string{"token": token}, 200); got["canSend"] != false || got["request"].(map[string]any)["open"] != true {
		t.Fatalf("after sending = %v", got)
	}
	var kept int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM inquiries WHERE user_id = $1 AND topic = 'ban_appeal' AND email <> ''`, user).Scan(&kept); err != nil || kept != 1 {
		t.Fatalf("kept = %d %v", kept, err)
	}
	// closed and still suspended: another after a week
	exec(`UPDATE inquiries SET status = 'closed' WHERE user_id = $1`, user)
	call(s.Submit, map[string]string{"token": token, "message": "Please look again, once more."}, 409)
	exec(`UPDATE inquiries SET created_at = now() - interval '8 days' WHERE user_id = $1`, user)
	exec(`UPDATE users SET banned_at = now() - interval '30 days' WHERE id = $1`, user)
	call(s.Status, map[string]string{"token": token}, 404) // made for the earlier time of suspension
	fresh := s.URL(ctx, user)
	call(s.Submit, map[string]string{"token": fresh[strings.Index(fresh, "#")+1:], "message": "Please look again, once more."}, 201)

	var at time.Time
	if err := pool.QueryRow(ctx, `SELECT banned_at FROM users WHERE id = $1`, user).Scan(&at); err != nil {
		t.Fatal(err)
	}
	call(s.Status, map[string]string{"token": s.token(user, at, time.Now().Add(-time.Second))}, 404) // expired
	exec(`UPDATE users SET banned_at = NULL WHERE id = $1`, user)
	call(s.Status, map[string]string{"token": fresh[strings.Index(fresh, "#")+1:]}, 404) // lifted
	exec(`DELETE FROM users WHERE id = $1`, user)
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM inquiries WHERE user_id = $1`, user).Scan(&kept); err != nil || kept != 0 {
		t.Fatalf("requests go with the account: %d %v", kept, err)
	}
}
