package server

import (
	"context"
	"testing"

	"github.com/blacmusic/backend/internal/showcase"
	"github.com/blacmusic/backend/internal/testutil"
)

func TestTheHomePageReadsTheCatalogue(t *testing.T) {
	pool := testutil.Pool(t)
	owner := testutil.User(t, pool, "user", true)
	artist := testutil.Artist(t, pool, owner, testutil.Unique("Home"), testutil.GiB)
	rel := testutil.Release(t, pool, artist, "R", "album", "public")
	testutil.ReadyTrack(t, pool, owner, artist, rel, "S", 1, "public")
	live, err := homeLive(pool, showcase.NewStore(pool, "http://api.test"))(context.Background())
	if err != nil || live.Songs < 1 || live.Artists < 1 || live.Releases < 1 {
		t.Fatalf("live = %+v %v", live, err)
	}
}
