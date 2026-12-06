// Package rotate gives the home screen's featured lists their daily turn.
package rotate

import "time"

// Kampala keeps the same time all year.
var zone = time.FixedZone("EAT", 3*60*60)

// Fresh is how long something new leads before it joins the turns.
const Fresh = 48 * time.Hour

// DayStart is the midnight in Kampala that began the day of t.
func DayStart(t time.Time) time.Time {
	y, m, d := t.In(zone).Date()
	return time.Date(y, m, d, 0, 0, 0, 0, zone)
}

// Day numbers the days in Kampala, one after another.
func Day(t time.Time) int {
	return int((DayStart(t).Unix() + 3*60*60) / 86400)
}

// Turn returns list starting at position by, wrapping round.
func Turn[T any](list []T, by int) []T {
	if len(list) == 0 {
		return list
	}
	by %= len(list)
	return append(append(make([]T, 0, len(list)), list[by:]...), list[:by]...)
}

// Page cuts one page out of list.
func Page[T any](list []T, limit, offset int) []T {
	from := min(max(offset, 0), len(list))
	return list[from:min(from+max(limit, 0), len(list))]
}
