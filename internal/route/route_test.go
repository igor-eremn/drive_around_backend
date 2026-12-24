package route

import (
	"math"
	"testing"

	"backend/internal/city"
)

// TestFindIsOptimal compares A* with an exhaustive relaxation.
func TestFindIsOptimal(t *testing.T) {
	c := city.Build()
	seconds := make([]float64, len(c.Links))
	for i, l := range c.Links {
		seconds[i] = l.Length / l.Speed * (1 + float64(i%5)/3)
	}
	p := NewPlanner(c.Network)
	for start := 0; start < len(c.Links); start += 37 {
		best := make([]float64, len(c.Links))
		for i := range best {
			best[i] = math.Inf(1)
		}
		best[start] = 0
		for changed := true; changed; {
			changed = false
			for i, l := range c.Links {
				for _, n := range l.Next {
					if best[i]+seconds[n] < best[n]-1e-9 {
						best[n], changed = best[i]+seconds[n], true
					}
				}
			}
		}
		for goal := range c.Links {
			path, ok := p.Find(start, goal, seconds)
			if !ok {
				t.Fatalf("no route %d -> %d", start, goal)
			}
			total := 0.0
			for _, l := range path[1:] {
				total += seconds[l]
			}
			if total > best[goal]+1e-6 {
				t.Fatalf("route %d -> %d takes %.2f s, best is %.2f s", start, goal, total, best[goal])
			}
		}
	}
}
