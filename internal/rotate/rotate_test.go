package rotate

import (
	"slices"
	"testing"
	"time"
)

func TestTurns(t *testing.T) {
	list := []int{1, 2, 3}
	for by, want := range [][]int{{1, 2, 3}, {2, 3, 1}, {3, 1, 2}, {1, 2, 3}} {
		if got := Turn(list, by); !slices.Equal(got, want) {
			t.Fatalf("turn %d = %v", by, got)
		}
	}
	if len(Turn([]int{}, 4)) != 0 || !slices.Equal(Page(list, 2, 2), []int{3}) || len(Page(list, 2, 9)) != 0 {
		t.Fatal("empty and pages")
	}
	// the day changes at midnight in Kampala, which is 21:00 UTC
	before := time.Date(2026, 12, 3, 20, 59, 0, 0, time.UTC)
	after := before.Add(2 * time.Minute)
	if Day(after) != Day(before)+1 || Day(after.Add(23*time.Hour)) != Day(after) || !DayStart(after).Equal(time.Date(2026, 12, 3, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("days: %d %d %v", Day(before), Day(after), DayStart(after))
	}
}
