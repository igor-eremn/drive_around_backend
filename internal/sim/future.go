package sim

import (
	"math/rand"
	"slices"

	"backend/internal/route"
)

// A simulation can be copied and the copy changed, to compare two futures that
// start from the same moment.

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
		closed: slices.Clone(s.closed), closures: slices.Clone(s.closures), trafficAware: s.trafficAware,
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
