package sim

import (
	"reflect"
	"testing"

	"backend/internal/city"
)

func run(s *Sim, minutes float64) {
	for range int(minutes * 60 / Step) {
		s.step()
	}
}

func TestCloneGoesOnIdentically(t *testing.T) {
	t.Parallel()
	a := New(city.Build(), 800, 1)
	run(a, 4)
	a.SetRain(true)
	run(a, 0.2) // half wet
	b := a.Clone()
	run(a, 4)
	run(b, 4)
	if !reflect.DeepEqual(a.Frame(), b.Frame()) || a.trips != b.trips {
		t.Fatal("a copy took another course")
	}
	run(b, 0.5)
	if reflect.DeepEqual(a.Frame(), b.Frame()) {
		t.Fatal("moving the copy moved the original")
	}
	was, now := a.Stats().Stood, b.Stats().Stood
	more := 0
	for i := range was {
		if now[i] < was[i] {
			t.Fatal("standing time went down")
		}
		more += now[i] - was[i]
	}
	if limit := 800 * 30; more == 0 || more > limit {
		t.Fatalf("800 cars stood %d s in half a minute, want 1 to %d", more, limit)
	}
}

func TestClosedStreetEmptiesAndTrafficGoesOn(t *testing.T) {
	t.Parallel()
	c := city.Build()
	a := New(c, 1500, 1)
	run(a, 5)
	for _, pick := range []int{40, 150, 260} {
		s := a.Clone()
		for s.ScheduleClosure(pick, false, 0, 0) != nil {
			pick++
		}
		if a.closed[pick] {
			t.Fatal("closing a street in the copy closed it in the original")
		}
		run(s, 3)
		entered, before := 0, make([]int, len(s.cars))
		for i, c := range s.cars {
			before[i] = c.lane
		}
		trips := s.trips
		for range int(5 * 60 / Step) {
			s.step()
			for i, car := range s.cars {
				if car.lane != before[i] {
					link := c.Lanes[car.lane].Link
					if link >= 0 && s.closed[link] && c.Lanes[before[i]].Link < 0 {
						entered++
					}
					before[i] = car.lane
				}
			}
		}
		t.Logf("closed %s: %d cars entered anyway, %d trips", c.Roads[c.Links[pick].Road].Name, entered, s.trips-trips)
		if entered > 0 {
			t.Errorf("cars drove into closed link %d", pick)
		}
		if s.trips-trips < 300 {
			t.Errorf("only %d trips after closing link %d", s.trips-trips, pick)
		}
	}
}

// A jam must lead from the car, through cars that are really in the way, to
// one that waits for something else.
func TestJamsLeadToTheirStart(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), MaxCars, 1)
	run(s, 10)
	reasons := map[Reason]int{}
	known, held := s.jams()
	total := 0
	for _, n := range held {
		total += n
	}
	waiting := 0
	for _, c := range s.cars {
		if !c.stuck() {
			continue
		}
		waiting++
		j := s.jamOf(c)
		reasons[j.Why]++
		if j.Chain[0] != c.id || j.Chain[len(j.Chain)-1] != known[c].car.id {
			t.Fatalf("chain %v does not lead from %d to %d", j.Chain, c.id, known[c].car.id)
		}
	}
	if total != waiting {
		t.Errorf("%d cars counted in jams, %d waiting", total, waiting)
	}
	t.Logf("%d waiting, by reason: %v, worst: %+v", waiting, reasons, *s.worstJam())
	if reasons[ReasonLight] == 0 || reasons[ReasonMoving] > waiting/2 {
		t.Error("most jams have no real cause")
	}
}
