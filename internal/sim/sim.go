// Package sim moves the cars. It is a microscopic traffic simulation: each car
// follows the one ahead, changes lanes, obeys lights and re-plans its route.
package sim

import (
	"math"
	"math/rand"
	"slices"
	"sync"

	"backend/internal/city"
	"backend/internal/geom"
	"backend/internal/route"
)

const (
	// Step is the fixed simulation step in seconds.
	Step = 0.1

	MaxCars = 1200

	dwellMin, dwellSpan = 8.0, 25.0 // seconds parked
	parkSide            = city.LaneWidth/2 + city.ParkingWidth/2

	rerouteEvery  = 12.0 // seconds
	rerouteGain   = 0.8  // a new route must cost less than this share of the old
	junctionDelay = 10.0 // seconds a route expects to lose per traffic light
	recentTrips   = 100
)

type Sim struct {
	mu sync.RWMutex

	city    *city.City
	planner *route.Planner

	cars    []*car
	onLane  [][]*car // by lane, front car first
	claims  [][]*car // by connector: cars cleared to use it or still on it
	signals []signal // by node
	taken   []bool   // by spot

	freeSeconds  []float64 // by link, on an empty road
	liveSeconds  []float64 // by link, in current traffic
	trafficAware bool

	rng    *rand.Rand
	paused bool
	steps  int
	trips  int
	waits  []float64
}

func New(c *city.City, carCount int) *Sim {
	s := &Sim{city: c, planner: route.NewPlanner(c.Network), trafficAware: true}
	s.freeSeconds = make([]float64, len(c.Links))
	for i, l := range c.Links {
		s.freeSeconds[i] = l.Length / l.Speed
		if c.Nodes[l.To].Signal {
			s.freeSeconds[i] += junctionDelay
		}
	}
	s.reset(carCount)
	return s
}

func (s *Sim) reset(carCount int) {
	s.rng = rand.New(rand.NewSource(1))
	s.steps, s.trips, s.waits = 0, 0, nil
	s.onLane = make([][]*car, len(s.city.Lanes))
	s.claims = make([][]*car, len(s.city.Lanes))
	s.taken = make([]bool, len(s.city.Spots))
	s.liveSeconds = slices.Clone(s.freeSeconds)

	s.signals = make([]signal, len(s.city.Nodes))
	for i := range s.signals {
		s.signals[i] = newSignal(i)
	}

	s.cars = make([]*car, carCount)
	spots := s.rng.Perm(len(s.city.Spots))
	for i := range s.cars {
		c := &car{id: i, kind: kindFor(i), connector: none, leaving: none, spot: spots[i]}
		c.pace = kinds[c.kind].pace * (0.94 + 0.12*s.rng.Float64())
		c.lane, c.s, c.side = s.city.Spots[c.spot].Lane, s.city.Spots[c.spot].S, parkSide
		s.taken[c.spot] = true
		c.dwellTotal = dwellMin + dwellSpan*s.rng.Float64()
		c.dwell = c.dwellTotal * s.rng.Float64()
		s.cars[i] = c
	}
}

func kindFor(i int) Kind {
	pick := i * 7 % 10 // spreads the kinds evenly at any car count
	for k, spec := range kinds {
		if pick < spec.share {
			return Kind(k)
		}
		pick -= spec.share
	}
	return 0
}

// Advance runs the simulation for a number of steps, unless it is paused.
func (s *Sim) Advance(steps int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.paused {
		return
	}
	for range steps {
		s.step()
	}
}

func (s *Sim) step() {
	s.steps++
	for i := range s.signals {
		if s.city.Nodes[i].Signal {
			s.signals[i].step(Step)
		}
	}
	if s.steps%10 == 0 {
		s.measureTraffic()
	}

	for _, c := range s.cars {
		if c.state == Parked {
			s.waitAtSpot(c)
			continue
		}
		if s.trafficAware && (s.steps+c.id)%int(rerouteEvery/Step) == 0 {
			s.reroute(c)
		}
		s.considerLaneChange(c)
		s.claimJunction(c)
	}
	// Decide every speed from the same moment, then move everyone.
	for _, c := range s.cars {
		if c.state == Driving {
			c.acc = s.acceleration(c)
		}
	}
	for _, c := range s.cars {
		if c.state == Driving {
			s.move(c)
		}
	}
}

