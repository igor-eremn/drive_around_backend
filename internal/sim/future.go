package sim

import (
	"math/rand"
	"slices"

	"backend/internal/route"
)

// A simulation can be copied and the copy changed, to compare two futures that
// start from the same moment.

const closedSeconds = 1e5 // makes any other way better than a closed street

// source is a random source that can be copied (SplitMix64). The standard one can't.
type source struct{ state uint64 }

func (r *source) Seed(seed int64) { r.state = uint64(seed) }

func (r *source) Uint64() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *source) Int63() int64 { return int64(r.Uint64() >> 1) }

// Clone copies the whole simulation. Left alone, both go on identically.
func (s *Sim) Clone() *Sim {
	s.mu.RLock()
	defer s.mu.RUnlock()
	random := *s.random
	c := &Sim{
		city: s.city, planner: route.NewPlanner(s.city.Network),
		signals: slices.Clone(s.signals), taken: slices.Clone(s.taken),
		parking: s.parking, lines: s.lines,
		freeSeconds: slices.Clone(s.freeSeconds), liveSeconds: slices.Clone(s.liveSeconds),
		closed: slices.Clone(s.closed), trafficAware: s.trafficAware,
		random: &random, rng: rand.New(&random),
		paused: s.paused, steps: s.steps, trips: s.trips, waits: slices.Clone(s.waits),
	}
	c.cars = make([]*car, len(s.cars))
	for i, old := range s.cars {
		same := *old
		same.route = slices.Clone(old.route)
		c.cars[i] = &same
	}
	for _, same := range c.cars {
		if same.by != nil {
			same.by = c.cars[same.by.id]
		}
	}
	lists := func(from [][]*car) [][]*car {
		out := make([][]*car, len(from))
		for i, list := range from {
			for _, old := range list {
				out[i] = append(out[i], c.cars[old.id])
			}
		}
		return out
	}
	c.onLane, c.claims = lists(s.onLane), lists(s.claims)
	return c
}

// Close shuts the stretch of street a link belongs to, both ways, and sends
// everyone who meant to use it another way. It refuses, and returns false, if
// that would cut off part of the city.
func (s *Sim) Close(link int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if link < 0 || link >= len(s.city.Links) || s.closed[link] {
		return false
	}
	closed := slices.Clone(s.closed)
	l := s.city.Links[link]
	for _, other := range s.city.Links {
		if other.ID == link || (other.Road == l.Road && other.From == l.To && other.To == l.From) {
			closed[other.ID] = true
		}
	}
	if !s.connected(closed) {
		return false
	}
	s.closed = closed
	for i := range closed {
		if closed[i] {
			s.freeSeconds[i], s.liveSeconds[i] = closedSeconds, closedSeconds
		}
	}
	for _, c := range s.cars {
		if c.state == Driving {
			s.avoidClosed(c)
		}
	}
	return true
}

func (s *Sim) avoidClosed(c *car) {
	ahead := c.route[1:]
	if c.connector != none && s.city.Lanes[c.lane].Link >= 0 && len(ahead) > 0 {
		ahead = ahead[1:] // already cleared to enter that street
	}
	if !slices.ContainsFunc(ahead, func(link int) bool { return s.closed[link] }) {
		return
	}
	from := c.route[:len(c.route)-len(ahead)]
	here := from[len(from)-1]
	old := c.spot
	if goal := c.route[len(c.route)-1]; s.closed[goal] {
		if !s.planTrip(c, here) {
			return
		}
		s.taken[old] = false
		c.route = append(slices.Clone(from), c.route[1:]...)
		return
	}
	if path, ok := s.planner.Find(here, c.route[len(c.route)-1], s.seconds()); ok {
		c.route = append(slices.Clone(from), path[1:]...)
	}
}

// connected reports whether every open link can still reach every other.
func (s *Sim) connected(closed []bool) bool {
	links := s.city.Links
	back := make([][]int, len(links))
	first, open := none, 0
	for i, l := range links {
		if closed[i] {
			continue
		}
		first = i
		open++
		for _, next := range l.Next {
			back[next] = append(back[next], i)
		}
	}
	reach := func(next func(int) []int) int {
		seen := make([]bool, len(links))
		seen[first] = true
		queue := []int{first}
		for i := 0; i < len(queue); i++ {
			for _, to := range next(queue[i]) {
				if !seen[to] && !closed[to] {
					seen[to] = true
					queue = append(queue, to)
				}
			}
		}
		return len(queue)
	}
	return first != none && reach(func(i int) []int { return links[i].Next }) == open && reach(func(i int) []int { return back[i] }) == open
}
