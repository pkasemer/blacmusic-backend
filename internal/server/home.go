package server

import (
	"context"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/blacmusic/backend/internal/legal"
	"github.com/blacmusic/backend/internal/showcase"
)

// homeLive reads what the public home page shows: the showcase the team curates for signed-out visitors, and how much
// there is to play.
func homeLive(pool *pgxpool.Pool, picks *showcase.Store) func(context.Context) (legal.Live, error) {
	return func(ctx context.Context) (legal.Live, error) {
		var live legal.Live
		items, err := picks.Public(ctx)
		if err != nil {
			return live, err
		}
		for _, it := range items {
			live.Works = append(live.Works, legal.Work{Name: it.Name, Subtitle: it.Subtitle, Image: it.ImageURL, Artist: it.Kind == "artist"})
		}
		err = pool.QueryRow(ctx, `
			WITH playable AS (SELECT al.id, al.artist_id FROM albums al LEFT JOIN artists a ON a.id = al.artist_id
				WHERE al.visibility = 'public' AND a.banned_at IS NULL
				  AND EXISTS (SELECT 1 FROM tracks t WHERE t.album_id = al.id AND t.visibility = 'public'))
			SELECT (SELECT count(*) FROM rec_track_features), (SELECT count(DISTINCT artist_id) FROM playable), (SELECT count(*) FROM playable)`).
			Scan(&live.Songs, &live.Artists, &live.Releases)
		return live, err
	}
}
