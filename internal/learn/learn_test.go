package learn

import (
	"math"
	"math/rand/v2"
	"os"
	"path/filepath"
	"testing"
)

func randomInput(r *rand.Rand) (in Input) {
	for i := range in {
		in[i] = r.Float64()
	}
	return in
}

// The slope must match what really happens to the error when a weight moves.
func TestSlopeMatchesNudgingEveryWeight(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 1))
	for try := range 6 {
		n, in := New(uint64(try)), randomInput(r)
		choice := try % Choices
		target := n.Costs(&in)[choice] + []float64{0.4, -0.7, 5}[try%3] // also beyond the linear limit
		var slope, ignored Network
		n.addSlope(&in, choice, target, &slope)
		for i := range n {
			const nudge = 1e-6
			was := n[i]
			n[i] = was + nudge
			up := n.addSlope(&in, choice, target, &ignored)
			n[i] = was - nudge
			down := n.addSlope(&in, choice, target, &ignored)
			n[i] = was
			if real := (up - down) / (2 * nudge); math.Abs(real-slope[i]) > 1e-6 {
				t.Fatalf("weight %d: slope %g, really %g", i, slope[i], real)
			}
		}
	}
}

// A made-up problem with a known answer: five places in a row. Staying costs
// 0.5 every time. Walking on costs 1, but the last place is free forever. Only
// a learner that looks ahead walks.
func TestLearnsToLookAhead(t *testing.T) {
	const places, later = 5, 0.9
	see := func(place int) (in Input) {
		in[place] = 1
		return in
	}
	l := NewLearner(New(3), 2000, 3)
	r := rand.New(rand.NewPCG(4, 4))
	for range 2000 {
		place, choice := r.IntN(places), r.IntN(Choices)
		m := Moment{Seen: see(place), Choice: choice, Later: later, Cost: 0.5, Next: see(place)}
		if place == places-1 {
			m.Cost = 0
		} else if choice == 1 {
			m.Cost, m.Next = 1, see(place+1)
		}
		l.Remember(m)
	}
	for range 15000 {
		l.Learn()
	}
	best := 0.0 // from the last place backwards
	for place := places - 2; place >= 0; place-- {
		walk := 1 + later*best
		best = walk
		in := see(place)
		got := l.Net.Costs(&in)
		if got[1] >= got[0] {
			t.Errorf("place %d: stays, though walking costs %.2f and staying %.2f", place, walk, 0.5+later*best)
		}
		if math.Abs(got[1]-walk) > 0.1 || math.Abs(got[0]-(0.5+later*best)) > 0.1 {
			t.Errorf("place %d: expects %.2f, not %.2f and %.2f", place, got, 0.5+later*best, walk)
		}
	}
}

func TestMemoryForgetsTheOldest(t *testing.T) {
	l := NewLearner(New(1), 3, 1)
	for i := range 5 {
		l.Remember(Moment{Cost: float64(i)})
	}
	sum := 0.0
	for _, m := range l.memory {
		sum += m.Cost
	}
	if len(l.memory) != 3 || sum != 2+3+4 {
		t.Errorf("remembers %d moments with sum %.0f", len(l.memory), sum)
	}
}

func TestSaveAndLoad(t *testing.T) {
	path := filepath.Join(t.TempDir(), "net.json")
	n := New(7)
	if err := n.Save(path); err != nil {
		t.Fatal(err)
	}
	if got, err := Load(path); err != nil || *got != *n {
		t.Fatalf("came back different: %v", err)
	}
	for _, bad := range []string{`{`, `{}`, `{"inputs":21,"hidden":32,"weights":[1,2]}`} {
		if err := os.WriteFile(path, []byte(bad), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(path); err == nil {
			t.Errorf("accepted %s", bad)
		}
	}
}
