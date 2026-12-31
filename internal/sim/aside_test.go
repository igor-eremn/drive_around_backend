package sim

import (
	"math"
	"testing"

	"backend/internal/city"
)

// Sirens keep moving because others make room, and hardly ever touch anyone.
func TestDriversMakeRoom(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 2000, 4)
	s.SetCrashes(40)
	under, moving, passed, touched := 0, 0, 0, 0
	for range steps(20 * 60) {
		s.step()
		for i := range s.wrecks {
			w := &s.wrecks[i]
			if w.helper == none || w.there > 0 {
				continue
			}
			c := s.cars[w.helper]
			under++
			if c.v > 1 {
				moving++
			}
			if s.city.Lanes[c.lane].Link < 0 {
				continue
			}
			for _, other := range s.onLane[c.lane] {
				if other == c || other.tail() > c.s-0.3 || other.s < c.tail()+0.3 {
					continue
				}
				passed++
				if math.Abs(other.side-c.side) < 1.5 {
					touched++
				}
			}
		}
		for lane, cars := range s.onLane {
			for i := 1; i < len(cars); i++ {
				if cars[i].s > cars[i-1].s+1e-6 {
					t.Fatalf("lane %d is out of order", lane)
				}
			}
		}
	}
	t.Logf("%d steps under way, %d moving; %d beside someone, %d touching", under, moving, passed, touched)
	if moving*10 < under*8 {
		t.Error("sirens get stuck")
	}
	if passed < 100 || touched*20 > passed {
		t.Error("sirens don't pass, or drive through others")
	}
}
