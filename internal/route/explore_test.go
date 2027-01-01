package route

import (
	"math"
	"slices"
	"testing"

	"backend/internal/city"
)

func TestExplore(t *testing.T) {
	c := city.Build()
	seconds := make([]float64, len(c.Links))
	for i, l := range c.Links {
		seconds[i] = l.Length / l.Speed * (1 + float64(i%5)/3)
	}
	seconds[60] = math.Inf(1)
	p := NewPlanner(c.Network)
	took := func(path []int) (total float64) {
		for _, l := range path[1:] {
			total += seconds[l]
		}
		return total
	}
	looked := map[Method]int{}
	for start := 0; start < len(c.Links); start += 37 {
		for goal := 5; goal < len(c.Links); goal += 23 {
			best := map[Method][]int{}
			for _, m := range []Method{AStar, Dijkstra, BreadthFirst, DepthFirst} {
				path, visits, ok := p.Explore(m, start, goal, seconds)
				if !ok || path[0] != start || path[len(path)-1] != goal {
					t.Fatalf("method %d found no way %d -> %d", m, start, goal)
				}
				for i, l := range path[1:] {
					if !slices.Contains(c.Links[path[i]].Next, l) || l == 60 {
						t.Fatalf("method %d: no way from link %d to %d", m, path[i], l)
					}
				}
				seen := map[int]bool{-1: true}
				for _, v := range visits {
					if !seen[v.From] || seen[v.Link] {
						t.Fatalf("method %d looks at link %d too early or twice", m, v.Link)
					}
					seen[v.Link] = true
				}
				best[m] = path
				looked[m] += len(visits)
			}
			if find, _ := p.Find(start, goal, seconds); took(find) != took(best[AStar]) {
				t.Fatalf("%d -> %d: the recorded search isn't the one that cars use", start, goal)
			}
			if math.Abs(took(best[AStar])-took(best[Dijkstra])) > 1e-6 {
				t.Fatalf("%d -> %d: A* and Dijkstra disagree", start, goal)
			}
			if len(best[BreadthFirst]) > min(len(best[AStar]), len(best[DepthFirst])) {
				t.Fatalf("%d -> %d: breadth-first must use the fewest links", start, goal)
			}
		}
	}
	if looked[AStar] >= looked[Dijkstra] {
		t.Errorf("A* looked at %d links, Dijkstra at %d", looked[AStar], looked[Dijkstra])
	}
	t.Log(looked)
}
