package sim

import (
	"math"
	"slices"
	"time"

	"backend/internal/route"
)

// Search is how one method looked for a way through the city.
type Search struct {
	Method  string  `json:"method"`
	Visits  []int   `json:"visits"` // link, and the one it was reached from or -1, step by step
	Path    []int   `json:"path"`
	Seconds float64 `json:"seconds"` // to drive it in the traffic right now
	Micros  float64 `json:"micros"`  // the search really took
}

var methods = []string{route.AStar: "astar", route.Dijkstra: "dijkstra", route.BreadthFirst: "bfs", route.DepthFirst: "dfs"}

// Searches looks for a way from one link to another by every method, in the
// current traffic. It returns nothing if there is none, or a link is closed.
func (s *Sim) Searches(start, goal int) []Search {
	s.mu.Lock()
	defer s.mu.Unlock()
	links := len(s.city.Links)
	if start < 0 || goal < 0 || start >= links || goal >= links || start == goal || s.closed[start] || s.closed[goal] {
		return nil
	}
	seconds := slices.Clone(s.liveSeconds)
	for i, closed := range s.closed {
		if closed {
			seconds[i] = math.Inf(1)
		}
	}
	all := make([]Search, len(methods))
	for m, name := range methods {
		found := Search{Method: name, Micros: math.Inf(1)}
		for range 5 { // the quickest is the least disturbed
			began := time.Now()
			path, visits, ok := s.planner.Explore(route.Method(m), start, goal, seconds)
			found.Micros = min(found.Micros, float64(time.Since(began).Nanoseconds())/1000)
			if !ok {
				return nil
			}
			found.Path, found.Visits = path, found.Visits[:0]
			for _, v := range visits {
				found.Visits = append(found.Visits, v.Link, v.From)
			}
		}
		for _, l := range found.Path[1:] {
			found.Seconds += seconds[l]
		}
		found.Seconds = math.Round(found.Seconds)
		all[m] = found
	}
	return all
}
