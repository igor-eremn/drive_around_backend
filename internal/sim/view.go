package sim

import (
	"math"
	"slices"

	"backend/internal/city"
	"backend/internal/geom"
)

// What the rest of the program may see and change. Everything here locks.

type Flags uint8

const (
	FlagParked Flags = 1 << iota
	FlagBraking
	FlagLeft
	FlagRight
	FlagWaiting
	FlagJammed // part of a big jam
	FlagCrashed
	FlagSiren

	// A parked car doesn't brake, so this says it is in a garage.
	FlagGarage = FlagParked | FlagBraking
)

type CarView struct {
	Pos     geom.Vec
	Heading float64
	Flags   Flags
}

type LightView struct {
	Phase int
	Light Light
}

// Frame is everything that moves, at one moment.
type Frame struct {
	Step   int
	Lights []LightView // by node
	Cars   []CarView   // by car id
}

// Kinds lists the vehicle kind of every possible car id.
func Kinds() []Kind {
	out := make([]Kind, MaxCars)
	for i := range out {
		out[i] = kindFor(i)
	}
	return out
}

func (s *Sim) Frame() Frame {
	s.mu.RLock()
	defer s.mu.RUnlock()
	f := Frame{Step: s.steps, Lights: make([]LightView, len(s.signals)), Cars: make([]CarView, len(s.cars))}
	for i, sig := range s.signals {
		f.Lights[i] = LightView{sig.phase, sig.light}
	}
	big := s.bigJams()
	for i, c := range s.cars {
		pos, heading := s.pose(c)
		flags := c.flags()
		if first, ok := big.known[c]; ok && big.held[first.car] > 0 {
			flags |= FlagJammed
		}
		f.Cars[i] = CarView{pos, heading, flags}
	}
	return f
}

func (c *car) flags() Flags {
	if c.state == Parked && c.garage {
		return FlagGarage
	}
	if c.state == Parked {
		return FlagParked
	}
	var f Flags
	if c.braking {
		f |= FlagBraking
	}
	if c.signalling < 0 {
		f |= FlagLeft
	} else if c.signalling > 0 {
		f |= FlagRight
	}
	if c.held > 0 {
		f |= FlagWaiting
	}
	if c.crashed {
		f |= FlagCrashed
	}
	if c.siren {
		f |= FlagSiren
	}
	return f
}

type Stats struct {
	Seconds  int     `json:"seconds"` // simulated time
	Driving  int     `json:"driving"`
	Waiting  int     `json:"waiting"`
	Trips    int     `json:"trips"`
	AvgWait  float64 `json:"avgWait"`  // seconds standing still, recent trips
	Waited   float64 `json:"waited"`   // the same, summed over every finished trip
	AvgSpeed float64 `json:"avgSpeed"` // km/h, driving cars
	Flow     []int   `json:"flow"`     // by link, percent of free-flow speed, or -1 if closed
	Stood    []int   `json:"stood"`    // by link, seconds all cars together have stood there
	Finished []int   `json:"finished"` // by car, trips
	Jam      *Jam    `json:"jam"`      // the worst one, if any

	Closures []ClosureView `json:"closures"`
	BigJams  int           `json:"bigJams"` // jams of ten cars or more
	Crashes  []CrashView   `json:"crashes"`
	Rush     *RushView     `json:"rush"` // null outside the rush hour
}

func (s *Sim) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Stats{Seconds: int(float64(s.steps) * Step), Trips: s.trips, Flow: make([]int, len(s.liveSeconds)), Stood: slices.Clone(s.stood)}
	speed := 0.0
	st.Finished = make([]int, len(s.cars))
	for i, c := range s.cars {
		st.Finished[i] = c.finished
		if c.state != Driving {
			continue
		}
		st.Driving++
		speed += c.v
		if c.held > 0 {
			st.Waiting++
		}
	}
	if st.Driving > 0 {
		st.AvgSpeed = math.Round(speed / float64(st.Driving) * 3.6)
	}
	st.Waited = math.Round(s.tally.waited)
	for _, w := range s.waits {
		st.AvgWait += w
	}
	if len(s.waits) > 0 {
		st.AvgWait = math.Round(st.AvgWait / float64(len(s.waits)))
	}
	for i := range st.Flow {
		st.Flow[i] = s.flow(i)
	}
	st.Jam = s.worstJam()
	st.BigJams = len(s.bigJams().held)
	st.Crashes = s.crashViews()
	st.Rush = s.rushView()
	st.Closures = make([]ClosureView, len(s.closures))
	for i, c := range s.closures {
		v := ClosureView{ID: c.id, Links: c.links, State: c.state, Ends: -1, Street: s.city.Roads[s.city.Links[c.id].Road].Name, Blocks: c.blocks, Of: c.of,
			Starts: int(float64(max(0, c.starts-s.steps)) * Step)}
		if c.ends != never {
			v.Ends = int(float64(c.ends-s.steps) * Step)
		}
		if c.state == Clearing {
			v.Inside = s.inside(c.links)
		}
		st.Closures[i] = v
	}
	return st
}

// flow is how fast a link moves, in percent of its free speed, or -1 if closed.
func (s *Sim) flow(link int) int {
	if s.closed[link] {
		return -1
	}
	return int(100 * s.freeSeconds[link] / s.liveSeconds[link])
}

