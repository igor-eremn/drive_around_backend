package sim

import (
	"testing"

	"backend/internal/city"
)

// Every crash gets help, and the road opens again.
func TestCrashesGetHelp(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1500, 5)
	s.SetCrashes(60)
	crashes, helped, seconds, travel := 0, 0, 0, 0.0
	known := map[int]bool{}
	arrived := map[int]bool{}
	for range steps(30 * 60) {
		s.step()
		for i := range s.wrecks {
			w := &s.wrecks[i]
			if !known[w.since] {
				known[w.since] = true
				crashes++
			}
			if w.there > 0 && !arrived[w.since] {
				arrived[w.since] = true
				helped++
				travel += float64(w.there-w.since) * Step
			}
			seconds = max(seconds, int(float64(s.steps-w.since)*Step))
		}
	}
	busy := 0
	for _, c := range s.cars {
		if c.siren || c.crashed {
			busy++
		}
	}
	t.Logf("%d crashes, %d helped after %.0f s on average, longest %d s, %d trips", crashes, helped, travel/float64(max(1, helped)), seconds, s.trips)
	if crashes < 15 || helped*10 < crashes*8 || seconds > wreckStay+2 {
		t.Error("crashes don't get help")
	}
	if busy > 3*len(s.wrecks) {
		t.Errorf("%d cars busy with %d crashes", busy, len(s.wrecks))
	}
}

func TestCopyCrashesTheSame(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1500, 6)
	s.SetCrashes(60)
	for range steps(8 * 60) {
		s.step()
	}
	c := s.Clone()
	for range steps(4 * 60) {
		s.step()
		c.step()
	}
	for i := range s.cars {
		if s.cars[i].lane != c.cars[i].lane || s.cars[i].s != c.cars[i].s || s.cars[i].siren != c.cars[i].siren {
			t.Fatalf("car %d differs", i)
		}
	}
}