// ─── Trips ───────────────────────────────────────────────────────────────────

func (s *Sim) waitAtSpot(c *car) {
	c.dwell -= Step
	if c.dwell > 0 {
		return
	}
	c.dwell = 0

	// Pull out only into a gap.
	at := 0
	for i, other := range s.onLane[c.lane] {
		if other.tail() > c.s {
			at = i + 1
			if other.tail() < c.s+3 {
				return
			}
			continue
		}
		if other.s > c.tail()-3-other.v*3 {
			return
		}
		break
	}
	old := c.spot
	if !s.planTrip(c) {
		return
	}
	s.taken[old] = false
	c.state, c.v, c.waited, c.held = Driving, 0, 0, 0
	c.laneCooldown = 4
	s.onLane[c.lane] = slices.Insert(s.onLane[c.lane], at, c)
}

// planTrip reserves a free spot and routes to it.
func (s *Sim) planTrip(c *car) bool {
	here := s.city.Lanes[c.lane].Link
	for range 8 {
		spot := s.farther(here, s.rng.Intn(len(s.city.Spots)), s.rng.Intn(len(s.city.Spots)))
		goal := s.city.Lanes[s.city.Spots[spot].Lane].Link
		if s.taken[spot] || goal == here {
			continue
		}
		path, ok := s.planner.Find(here, goal, s.seconds())
		if !ok {
			continue
		}
		s.taken[spot] = true
		c.route, c.spot = path, spot
		return true
	}
	return false
}

// farther prefers longer trips: people walk the short ones.
func (s *Sim) farther(link, a, b int) int {
	from := s.city.Nodes[s.city.Links[link].To].Pos
	at := func(spot int) float64 {
		lane := s.city.Lanes[s.city.Spots[spot].Lane]
		return lane.Path.At(0).Dist(from)
	}
	if at(a) > at(b) {
		return a
	}
	return b
}

func (s *Sim) finishTrip(c *car) {
	c.state, c.v, c.acc, c.side, c.sideSpeed = Parked, 0, 0, parkSide, 0
	c.braking, c.signalling = false, 0
	c.dwellTotal = dwellMin + dwellSpan*s.rng.Float64()
	c.dwell = c.dwellTotal
	s.leaveLane(c)

	s.trips++
	s.waits = append(s.waits, c.waited)
	if len(s.waits) > recentTrips {
		s.waits = s.waits[1:]
	}
}

func (s *Sim) seconds() []float64 {
	if s.trafficAware {
		return s.liveSeconds
	}
	return s.freeSeconds
}

// measureTraffic updates how long each link takes from the cars now on it.
func (s *Sim) measureTraffic() {
	for i, link := range s.city.Links {
		cars, speed := 0, 0.0
		for _, lane := range link.Lanes {
			for _, c := range s.onLane[lane] {
				cars++
				speed += c.v
			}
		}
		now := s.freeSeconds[i]
		if cars > 0 {
			now = max(now, link.Length/max(speed/float64(cars), 0.8))
			// One stopped car says little about a whole street.
			full := min(1, float64(cars)*12/(link.Length*float64(len(link.Lanes))))
			now = s.freeSeconds[i] + (now-s.freeSeconds[i])*full
		}
		s.liveSeconds[i] += (now - s.liveSeconds[i]) * 0.06
	}
}

func (s *Sim) reroute(c *car) {
	if len(c.route) < 3 || c.connector != none || s.city.Lanes[c.lane].Link < 0 {
		return
	}
	path, ok := s.planner.Find(c.route[0], c.route[len(c.route)-1], s.liveSeconds)
	if ok && s.routeCost(path) < rerouteGain*s.routeCost(c.route) {
		c.route = path
	}
}

