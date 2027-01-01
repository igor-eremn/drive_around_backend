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

	MaxCars = 2000

	// DefaultNavigation is the percentage of drivers with live navigation.
	DefaultNavigation = 30

	parkSide = city.LaneWidth/2 + city.ParkingWidth/2

	busBayHeight = 0.2 // bays sit level with the sidewalk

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
	astride [][]*car // by lane: cars that have changed to the lane beside it, but still reach into it
	claims  [][]*car // by connector: cars cleared to use it or still on it
	signals []signal // by node
	taken   []bool   // by spot

	parking      []int   // spots for everyone but buses
	garages      []bool  // by spot: a way into a garage downtown, only used in the rush hour
	doors, homes []int   // those, and the spots outside downtown
	lines        [][]int // bus lines, as loops of stops

	freeSeconds []float64 // by link, on an empty road
	liveSeconds []float64 // by link, in current traffic
	stood       []int     // by link, seconds all cars together have stood there
	closed      []bool    // by link
	closures    []closure
	crashRate   int // per hour
	wrecks      []crash
	chance      source // decides when and where they happen
	navigation  int    // percent of drivers who know the traffic

	seed    uint64
	control Controller
	tally   tally

	rush     rush
	rushed   int // step at which it began
	rushTook int // steps, the one before this
	rain     bool
	wet      float64 // 0 is a dry road, 1 a wet one
	parted   bool    // cars may still be aside for a siren
	paused   bool
	steps    int
	trips    int
	waits    []float64
}

// New starts a city. The same seed always gives the same traffic.
func New(c *city.City, carCount int, seed uint64) *Sim {
	s := &Sim{seed: seed, control: DefaultTimer, city: c, planner: route.NewPlanner(c.Network), navigation: DefaultNavigation}
	stops := []int{}
	for i, spot := range c.Spots {
		if spot.Bus {
			stops = append(stops, i)
		} else {
			s.parking = append(s.parking, i)
		}
	}
	s.lines = busLines(c, stops)
	s.addGarages()
	s.reset(carCount)
	return s
}

func (s *Sim) reset(carCount int) {
	s.steps, s.trips, s.waits, s.tally = 0, 0, nil, tally{}
	s.rush = noRush
	s.onLane = make([][]*car, len(s.city.Lanes))
	s.astride = make([][]*car, len(s.city.Lanes))
	s.claims = make([][]*car, len(s.city.Lanes))
	s.taken = make([]bool, len(s.city.Spots))
	s.closed, s.closures = make([]bool, len(s.city.Links)), nil
	s.freeSeconds = make([]float64, len(s.city.Links))
	for i := range s.city.Links {
		s.freeSeconds[i] = s.emptyRoad(i)
	}
	s.wrecks, s.chance = nil, source{s.seed ^ 0xc4a5}
	s.liveSeconds = slices.Clone(s.freeSeconds)
	s.stood = make([]int, len(s.city.Links))

	s.signals = make([]signal, len(s.city.Nodes))
	for i := range s.signals {
		s.signals[i] = signal{phase: i % phases, light: Green}
	}

	s.cars = make([]*car, carCount)
	order := rand.New(&source{s.seed}).Perm(len(s.parking))
	buses := 0
	for i := range s.cars {
		c := &car{id: i, kind: kindFor(i), connector: none, leaving: none, line: none, merging: none, from: none, random: tripSource(s.seed, i, 0)}
		if c.kind == Bus {
			c.line = buses % len(s.lines)
			c.stop = buses / len(s.lines) * 3 // spread buses out along their line
			buses++
			c.spot = s.nextStop(c)
		} else {
			c.spot = s.parking[order[i-buses]]
		}
		c.luck = c.random.float() * 100
		c.pace = kinds[c.kind].pace * (0.94 + 0.12*c.random.float())
		c.lane, c.s, c.side = s.city.Spots[c.spot].Lane, s.city.Spots[c.spot].S, parkSide
		s.taken[c.spot] = true
		c.dwell = dwellTime(c) * c.random.float()
		s.cars[i] = c
	}
}

// emptyRoad is how long a link takes without traffic.
func (s *Sim) emptyRoad(link int) float64 {
	l := s.city.Links[link]
	if s.city.Nodes[l.To].Signal {
		return l.Length/l.Speed + junctionDelay
	}
	return l.Length / l.Speed
}

func kindFor(i int) Kind {
	switch i % 200 {
	case 60:
		return Ambulance
	case 160:
		return Police
	}
	pick := i * 37 % 100 // spreads the kinds evenly at any car count
	for k, spec := range kinds {
		if pick < spec.share {
			return Kind(k)
		}
		pick -= spec.share
	}
	return 0
}

func dwellTime(c *car) float64 {
	return kinds[c.kind].dwell + kinds[c.kind].spread*c.random.float()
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
	s.soak()
	s.stepSignals()
	if s.steps%10 == 0 {
		s.measureTraffic()
		s.tendClosures()
		s.tendCrashes()
		s.tendRush()
	}
	s.clearTheWay()

	s.findAstride()
	for _, c := range s.cars {
		if c.state == Parked {
			s.waitAtSpot(c)
			continue
		}
		if (s.steps+c.id)%int(rerouteEvery/Step) == 0 {
			s.avoidClosed(c)
			if s.navigates(c) || c.siren {
				s.reroute(c)
			}
		}
		s.considerLaneChange(c)
		s.claimJunction(c)
	}
	s.askForGaps()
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
	if c.dwell > 0 && !s.closed[s.city.Lanes[c.lane].Link] {
		return
	}
	c.dwell = 0

	// Pull out only into a gap.
	for _, other := range s.astride[c.lane] {
		if other.tail() < c.s+3 && other.s > c.tail()-3-other.v*3 {
			return
		}
	}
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
	if !s.replan(c, s.city.Lanes[c.lane].Link) {
		return
	}
	c.state, c.v, c.waited, c.held = Driving, 0, 0, 0
	c.laneCooldown, c.merging = 4, none
	s.onLane[c.lane] = slices.Insert(s.onLane[c.lane], at, c)
}

