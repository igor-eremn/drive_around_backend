package sim

import (
	"math"
	"testing"

	"backend/internal/city"
	"backend/internal/learn"
)

// Every junction must fit into the network's inputs, and every number must
// stay small.
func TestLookFitsEveryJunction(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), MaxCars, 1)
	run(s, 10)
	lights := 0
	for node := range s.signals {
		if !s.city.Nodes[node].Signal {
			continue
		}
		lights++
		coming := map[int]bool{}
		for phase := range phases {
			s.approaches(node, phase, func(lane int) { coming[s.city.Lanes[lane].Link] = true })
		}
		in := s.look(node)
		for j, link := range s.streets(node, s.signals[node].phase) {
			if link != none && math.Round(in[j*perStreet+perStreet-1]*3) != float64(len(s.city.Links[link].Lanes)) {
				t.Errorf("junction %d: doesn't see how wide street %d is", node, j)
			}
		}
		streets := 0.0
		for i, v := range in {
			if v < 0 || v > 1.5 || math.IsNaN(v) {
				t.Errorf("junction %d: input %d is %g", node, i, v)
			}
			if i < learn.Inputs-1 && i%perStreet == 0 {
				streets += v
			}
		}
		if int(streets) != len(coming) {
			t.Errorf("junction %d: sees %.0f of %d streets", node, streets, len(coming))
		}

		// The street with green comes first, whichever it is.
		s.signals[node].phase = 1 - s.signals[node].phase
		other := s.look(node)
		const half = streetsPerPhase * perStreet
		if [half]float64(in[:half]) != [half]float64(other[half:2*half]) || [half]float64(in[half:2*half]) != [half]float64(other[:half]) {
			t.Errorf("junction %d: the streets don't trade places with the green", node)
		}
		s.signals[node].phase = 1 - s.signals[node].phase
	}
	if lights == 0 {
		t.Fatal("no lights")
	}
}

// What a student hands over must be what really happened. Nothing is trained.
func TestStudentReportsWhatHappened(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1000, 2)
	var got []learn.Moment
	st := NewStudent(learn.New(1), 5, func(m learn.Moment) { got = append(got, m) })
	st.Explore = 0.3
	s.Practice(st, 300)

	seconds := func(m learn.Moment) int { return int(math.Round(math.Log(m.Later) / math.Log(stillMatters))) }
	age := func(in learn.Input) float64 { return in[learn.Inputs-1] * maxGreen }
	count, costly := [2]int{}, 0
	for _, m := range got {
		count[m.Choice]++
		if m.Cost > 0 {
			costly++
		}
		older := age(m.Next) - age(m.Seen)
		switch {
		case m.Cost < 0 || m.Later <= 0 || m.Later >= 1:
			t.Fatalf("impossible moment: %+v", m)
		case m.Choice == switchGreen && seconds(m) < 10:
			t.Fatalf("%d s between a switch and the next choice", seconds(m))
		// Obvious choices in between aren't handed over. From 10 s on, one may have been a switch.
		case m.Choice == keepGreen && seconds(m) < 10 && age(m.Next) < maxGreen && math.Abs(older-float64(seconds(m))) > 0.01:
			t.Fatalf("a kept green went from %.1f to %.1f s in %d s", age(m.Seen), age(m.Next), seconds(m))
		}
	}
	t.Logf("%d kept, %d switched, %d cost something", count[0], count[1], costly)
	if count[0] == 0 || count[1] == 0 || costly == 0 {
		t.Error("nothing to learn from")
	}
}

// Without random tries, practice is the same as the real thing.
func TestPracticeMatchesTheRealThing(t *testing.T) {
	t.Parallel()
	world, net := city.Build(), learn.New(1)
	a, b := New(world, 800, 3), New(world, 800, 3)
	a.Practice(NewStudent(net, 1, func(learn.Moment) {}), 240)
	b.SetController(Learned{net})
	b.Advance(steps(240))
	for i := range a.cars {
		if a.cars[i].s != b.cars[i].s || a.cars[i].lane != b.cars[i].lane {
			t.Fatalf("car %d is somewhere else", i)
		}
	}
}

// Driving slower than usual must cost something, and standing the most.
func TestSlowingDownCosts(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1000, 4)
	run(s, 5)
	at := func(share float64) (total float64) {
		for _, c := range s.cars {
			c.held, c.v = 0, share*s.city.Lanes[c.lane].Speed*c.pace
		}
		for node := range s.signals {
			total += s.cost(node)
		}
		return total
	}
	free, half, standing := at(1), at(0.5), at(0)
	if free > 1e-9 || half <= 0 || math.Abs(standing-2*half) > 1e-9 {
		t.Errorf("driving freely costs %g, at half speed %g, standing %g", free, half, standing)
	}
}

// When only one street has cars near, it gets green whatever the network says.
// If none is near, cars that arrive soon count instead.
func TestObviousChoicesIgnoreTheNetwork(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 300, 5)
	run(s, 4)
	always := &learn.Network{}
	always[learn.Size-1] = -1 // switching always looks cheaper
	never := &learn.Network{} // a tie keeps the green
	kept, switched, early := 0, 0, 0
	for node := range 10 * len(s.signals) { // ten moments, a minute apart
		if node%len(s.signals) == 0 {
			run(s, 1)
		}
		node %= len(s.signals)
		if !s.city.Nodes[node].Signal {
			continue
		}
		var near, soonThere [phases]int
		for phase := range phases {
			s.approaches(node, phase, func(lane int) {
				for _, c := range s.onLane[lane] {
					if s.nextConnector(c) == none {
						continue // parks here, or must change lanes first
					}
					left := s.city.Lanes[lane].Path.Len() - c.s
					if left <= pressureReach {
						near[phase]++
					}
					if left/max(1, c.v) < soon {
						soonThere[phase]++
					}
				}
			})
		}
		cars := near
		if near == [phases]int{} {
			cars = soonThere
			if (cars[0] > 0) != (cars[1] > 0) {
				early++
			}
		}
		green, red := cars[s.signals[node].phase], cars[1-s.signals[node].phase]
		switch {
		case green > 0 && red == 0:
			kept++
			if (Learned{always}).wantsSwitch(s, node) {
				t.Errorf("junction %d: turns red for the only street with cars", node)
			}
		case green == 0 && red > 0:
			switched++
			if !(Learned{never}).wantsSwitch(s, node) {
				t.Errorf("junction %d: stays green for an empty street", node)
			}
		case !(Learned{always}).wantsSwitch(s, node) || (Learned{never}).wantsSwitch(s, node):
			t.Errorf("junction %d: the network doesn't decide", node)
		}
	}
	t.Logf("%d kept, %d switched, %d for a car further away", kept, switched, early)
	if kept == 0 || switched == 0 || early == 0 {
		t.Errorf("not tested: %d kept, %d switched, %d for a car further away", kept, switched, early)
	}
}
