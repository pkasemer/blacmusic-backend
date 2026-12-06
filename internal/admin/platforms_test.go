package admin

import (
	"context"
	"testing"

	"github.com/blacmusic/backend/internal/testutil"
)

func TestTheTeamSeesWhatPeopleUse(t *testing.T) {
	f := setupFull(t)
	pool, ctx := f.h.pool, context.Background()
	known, older := testutil.User(t, pool, "user", true), testutil.User(t, pool, "user", true)
	for _, q := range []string{
		`UPDATE users SET signup_platform = 'ios' WHERE id = '` + known + `'`,
		`INSERT INTO user_platforms (user_id, platform) VALUES ('` + known + `', 'ios')`,
		`INSERT INTO push_tokens (token, user_id, platform, device_name) VALUES ('ExponentPushToken[` + older + `]', '` + older + `', 'android', 'Tecno')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	get := func(id string) map[string]any {
		t.Helper()
		code, out := call(f.r, "GET", "/admin/users/"+id, f.adminT, nil)
		if code != 200 {
			t.Fatalf("user = %d %v", code, out)
		}
		return out
	}
	u := get(known)
	if u["joinedOn"] != "ios" || len(u["platforms"].([]any)) != 1 || u["devices"].([]any)[0].(map[string]any)["source"] != "app" {
		t.Fatalf("known = %v", u)
	}
	u = get(older)
	d := u["devices"].([]any)[0].(map[string]any)
	if u["joinedOn"] != nil || u["platforms"].([]any)[0] != "android" || d["source"] != "notifications" || d["deviceName"] != "Tecno" {
		t.Fatalf("older = %v", u)
	}
	code, list := call(f.r, "GET", "/admin/users?q="+older, f.adminT, nil)
	row := map[string]any{}
	if code == 200 && len(list["users"].([]any)) == 1 {
		row = list["users"].([]any)[0].(map[string]any)
	}
	if row["joinedOn"] != nil || row["platforms"] == nil {
		t.Fatalf("list = %d %v", code, list)
	}
}