// Detail describes one car and the way it still has to go.
type Detail struct {
	ID       int       `json:"id"`
	Kind     Kind      `json:"kind"`
	Line     int       `json:"line"` // bus line from 1, or 0
	Parked   bool      `json:"parked"`
	Street   string    `json:"street"`
	Target   string    `json:"target"`
	Speed    float64   `json:"speed"`    // km/h
	Distance float64   `json:"distance"` // metres left
	Seconds  float64   `json:"seconds"`  // until arrival, or until it leaves its spot; -1 if that is the next rush
	Waited   float64   `json:"waited"`   // seconds standing still on this trip
	Route    []float64 `json:"route"`    // flat x, y, z points
	Flow     []int     `json:"flow"`     // by point of the route: percent of the free speed there
	Jam      *Jam      `json:"jam"`      // the queue it stands in, if any
	Crashed  bool      `json:"crashed"`
	Siren    bool      `json:"siren"`    // on its way to a crash, or there
	Aside    bool      `json:"aside"`    // makes room for a siren
	Finished int       `json:"finished"` // trips; the same number means the same trip in another future
}

func (s *Sim) Detail(id int) (Detail, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id < 0 || id >= len(s.cars) {
		return Detail{}, false
	}
	c := s.cars[id]
	goal, goalAt := s.goal(c)
	d := Detail{
		ID: id, Kind: c.kind, Line: c.line + 1, Parked: c.state == Parked, Speed: math.Round(c.v * 3.6),
		Target: s.streetName(goal), Crashed: c.crashed, Siren: c.siren, Aside: c.aside != 0, Finished: c.finished, Street: s.streetName(c.lane), Waited: math.Round(c.waited), Route: []float64{}, Flow: []int{}, Jam: s.jamOf(c),
	}
	if d.Parked {
		d.Seconds = math.Ceil(c.dwell)
		if c.arrived {
			d.Seconds = -1
		}
		return d, true
	}

	flow := 100
	// Follow the lanes the car is likely to use, easing across where the lane
	// it arrives in isn't the one it leaves by.
	add := func(in, out geom.Path, from, to float64) {
		for at := from; at < to; at += 5 {
			v := in.At(at).Lerp(out.At(at), min(1, (at-from)/60))
			d.Route = append(d.Route, math.Round(v.X*10)/10, math.Round(v.Y*10)/10, math.Round(v.Z*10)/10)
			d.Flow = append(d.Flow, flow)
		}
		d.Distance += max(0, to-from)
	}
	lane := c.lane
	if l := &s.city.Lanes[lane]; l.Link < 0 {
		add(l.Path, l.Path, c.s, l.Path.Len())
		lane = l.To
	}
	for i, link := range c.route {
		flow = s.flow(link)
		in := s.city.Lanes[lane].Path
		from, to := 0.0, in.Len()
		if lane == c.lane {
			from = c.s
		}
		if i == len(c.route)-1 {
			to = goalAt
			add(in, s.city.Lanes[goal].Path, from, to)
		} else {
			next := s.connectorTo(lane, link, c.route[i+1])
			add(in, s.city.Lanes[next.From].Path, from, to)
			add(next.Path, next.Path, 0, next.Path.Len())
			lane = next.To
		}
		seconds := s.liveSeconds[link]
		if s.closed[link] {
			seconds = s.emptyRoad(link) // it is on its way out
		}
		d.Seconds += seconds * max(0, to-from) / in.Len()
	}
	d.Distance, d.Seconds = math.Round(d.Distance), math.Round(d.Seconds)
	return d, true
}

// goal is the lane a car's trip ends in, and where.
func (s *Sim) goal(c *car) (lane int, at float64) {
	for i := range s.wrecks {
		if w := &s.wrecks[i]; c.siren && w.helper == c.id {
			link := &s.city.Links[c.route[len(c.route)-1]]
			if link.ID == w.link {
				return link.Lanes[0], max(0, w.at-14)
			}
			return link.Lanes[0], link.Length - w.at
		}
	}
	return s.city.Spots[c.spot].Lane, s.city.Spots[c.spot].S
}

// connectorTo finds the junction path between two links, leaving from the
// given lane if it goes there and from the nearest one that does otherwise.
func (s *Sim) connectorTo(lane, link, next int) *city.Lane {
	var best *city.Lane
	for _, from := range s.city.Links[link].Lanes {
		for _, id := range s.city.Lanes[from].Connectors {
			l := &s.city.Lanes[id]
			if s.city.Lanes[l.To].Link == next && (best == nil || abs(from-lane) < abs(best.From-lane)) {
				best = l
			}
		}
	}
	return best // routes only use links that connect
}

func (s *Sim) streetName(lane int) string {
	l := &s.city.Lanes[lane]
	if l.Link < 0 {
		l = &s.city.Lanes[l.To]
	}
	return s.city.Roads[s.city.Links[l.Link].Road].Name
}

// Restart begins again with the given number of cars.
func (s *Sim) Restart(cars int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reset(max(1, min(MaxCars, cars)))
}

// SetController changes how the lights decide, from this moment on.
func (s *Sim) SetController(c Controller) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.control = c
}

// LearnedLights says whether a trained network runs the lights.
func (s *Sim) LearnedLights() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, learned := s.control.(Learned)
	return learned
}

func (s *Sim) CarCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.cars)
}

func (s *Sim) Paused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

func (s *Sim) SetPaused(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = on
}

// Navigation is the percentage of drivers whose routes avoid busy streets.
func (s *Sim) Navigation() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.navigation
}

func (s *Sim) SetNavigation(percent int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.navigation = max(0, min(100, percent))
}
