package sim

import (
	"math"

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
	for i, c := range s.cars {
		pos, heading := s.pose(c)
		f.Cars[i] = CarView{pos, heading, c.flags()}
	}
	return f
}

func (c *car) flags() Flags {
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
	return f
}

type Stats struct {
	Seconds  int     `json:"seconds"` // simulated time
	Driving  int     `json:"driving"`
	Waiting  int     `json:"waiting"`
	Trips    int     `json:"trips"`
	AvgWait  float64 `json:"avgWait"`  // seconds standing still, recent trips
	AvgSpeed float64 `json:"avgSpeed"` // km/h, driving cars
	Flow     []int   `json:"flow"`     // by link, percent of free-flow speed
}

func (s *Sim) Stats() Stats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	st := Stats{Seconds: int(float64(s.steps) * Step), Trips: s.trips, Flow: make([]int, len(s.liveSeconds))}
	speed := 0.0
	for _, c := range s.cars {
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
	for _, w := range s.waits {
		st.AvgWait += w
	}
	if len(s.waits) > 0 {
		st.AvgWait = math.Round(st.AvgWait / float64(len(s.waits)))
	}
	for i, live := range s.liveSeconds {
		st.Flow[i] = int(100 * s.freeSeconds[i] / live)
	}
	return st
}

// Detail describes one car and the way it still has to go.
type Detail struct {
	ID       int       `json:"id"`
	Kind     Kind      `json:"kind"`
	Parked   bool      `json:"parked"`
	Street   string    `json:"street"`
	Target   string    `json:"target"`
	Speed    float64   `json:"speed"`    // km/h
	Distance float64   `json:"distance"` // metres left
	Seconds  float64   `json:"seconds"`  // until arrival, or until it leaves its spot
	Waited   float64   `json:"waited"`   // seconds standing still on this trip
	Route    []float64 `json:"route"`    // flat x, y, z points
}

func (s *Sim) Detail(id int) (Detail, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if id < 0 || id >= len(s.cars) {
		return Detail{}, false
	}
	c := s.cars[id]
	spot := s.city.Spots[c.spot]
	d := Detail{
		ID: id, Kind: c.kind, Parked: c.state == Parked, Speed: math.Round(c.v * 3.6),
		Target: s.streetName(spot.Lane), Street: s.streetName(c.lane), Waited: math.Round(c.waited), Route: []float64{},
	}
	if d.Parked {
		d.Seconds = math.Ceil(c.dwell)
		return d, true
	}

	add := func(p geom.Path, from, to float64) {
		for s := from; s < to; s += 6 {
			v := p.At(s)
			d.Route = append(d.Route, math.Round(v.X*10)/10, math.Round(v.Y*10)/10, math.Round(v.Z*10)/10)
		}
		d.Distance += max(0, to-from)
	}
	lane := &s.city.Lanes[c.lane]
	links := c.route
	if lane.Link < 0 {
		add(lane.Path, c.s, lane.Path.Len())
	}
	for i, link := range links {
		l := &s.city.Links[link]
		path := s.city.Lanes[l.Lanes[len(l.Lanes)/2]].Path
		from, to := 0.0, path.Len()
		if i == 0 && lane.Link == link {
			path, from = lane.Path, c.s
		}
		if i == len(links)-1 {
			path, to = s.city.Lanes[spot.Lane].Path, spot.S
		}
		add(path, from, to)
		d.Seconds += s.liveSeconds[link] * max(0, to-from) / path.Len()
	}
	d.Distance, d.Seconds = math.Round(d.Distance), math.Round(d.Seconds)
	return d, true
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

// TrafficAware reports whether routes avoid busy streets.
func (s *Sim) TrafficAware() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.trafficAware
}

func (s *Sim) SetTrafficAware(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trafficAware = on
}
