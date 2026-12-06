package push

import (
	"context"
	"testing"

	"github.com/blacmusic/backend/internal/testutil"
)

func TestSuspendedAccountsGetNoNotifications(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	u := testutil.User(t, e.pool, "user", true)
	token := tok("ban" + u[:6])
	if err := e.st.Register(ctx, u, token, "android", ""); err != nil {
		t.Fatal(err)
	}
	m := Message{Title: "T", Body: "B", Type: TypeTransfer, ID: "tr_1"}
	if n, err := Enqueue(ctx, e.pool, u, CategoryReleases, m, ""); err != nil || n != 1 {
		t.Fatalf("before = %d %v", n, err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE users SET banned_at = now() WHERE id = $1`, u); err != nil {
		t.Fatal(err)
	}
	if n, err := Enqueue(ctx, e.pool, u, CategoryReleases, m, ""); err != nil || n != 0 {
		t.Fatalf("while suspended = %d %v", n, err)
	}
	NewSender(e.pool, nil, true).Tick(ctx)
	if got := e.status(token); len(got) != 1 || got[0] != "pending" {
		t.Fatalf("a waiting one must not be sent: %v", got)
	}
}
