package sim

import (
	"testing"

	"backend/internal/city"
)

// check fails the test if the traffic is in a state that can't happen.
func check(t *testing.T, s *Sim) {
	t.Helper()
	for lane, cars := range s.onLane {
		for i, c := range cars {
			if c.lane != lane {
				t.Fatalf("step %d: car %d is listed on lane %d but is on %d", s.steps, c.id, lane, c.lane)
			}
			// A car easing into its curb spot is already beside the lane.
			if i > 0 && c.side < 2 && c.s > cars[i-1].tail()+0.5 {
				t.Fatalf("step %d: car %d overlaps car %d on lane %d by %.1f m",
					s.steps, c.id, cars[i-1].id, lane, c.s-cars[i-1].tail())
			}
		}
	}
	for a, claimed := range s.claims {
		if len(claimed) == 0 {
			continue
		}
		for _, b := range s.city.Lanes[a].Conflicts {
			if len(s.claims[b]) > 0 {
				t.Fatalf("step %d: crossing paths %d and %d are both in use", s.steps, a, b)
			}
		}
	}
}

func TestTrafficKeepsMoving(t *testing.T) {
	s := New(city.Build(), 300)
	const minutes = 20
	last := 0
	for m := range minutes {
		for range int(60 / Step) {
			s.step()
			check(t, s)
		}
		if m >= 5 && s.trips == last {
			t.Fatalf("no trip finished in minute %d", m)
		}
		last = s.trips
	}
	for _, c := range s.cars {
		if c.state == Driving && c.held > 300 {
			t.Errorf("car %d has been stuck for %.0f s", c.id, c.held)
		}
	}
	t.Logf("%d trips in %d minutes", s.trips, minutes)
}
