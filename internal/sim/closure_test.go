package sim

import (
	"errors"
	"testing"

	"backend/internal/city"
)

// A scheduled street stays in use until its time, empties, stays empty, and
// comes back into use.
func TestScheduledClosure(t *testing.T) {
	t.Parallel()
	for _, whole := range []bool{false, true} {
		s := New(city.Build(), 1500, 1)
		run(s, 4)
		link := 0
		for s.city.Roads[s.city.Links[link].Road].Class != city.Avenue || s.ScheduleClosure(link, whole, 60, 480) != nil {
			link++
		}
		if !errors.Is(s.ScheduleClosure(link, false, 0, 0), ErrAlreadyClosed) {
			t.Error("closed the same street twice")
		}
		state := func() ClosureView { return s.Stats().Closures[0] }
		run(s, 0.9)
		if c := state(); c.State != Planned || s.closed[link] {
			t.Fatalf("closed too early: %+v", c)
		}
		run(s, 0.2)
		t.Logf("whole %v: %d links, %d cars inside at the start", whole, len(state().Links), state().Inside)
		if c := state(); c.State == Planned {
			t.Fatal("did not start")
		}
		cleared := 0.0
		for ; state().State == Clearing && cleared < 6; cleared += 0.1 {
			run(s, 0.1)
		}
		t.Logf("empty after %.1f min", cleared)
		if state().State != Closed {
			t.Fatalf("%d cars never left", state().Inside)
		}
		for state().Ends > 10 {
			run(s, 0.1)
			if n := s.inside(state().Links); n > 0 {
				t.Fatalf("%d cars on a closed street", n)
			}
		}
		links := state().Links
		if whole && len(links) < 6 {
			t.Errorf("a whole street has only %d links", len(links))
		}
		quiet := 0.0
		for ; s.inside(links) == 0 && quiet < 5; quiet += 0.1 {
			run(s, 0.1)
		}
		t.Logf("back in use after %.1f min", quiet)
		if len(s.Stats().Closures) != 0 || quiet >= 5 {
			t.Error("the street did not come back into use")
		}
	}
}

// Two closures can be fine one at a time and cut the city apart together.
func TestScheduleNeverCutsTheCityApart(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1, 1)
	refused := 0
	for link := range s.city.Links {
		if err := s.ScheduleClosure(link, false, 0, 0); errors.Is(err, ErrCutsOff) {
			refused++
		}
	}
	t.Logf("closed %d stretches together before the rest had to stay open", len(s.closures))
	if !s.connected(s.closed) || refused == 0 {
		t.Error("the city fell apart")
	}
}
