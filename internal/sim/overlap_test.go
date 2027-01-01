package sim

import (
	"math"
	"testing"

	"backend/internal/city"
	"backend/internal/learn"
)

// outline is a car as the client draws it, a little narrower: its edges are round.
type outline struct{ x, y, z, heading, length, width float64 }

func (s *Sim) outline(c *car) outline {
	width := 1.9
	switch c.kind {
	case Motorbike:
		width = 0.75
	case Truck:
		width = 2.3
	}
	pos, heading := s.pose(c)
	return outline{pos.X, pos.Y, pos.Z, heading, c.length(), width}
}

// overlap is how far two outlines reach into each other, or less than 0.
func overlap(a, b outline) float64 {
	if math.Abs(a.z-b.z) > 2 { // one is on a bridge
		return -1
	}
	least := math.Inf(1)
	for _, axis := range []float64{a.heading, a.heading + math.Pi/2, b.heading, b.heading + math.Pi/2} {
		reach := func(o outline) float64 {
			return o.length/2*math.Abs(math.Cos(o.heading-axis)) + o.width/2*math.Abs(math.Sin(o.heading-axis))
		}
		apart := math.Abs((a.x-b.x)*math.Cos(axis) + (a.y-b.y)*math.Sin(axis))
		least = min(least, reach(a)+reach(b)-apart)
	}
	return least
}

// No car may reach into another one, whichever lanes they are in. Sirens and
// those who make room for them pass closely on purpose, and the back of a bus
// swings out in a turn.
func TestCarsNeverOverlap(t *testing.T) {
	t.Parallel()
	const cell, touching = 15.0, 0.5
	s := New(city.Build(), MaxCars, 7)
	s.SetController(Learned{learn.Trained()})
	for range int(600 / Step) {
		s.step()
		if s.steps%5 != 0 {
			continue
		}
		near := map[[2]int][]*car{}
		for _, c := range s.cars {
			if c.state != Driving || c.siren || c.aside != 0 || c.kind == Bus {
				continue
			}
			a := s.outline(c)
			x, y := int(math.Floor(a.x/cell)), int(math.Floor(a.y/cell))
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					for _, other := range near[[2]int{x + dx, y + dy}] {
						if deep := overlap(a, s.outline(other)); deep > touching {
							t.Errorf("step %d: cars %d and %d overlap by %.1f m", s.steps, c.id, other.id, deep)
						}
					}
				}
			}
			near[[2]int{x, y}] = append(near[[2]int{x, y}], c)
		}
	}
}