// replan gives a car a new destination and frees the old one.
func (s *Sim) replan(c *car, here int) bool {
	old, shared := c.spot, c.garage
	if !s.planTrip(c, here) {
		return false
	}
	if !shared {
		s.taken[old] = false
	}
	return true
}

// planTrip reserves a place to stop and routes to it from a link.
func (s *Sim) planTrip(c *car, here int) bool {
	for range 8 {
		spot := s.destination(c, here)
		garage := s.rush == toWork && c.commutes()
		if spot == none || (!garage && s.taken[spot]) {
			continue
		}
		goal := s.city.Lanes[s.city.Spots[spot].Lane].Link
		if goal == here || s.closed[goal] {
			continue
		}
		path, ok := s.planner.Find(here, goal, s.seconds(c))
		if !ok {
			continue
		}
		if !garage {
			s.taken[spot] = true
		}
		c.route, c.spot, c.garage = path, spot, garage
		return true
	}
	return false
}

func (s *Sim) destination(c *car, here int) int {
	if c.kind == Bus {
		return s.nextStop(c)
	}
	switch {
	case s.rush != noRush && !c.commutes():
		if spot := s.farther(here, c.random.pick(s.parking), c.random.pick(s.parking)); !s.garages[spot] {
			return spot
		}
		return none
	case s.rush == toWork:
		return c.random.pick(s.doors)
	case s.rush == goHome:
		return c.random.pick(s.homes)
	}
	return s.farther(here, c.random.pick(s.parking), c.random.pick(s.parking))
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
	c.braking, c.signalling, c.from = false, 0, none
	c.finished++
	c.random = tripSource(s.seed, c.id, c.finished)
	c.dwell = dwellTime(c)
	if s.rush != noRush && c.commutes() && c.garage == (s.rush == toWork) {
		c.arrived, c.dwell = true, untilNext
	}
	s.leaveLane(c)

	s.trips++
	s.tally.add(c.waited)
	s.waits = append(s.waits, c.waited)
	if len(s.waits) > recentTrips {
		s.waits = s.waits[1:]
	}
}

// navigates reports whether the driver has live navigation. The others know
// the way, but not the traffic.
func (s *Sim) navigates(c *car) bool { return c.luck < float64(s.navigation) }

func (s *Sim) seconds(c *car) []float64 {
	if s.navigates(c) {
		return s.liveSeconds
	}
	return s.freeSeconds
}

// measureTraffic updates how long each link takes from the cars now on it, and
// counts those standing. It runs once a second.
func (s *Sim) measureTraffic() {
	for i, link := range s.city.Links {
		cars, speed := 0, 0.0
		for _, lane := range link.Lanes {
			for _, c := range s.onLane[lane] {
				cars++
				speed += c.v
				if c.held > 0 {
					s.stood[i]++
				}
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

// toSpot is how far ahead the car's parking place is. It is false when the
// car isn't on the right lane yet, or has driven past.
func (s *Sim) toSpot(c *car) (float64, bool) {
	spot := s.city.Spots[c.spot]
	left := spot.S - c.s
	return left, !c.siren && len(c.route) == 1 && c.lane == spot.Lane && left > -1
}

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
	if s.parted {
		s.overtake(c)
	}

	lane := &s.city.Lanes[c.lane]
	if lane.Link >= 0 {
		if left, ok := s.toSpot(c); ok && left < 0.6 && c.v < 1 {
			s.finishTrip(c)
			return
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
	c.lane, c.s, c.from = lane, at, none
	s.onLane[lane] = append(s.onLane[lane], c)
	if s.parted {
		s.overtake(c)
	}
}

// release gives up the car's claim on a junction path.
func (s *Sim) release(c *car, connector int) {
	s.claims[connector] = slices.DeleteFunc(s.claims[connector], func(o *car) bool { return o == c })
}

// drift moves a car sideways: finishing a lane change, pulling out of a spot,
// or easing into one.
func (s *Sim) drift(c *car) {
	target := 0.0
	if left, ok := s.toSpot(c); ok && left < 11 {
		target = parkSide * min(1, (11-left)/9)
	}
	slowest := 0.05 // m/s
	switch {
	case c.siren && c.gap == 0 && c.v < 0.3:
		target = c.side // it stands at the crash
	case c.siren && c.gap != 0:
		target, slowest = c.gap, 0.6
	case c.aside != 0 && target == 0:
		target, slowest = float64(c.aside)*asideBy, 0.6
	}
	const sideways = 1.5 // m/s
	limit := min(sideways, 0.35*c.v+slowest) * Step
	before := c.side
	c.side += max(-limit, min(limit, target-c.side))
	c.sideSpeed = (c.side - before) / Step
	if math.Abs(c.side) < city.LaneWidth-abreast {
		c.from = none
	}
	if c.side == target && c.laneCooldown < 2 {
		c.signalling = 0
	}
	if target > 0 && !c.siren {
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
	if c.kind == Bus {
		pos.Z += busBayHeight * max(0, c.side) / parkSide
	}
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