func (s *Sim) routeCost(path []int) float64 {
	total := 0.0
	for _, link := range path[1:] {
		total += s.liveSeconds[link]
	}
	return total
}

// ─── Movement ────────────────────────────────────────────────────────────────

func (s *Sim) leaveLane(c *car) {
	list := s.onLane[c.lane]
	i := slices.Index(list, c)
	s.onLane[c.lane] = slices.Delete(list, i, i+1)
}

func (s *Sim) move(c *car) {
	c.v = max(0, c.v+c.acc*Step)
	c.s += c.v * Step
	c.braking = c.acc < -0.6 || c.v < 0.3
	c.laneCooldown -= Step
	if c.v < 0.5 {
		c.waited += Step
		c.held += Step
	} else {
		c.held = 0
	}

	s.drift(c)

	lane := &s.city.Lanes[c.lane]
	if lane.Link >= 0 {
		if len(c.route) == 1 && c.lane == s.city.Spots[c.spot].Lane {
			if left := s.city.Spots[c.spot].S - c.s; left < 0.6 && c.v < 1 {
				s.finishTrip(c)
				return
			}
		}
		if c.s >= lane.Path.Len() && c.connector != none {
			s.enter(c, c.connector, c.s-lane.Path.Len())
			c.route = c.route[1:]
		}
		// Off the junction once the tail has left it.
		if c.leaving != none && c.tail() > 0 {
			s.release(c, c.leaving)
			c.leaving = none
		}
		return
	}
	if c.s >= lane.Path.Len() {
		c.leaving, c.connector = c.connector, none
		s.enter(c, lane.To, c.s-lane.Path.Len())
	}
}

func (s *Sim) enter(c *car, lane int, at float64) {
	s.leaveLane(c)
	c.lane, c.s = lane, at
	s.onLane[lane] = append(s.onLane[lane], c)
}

// release gives up the car's claim on a junction path.
func (s *Sim) release(c *car, connector int) {
	s.claims[connector] = slices.DeleteFunc(s.claims[connector], func(o *car) bool { return o == c })
}

// drift moves a car sideways: finishing a lane change, pulling out of a spot,
// or easing into one.
func (s *Sim) drift(c *car) {
	target := 0.0
	if len(c.route) == 1 && c.lane == s.city.Spots[c.spot].Lane {
		if left := s.city.Spots[c.spot].S - c.s; left < 11 {
			target = parkSide * min(1, (11-left)/9)
		}
	}
	const sideways = 1.5 // m/s
	limit := min(sideways, 0.35*c.v+0.05) * Step
	before := c.side
	c.side += max(-limit, min(limit, target-c.side))
	c.sideSpeed = (c.side - before) / Step
	if c.side == target && c.laneCooldown < 2 {
		c.signalling = 0
	}
	if target > 0 {
		c.signalling = 1
	}
}

// ─── Reading the city back out ───────────────────────────────────────────────

// Pose is where a car is drawn: its center and heading.
func (s *Sim) pose(c *car) (geom.Vec, float64) {
	path := s.city.Lanes[c.lane].Path
	half := c.length() / 2
	center := c.s - half
	var pos geom.Vec
	var heading float64
	if center >= 0 {
		pos, heading = path.At(center), path.Heading(center)
	} else {
		// The middle of the car is still on the lane it came from.
		pos, heading = s.poseBehind(c, -center)
	}
	pos = pos.Add(geom.Right(heading).Scale(c.side))
	if c.sideSpeed != 0 {
		heading += math.Atan2(c.sideSpeed, max(c.v, 2.5))
	}
	return pos, heading
}

func (s *Sim) poseBehind(c *car, back float64) (geom.Vec, float64) {
	lane := &s.city.Lanes[c.lane]
	from := lane.From
	if lane.Link >= 0 {
		from = c.leaving
	}
	if from == none {
		return lane.Path.At(0), lane.Path.Heading(0)
	}
	path := s.city.Lanes[from].Path
	return path.At(path.Len() - back), path.Heading(path.Len() - back)
}
