package sim

import (
	"slices"

	"backend/internal/route"
)

// A simulation can be copied and the copy changed, to compare two futures that
// start from the same moment.

// Clone copies the whole simulation. Left alone, both go on identically.
func (s *Sim) Clone() *Sim {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := &Sim{
		city: s.city, planner: route.NewPlanner(s.city.Network),
		signals: slices.Clone(s.signals), taken: slices.Clone(s.taken),
		parking: s.parking, lines: s.lines, garages: s.garages, doors: s.doors, homes: s.homes, rush: s.rush, rushed: s.rushed, rushTook: s.rushTook,
		freeSeconds: slices.Clone(s.freeSeconds), liveSeconds: slices.Clone(s.liveSeconds), stood: slices.Clone(s.stood),
		closed: slices.Clone(s.closed), closures: slices.Clone(s.closures),
		crashRate: s.crashRate, wrecks: slices.Clone(s.wrecks), chance: s.chance, navigation: s.navigation,
		seed: s.seed, control: s.control, tally: s.tally,
		rain: s.rain, wet: s.wet, parted: s.parted, paused: s.paused, steps: s.steps, trips: s.trips, waits: slices.Clone(s.waits),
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
	c.onLane, c.astride, c.claims = lists(s.onLane), lists(s.astride), lists(s.claims)
	return c
}
