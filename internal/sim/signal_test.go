package sim

import (
	"testing"

	"backend/internal/city"
	"backend/internal/learn"
)

type always bool

func (a always) wantsSwitch(*Sim, int) bool { return bool(a) }

// Whatever a controller asks for, greens last long enough, every change goes
// through yellow and all red, and nobody waits for a green forever.
func TestSafetyRulesHoldForEveryController(t *testing.T) {
	t.Parallel()
	world := city.Build()
	for _, control := range []Controller{always(true), always(false), Timer{Green: 1}, MaxPressure{}, Learned{learn.New(1)}} {
		s := New(world, 1200, 1)
		s.SetController(control)
		before := make([]signal, len(s.signals))
		ignored := make([]int, len(s.signals)) // steps past the longest green
		changes := 0
		for range steps(8 * 60) {
			copy(before, s.signals)
			s.step()
			for node, now := range s.signals {
				was := before[node]
				if now.light == was.light {
					if now.phase != was.phase {
						t.Fatalf("%T: junction %d changed street without a red", control, node)
					}
					if now.light == Green && now.since > maxGreen && s.someoneWaits(node, 1-now.phase) {
						ignored[node]++
					} else {
						ignored[node] = 0
					}
					if ignored[node] > steps(1) {
						t.Fatalf("%T: junction %d keeps a street waiting", control, node)
					}
					continue
				}
				least := map[Light]float64{Green: minGreen, Yellow: yellowTime, Red: allRedTime}[was.light]
				if was.since+Step < least-0.01 {
					t.Fatalf("%T: junction %d left light %d after %.1f s", control, node, was.light, was.since)
				}
				if now.light != map[Light]Light{Green: Yellow, Yellow: Red, Red: Green}[was.light] {
					t.Fatalf("%T: junction %d went from light %d to %d", control, node, was.light, now.light)
				}
				changes++
			}
		}
		if changes == 0 {
			t.Errorf("%T: no light ever changed", control)
		}
	}
}

// The timer must give the green it is asked for, or tuning it means nothing.
func TestTimerKeepsItsGreen(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1, 1)
	s.SetController(Timer{Green: 30})
	run(s, 3)
	node := 0
	for !s.city.Nodes[node].Signal {
		node++
	}
	total, greens := 0.0, 0
	for range steps(20 * 60) {
		was := s.signals[node]
		s.step()
		if was.light == Green && s.signals[node].light == Yellow {
			total, greens = total+was.since, greens+1
		}
	}
	if avg := total / float64(greens); avg < 29.5 || avg > 30.5 {
		t.Errorf("green lasts %.1f s instead of 30", avg)
	}
}

// With the same seed, cars want the same trips however the lights behave.
func TestTrafficIsTheSameUnderDifferentLights(t *testing.T) {
	t.Parallel()
	world := city.Build()
	type trip struct{ car, number int }
	record := func(control Controller) (dwell map[trip]float64, spot map[trip]int) {
		s := New(world, 1000, 5)
		s.SetController(control)
		dwell, spot = map[trip]float64{}, map[trip]int{}
		finished := make([]int, len(s.cars))
		for range steps(12 * 60) {
			s.step()
			for i, c := range s.cars {
				if c.state == Driving {
					if _, known := spot[trip{i, c.finished}]; !known {
						spot[trip{i, c.finished}] = c.spot
					}
				}
				if c.finished != finished[i] {
					finished[i] = c.finished
					dwell[trip{i, c.finished}] = c.dwell
				}
			}
		}
		return dwell, spot
	}
	dwellA, spotA := record(Timer{Green: 18})
	dwellB, spotB := record(MaxPressure{})
	shared, same := 0, 0
	for k, d := range dwellA {
		if other, ok := dwellB[k]; ok && other != d {
			t.Fatalf("car %d parks %.1f s in one run and %.1f s in the other after trip %d", k.car, d, other, k.number)
		}
	}
	for k, a := range spotA {
		if b, ok := spotB[k]; ok {
			shared++
			if a == b {
				same++
			}
		}
	}
	t.Logf("%d of %d trips have the same destination", same, shared)
	if same*10 < shared*7 {
		t.Error("the two runs got different traffic")
	}
}

// A car that stops with its tail in a junction blocks everyone crossing it,
// and that can lock the junction for good.
func TestJunctionsStayClear(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 1500, 5)
	s.SetController(Timer{Green: 30})
	for range steps(12 * 60) {
		s.step()
		for _, c := range s.cars {
			if c.state == Driving && c.leaving != none && c.held > 60 {
				t.Fatalf("car %d has blocked a junction for a minute", c.id)
			}
		}
	}
}

// Drivers without navigation take the same way however busy it is, so fewer
// drivers with it must mean longer waits.
func TestNavigationShareChangesTheTraffic(t *testing.T) {
	t.Parallel()
	world := city.Build()
	wait := map[int]float64{}
	for _, percent := range []int{0, 100} {
		s := New(world, 2000, 1)
		s.SetNavigation(percent)
		navigating := 0
		for _, c := range s.cars {
			if s.navigates(c) {
				navigating++
			}
		}
		if navigating != len(s.cars)*percent/100 {
			t.Errorf("%d cars navigate at %d%%", navigating, percent)
		}
		wait[percent] = s.Measure(5, 10).AvgWait
	}
	t.Logf("average wait: %.0f s without navigation, %.0f s with it", wait[0], wait[100])
	if wait[0] < wait[100]*1.1 {
		t.Error("navigation makes no difference")
	}
}

// Steady traffic must not keep someone waiting for a gap forever.
func TestEveryoneGetsAcross(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), MaxCars, 6)
	s.SetController(Timer{Green: 20})
	worst := 0.0
	for range steps(20 * 60) {
		s.step()
		for _, c := range s.cars {
			if c.state == Driving && c.why == ReasonCrossing {
				worst = max(worst, c.held)
			}
		}
	}
	t.Logf("longest wait for crossing traffic: %.0f s", worst)
	if worst > 180 {
		t.Error("someone waited more than three minutes for a gap")
	}
}
