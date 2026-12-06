package release

import (
	"context"
	"slices"
	"time"

	"github.com/blacmusic/backend/internal/rotate"
)

// featuredMost is more picks than the team will ever feature.
const featuredMost = 500

// arrangeFeatured orders the picks, given in the team's order, for the day of now: those featured in the last two days
// lead, the newest first; the others keep the team's order but start one further along each day, so every pick has a
// day at the front of them.
func arrangeFeatured(list []*Release, featuredAt map[string]time.Time, now time.Time) []*Release {
	var fresh, others []*Release
	for _, r := range list {
		if at, ok := featuredAt[r.ID]; ok && now.Sub(at) < rotate.Fresh {
			fresh = append(fresh, r)
		} else {
			others = append(others, r)
		}
	}
	slices.SortStableFunc(fresh, func(a, b *Release) int { return featuredAt[b.ID].Compare(featuredAt[a.ID]) })
	return append(append(make([]*Release, 0, len(list)), fresh...), rotate.Turn(others, rotate.Day(now))...)
}

// todaysFeatured is a page of the picks in today's order.
func (s *Store) todaysFeatured(ctx context.Context, list []*Release, limit, offset int) ([]*Release, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, featured_at FROM albums WHERE featured_position IS NOT NULL AND featured_at IS NOT NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	at := map[string]time.Time{}
	for rows.Next() {
		var id string
		var when time.Time
		if err := rows.Scan(&id, &when); err != nil {
			return nil, err
		}
		at[id] = when
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return rotate.Page(arrangeFeatured(list, at, time.Now()), limit, offset), nil
}
