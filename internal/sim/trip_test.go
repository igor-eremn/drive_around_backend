package sim

import (
	"testing"

	"backend/internal/city"
)

// Drivers who don't know the traffic once drove around the same block up to 32
// times: they missed their lane, or came back to the full street they had left.
func TestDriversDontCircle(t *testing.T) {
	t.Parallel()
	w := city.Build()
	s := New(w, 2000, 71)
	s.SetNavigation(0)
	seen := make([]map[int]bool, 2000) // links of the running trip
	last := make([]int, 2000)
	trips, circled := 0, 0
	repeats := make([]int, 2000)
	for range steps(15 * 60) {
		s.step()
		for i, c := range s.cars {
			if c.state == Parked {
				if seen[i] != nil {
					trips++
					if repeats[i] > 0 {
						circled++
					}
				}
				seen[i], repeats[i], last[i] = nil, 0, none
				continue
			}
			if seen[i] == nil {
				seen[i] = map[int]bool{}
			}
			if link := w.Lanes[c.lane].Link; link >= 0 && link != last[i] {
				if seen[i][link] {
					repeats[i]++
				}
				if repeats[i] > 12 {
					t.Fatalf("car %d keeps circling", i)
				}
				seen[i][link], last[i] = true, link
			}
		}
	}
	if trips < 1000 || circled*100 > trips {
		t.Fatalf("%d of %d trips drove a block twice, want at most 1%%", circled, trips)
	}
}
