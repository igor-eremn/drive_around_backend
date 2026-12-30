package sim

import (
	"testing"

	"backend/internal/city"
	"backend/internal/learn"
)

// What a junction says must be what its light then does.
func TestJunctionsExplainWhatTheyDo(t *testing.T) {
	t.Parallel()
	world := city.Build()
	for name, control := range map[string]Controller{"timer": DefaultTimer, "learned": Learned{learn.Trained()}} {
		s := New(world, 800, 3)
		s.SetController(control)
		run(s, 4)
		seen := map[Why]int{}
		for range 200 { // seconds
			for (s.steps+1)%int(decideEvery/Step) != 0 {
				s.step()
			}
			// The step that decides starts by moving the clocks on.
			s.steps++
			said := map[int]Decision{}
			for node := range s.signals {
				s.signals[node].since += Step
				if s.city.Nodes[node].Signal && s.signals[node].light == Green {
					said[node] = s.explain(node)
				}
				s.signals[node].since -= Step
			}
			s.steps--
			s.step()
			for node, d := range said {
				seen[d.Why]++
				if switched := s.signals[node].light != Green; switched != d.Switch {
					t.Fatalf("%s, junction %d: said %+v, switched: %v", name, node, d, switched)
				}
				if d.Switch && s.signals[node].last != d {
					t.Fatalf("%s, junction %d: remembers %+v, not %+v", name, node, s.signals[node].last, d)
				}
				if d.Why == WhyNetwork && d.Costs[0] != d.Costs[1] && d.Switch != (d.Costs[switchGreen] < d.Costs[keepGreen]) {
					t.Fatalf("junction %d: the costs %v don't fit the choice", node, d.Costs)
				}
			}
		}
		want := []Why{WhyNew, WhyClock}
		if name == "learned" {
			want = []Why{WhyNew, WhyNear, WhySoon, WhyNetwork}
		}
		for _, why := range want {
			if seen[why] == 0 {
				t.Errorf("%s: never tested %q in %v", name, why, seen)
			}
		}
	}
}

func TestTimerKnowsWhenItSwitches(t *testing.T) {
	timer := Timer{Green: 12}
	for node := range 20 {
		for at := 0.05; at < 60; at += 1.7 {
			left := timer.left(node, at)
			if left <= 0 || timer.phase(node, at+left-0.01) != timer.phase(node, at) || timer.phase(node, at+left+0.01) == timer.phase(node, at) {
				t.Fatalf("junction %d at %.2f s: %.2f s left is wrong", node, at, left)
			}
		}
	}
}
