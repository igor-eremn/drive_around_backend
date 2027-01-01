package sim

import (
	"reflect"
	"testing"

	"backend/internal/city"
)

// Everyone gets to work and home again, without overlaps, and nobody loses or
// shares a place at the curb.
func TestRushHourGoesBothWays(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1000, 1)
	run(s, 3)
	s.SetRush(true)
	copied := s.Clone()
	turned, direction := 0, toWork
	for range steps(50 * 60) {
		s.step()
		check(t, s)
		if s.rush == direction {
			continue
		}
		for _, c := range s.cars {
			if c.state == Parked && c.garage != s.garages[c.spot] && c.commutes() {
				t.Fatalf("car %d parks at a garage without driving in", c.id)
			}
		}
		if s.rushTook < steps(5*60) {
			t.Errorf("the way took only %d steps", s.rushTook)
		}
		direction = s.rush
		if turned++; turned == 2 {
			break
		}
	}
	if turned < 2 {
		t.Fatal("not everyone got to work and home")
	}
	places := 0
	for _, taken := range s.taken {
		if taken {
			places++
		}
	}
	own := 0
	for _, c := range s.cars {
		if !c.garage {
			own++
		}
	}
	if places != own {
		t.Errorf("%d places are taken by %d cars", places, own)
	}
	run(copied, float64(s.steps-copied.steps)*Step/60)
	if !reflect.DeepEqual(s.Frame(), copied.Frame()) {
		t.Error("a copy took another course")
	}

	s.SetRush(false)
	run(s, 8)
	inside := 0
	for _, c := range s.cars {
		if c.state == Parked && (c.garage || c.dwell > leaveWithin) {
			inside++
		}
	}
	if inside > 0 {
		t.Errorf("%d cars are still waiting for the next rush hour", inside)
	}
}
