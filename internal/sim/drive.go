package sim

import (
	"math"
	"slices"

	"backend/internal/city"
)

// Driving behaviour. Following distance uses the Intelligent Driver Model, a
// standard car-following formula.
const (
	headway     = 1.1 // seconds kept to the car ahead
	standGap    = 2.0 // metres when stopped
	comfortable = 2.4 // m/s² braking
	hardest     = 7.0
	stopLine    = 1.0 // metres before the lane end
	noLimit     = 1e9
)

// fourth is x to the power of 4. math.Pow took a quarter of the simulation time.
func fourth(x float64) float64 { return x * x * x * x }

func (s *Sim) acceleration(c *car) float64 {
	if c.crashed {
		return -s.inWet(hardest, wetGrip)
	}
	lane := &s.city.Lanes[c.lane]
	wanted := lane.Speed * s.pace(c)
	if c.siren {
		wanted *= sirenPace
		if c.gap != 0 {
			wanted = min(wanted, gapPace)
		}
	}
	if c.aside != 0 && c.connector == none {
		wanted = min(wanted, asidePace)
	}
	left := lane.Path.Len() - c.s

	// Slow down in time for a turn or a slower street.
	limitAhead := func(limit, distance float64) {
		wanted = min(wanted, math.Sqrt(limit*limit+2*s.inWet(1.7, wetBraking)*max(0, distance)))
	}
	if lane.Link >= 0 {
		if next := s.nextConnector(c); next != none {
			limitAhead(s.city.Lanes[next].Speed*s.pace(c), left)
		}
	} else {
		limitAhead(s.city.Lanes[lane.To].Speed*s.pace(c), left)
	}
	wanted = max(wanted, 1)

	acc := s.accel(c) * (1 - fourth(c.v/wanted))
	for _, look := range []func(*car) (float64, float64, *car){s.aheadOnPath, s.aheadBeside} {
		if gap, speed, _ := look(c); gap < noLimit {
			acc = min(acc, s.follow(c, wanted, gap, speed, standGap))
		}
	}
	if c.lets != nil {
		// Never brake hard for it: it isn't in this lane yet.
		if gap := c.lets.tail() - c.s; gap > 0 {
			acc = min(acc, max(-s.inWet(comfortable, wetBraking), s.follow(c, wanted, gap, c.lets.v, standGap)))
		}
	}
	if lane.Link >= 0 {
		if gap, ok := s.toSpot(c); ok {
			limit := math.Sqrt(2 * s.inWet(1.3, wetBraking) * max(gap, 0.05))
			if c.v > limit {
				acc = min(acc, -s.inWet(comfortable, wetBraking))
			}
			acc = min(acc, s.follow(c, wanted, gap+0.6, 0, 0.3))
			if gap > 0.4 && c.v < 0.8 && c.side > 2 {
				acc = max(acc, 0.4) // roll the last metre
			}
		} else if gap, ok := s.toWreck(c); ok {
			acc = min(acc, s.follow(c, wanted, max(gap, 0.1), 0, 1))
		} else if c.connector == none {
			acc = min(acc, s.follow(c, wanted, left-stopLine, 0, 0.6))
		}
	}
	return max(-s.inWet(hardest, wetGrip), min(acc, s.accel(c)))
}

const abreast = 2.3 // metres between the middles of two cars that pass each other safely

// findAstride lists the cars that are between two lanes.
func (s *Sim) findAstride() {
	for i := range s.astride {
		s.astride[i] = s.astride[i][:0]
	}
	for _, c := range s.cars {
		if c.from != none {
			s.astride[c.from] = append(s.astride[c.from], c)
		}
	}
}

// ahead returns the gap to the next car in this car's way, its speed, and
// the car itself if there is one.
func (s *Sim) ahead(c *car) (float64, float64, *car) {
	gap, speed, next := s.aheadOnPath(c)
	if g, v, other := s.aheadBeside(c); g < gap {
		return g, v, other
	}
	return gap, speed, next
}

// aheadBeside looks for cars that are between lanes, or that this car passes
// while it is between lanes itself.
func (s *Sim) aheadBeside(c *car) (float64, float64, *car) {
	gap, speed := noLimit, 0.0
	var next *car
	mind := func(cars []*car) {
		for _, other := range cars {
			if g := other.tail() - c.s; other.s > c.s && g < gap && !c.passes(other) {
				gap, speed, next = g, other.v, other
			}
		}
	}
	mind(s.astride[c.lane])
	if c.from != none {
		mind(s.onLane[c.from])
		mind(s.astride[c.from])
	}
	return gap, speed, next
}

// aheadOnPath looks along the car's own lane and way.
func (s *Sim) aheadOnPath(c *car) (float64, float64, *car) {
	list := s.onLane[c.lane]
	for i, other := range list {
		if other == c {
			if front := c.nearest(list[:i]); front != nil {
				return front.tail() - c.s, front.v, front
			}
			break
		}
	}

	lane := &s.city.Lanes[c.lane]
	left := lane.Path.Len() - c.s
	gap, speed := noLimit, 0.0
	var next *car
	see := func(on int, base float64) bool {
		last := s.lastOn(c, on)
		if last == nil {
			return false
		}
		if g := base + last.tail(); g < gap {
			gap, speed, next = g, last.v, last
		}
		return true
	}

	if lane.Link < 0 {
		see(lane.To, left)
		return gap, speed, next
	}
	// A car that has just pulled away may still have its tail in this lane,
	// whichever way it is turning.
	for _, id := range lane.Connectors {
		if cars := s.onLane[id]; len(cars) > 0 && cars[len(cars)-1].tail() < 0 {
			see(id, left)
		}
	}
	if c.connector != none && !see(c.connector, left) {
		path := &s.city.Lanes[c.connector]
		see(path.To, left+path.Path.Len())
	}
	return gap, speed, next
}

// lastOn is the last car on a lane that a car would have to stop for, or nil.
func (s *Sim) lastOn(c *car, lane int) *car { return c.nearest(s.onLane[lane]) }

// nearest is the one of these cars ahead whose tail a car reaches first, or nil.
func (c *car) nearest(ahead []*car) *car {
	var near *car
	for _, front := range slices.Backward(ahead) {
		if c.passes(front) {
			continue
		}
		if near == nil || front.tail() < near.tail() {
			near = front
		}
		if !front.siren { // a siren may be beside a longer car
			break
		}
	}
	return near
}

// ─── Junctions ───────────────────────────────────────────────────────────────

// nextConnector is the junction path from this lane toward the next link, or
// none if the lane doesn't go there.
func (s *Sim) nextConnector(c *car) int {
	if c.connector != none {
		return c.connector
	}
	if len(c.route) < 2 {
		return none
	}
	for _, id := range s.city.Lanes[c.lane].Connectors {
		if s.city.Lanes[s.city.Lanes[id].To].Link == c.route[1] {
			return id
		}
	}
	return none
}

func (s *Sim) incoming(node int) []int { return s.city.ConnectorsAt(node) }

// claimJunction clears a car to enter the junction ahead. A car holds a claim
// only when its whole path is free, including room to leave, so cars never
// stop inside a junction and block it.
func (s *Sim) claimJunction(c *car) {
	c.holds("", nil)
	lane := &s.city.Lanes[c.lane]
	if lane.Link < 0 {
		return
	}
	if c.crashed {
		c.holds(ReasonCrash, nil)
		return
	}
	left := lane.Path.Len() - c.s

	if c.connector != none {
		// Hand the claim back if the light changed and there is time to stop.
		next := &s.city.Lanes[c.connector]
		if s.city.Nodes[next.Node].Signal && !s.mayPass(c, next, left) && left > s.stopping(c.v, 4)+stopLine {
			s.release(c, c.connector)
			c.connector = none
		}
		return
	}
	if _, helping := s.toWreck(c); helping {
		c.holds(ReasonCrash, nil)
		return
	}
	if _, parking := s.toSpot(c); parking || left > s.stopping(c.v, comfortable)+c.v*0.8+6 {
		return
	}
	// Claims are granted in lane order.
	for i, other := range s.onLane[c.lane] {
		if other == c {
			for _, front := range slices.Backward(s.onLane[c.lane][:i]) {
				if c.siren && c.passes(front) {
					continue
				}
				if front.connector == none {
					return
				}
				break
			}
			break
		}
	}

	next := s.nextConnector(c)
	switch {
	case len(c.route) == 1:
		// Couldn't reach the curb in time: go around and try again.
		next = s.leaveBy(c, lane)
	case next == none && c.held < politeWait:
		// In the wrong lane for the turn: stop and wait to be let in.
	case next == none:
		// In the wrong lane for the turn: go where this lane leads instead.
		next = s.leaveBy(c, lane)
	case c.held > 45 && !s.roomBeyond(c, next):
		// The street ahead is full. Take the best other way that is moving.
		if exit := s.bestExit(c, lane, func(id int) bool { return s.roomBeyond(c, id) }); exit != none {
			next = s.detour(c, exit)
		}
	}
	if next == none {
		c.holds(ReasonLane, nil)
		return
	}
	path := &s.city.Lanes[next]
	if s.city.Nodes[path.Node].Signal && !s.mayPass(c, path, left) {
		c.holds(ReasonLight, nil)
		return
	}
	for _, id := range path.Conflicts {
		if len(s.claims[id]) > 0 {
			c.holds(ReasonCrossing, s.claims[id][0])
			return
		}
		if other := s.overdue(id); other != nil && other.held > c.held {
			c.holds(ReasonCrossing, other)
			return
		}
	}
	for _, id := range path.YieldTo {
		if s.arriving(id) {
			c.holds(ReasonYield, nil)
			return
		}
	}
	if !s.roomBeyond(c, next) {
		c.holds(ReasonFull, s.lastOn(c, path.To))
		return
	}
	c.connector = next
	s.claims[next] = append(s.claims[next], c)
}

// leaveBy sends a car out through its lane, or returns none if every way out of
// the lane is closed. Then the car has to change lanes first.
func (s *Sim) leaveBy(c *car, lane *city.Lane) int {
	anyRoad := func(int) bool { return true }
	if exit := s.bestExit(c, lane, anyRoad); exit != none {
		return s.detour(c, exit)
	}
	if len(c.route) == 1 {
		for _, beside := range s.city.Links[lane.Link].Lanes {
			if exit := s.bestExit(c, &s.city.Lanes[beside], anyRoad); exit != none {
				s.detour(c, exit)
				break
			}
		}
	}
	return none
}

const politeWait = 5.0 // seconds a car in the wrong lane waits to be let in

const givenUp = 300.0 // seconds a detour avoids by not coming back

// giveUp makes this street and the one the car can't enter look slow, so that a
// detour doesn't lead around the block and back. Undo it with forget.
func (s *Sim) giveUp(c *car) (old [2]float64) {
	seconds := s.seconds(c)
	for i := range min(2, len(c.route)-1) {
		old[i] = seconds[c.route[i]]
		seconds[c.route[i]] += givenUp
	}
	return old
}

func (s *Sim) forget(c *car, old [2]float64) {
	for i := range min(2, len(c.route)-1) {
		s.seconds(c)[c.route[i]] = old[i]
	}
}

// bestExit is the way out of a lane from which the car reaches its goal soonest,
// among those that are open and fit, or none.
func (s *Sim) bestExit(c *car, lane *city.Lane, fits func(connector int) bool) int {
	defer s.forget(c, s.giveUp(c))
	best, least := none, math.Inf(1)
	for _, id := range lane.Connectors {
		link := s.city.Lanes[s.city.Lanes[id].To].Link
		if s.closed[link] || !fits(id) {
			continue
		}
		path, ok := s.planner.Find(link, c.route[len(c.route)-1], s.seconds(c))
		if !ok {
			continue
		}
		total := 0.0
		for _, l := range path {
			total += s.seconds(c)[l]
		}
		if total < least {
			best, least = id, total
		}
	}
	return best
}

// detour re-plans the trip through a different exit.
func (s *Sim) detour(c *car, connector int) int {
	link := s.city.Lanes[s.city.Lanes[connector].To].Link
	old := s.giveUp(c)
	path, ok := s.planner.Find(link, c.route[len(c.route)-1], s.seconds(c))
	s.forget(c, old)
	if !ok {
		return none
	}
	c.route = append([]int{c.route[0]}, path...)
	return connector
}

func (s *Sim) mayPass(c *car, path *city.Lane, left float64) bool {
	switch s.signals[path.Node].show(path.Phase) {
	case Green:
		return true
	case Yellow:
		// Too late to stop, or a left turn that waited for its gap.
		return left < s.stopping(c.v, 3)+stopLine || (path.Turn == city.Left && left < 4)
	default:
		return false
	}
}

const patience = 60.0 // seconds at the stop line before others let a car go first

// overdue returns the car that has waited too long for a gap to take a
// connector. Without it, steady traffic could keep someone waiting forever.
func (s *Sim) overdue(connector int) *car {
	cars := s.onLane[s.city.Lanes[connector].From]
	if len(cars) == 0 {
		return nil
	}
	c := cars[0]
	waits := c.held > patience && (c.why == ReasonCrossing || c.why == ReasonYield)
	if !waits || c.connector != none || s.nextConnector(c) != connector {
		return nil
	}
	return c
}

// arriving reports whether a car with priority is about to take a connector.
func (s *Sim) arriving(connector int) bool {
	path := &s.city.Lanes[connector]
	if s.signals[path.Node].show(path.Phase) != Green {
		return false
	}
	for _, other := range s.onLane[path.From] {
		left := s.city.Lanes[path.From].Path.Len() - other.s
		if left > 60 {
			break
		}
		if other.v > 1 && left/other.v < 4 && s.nextConnector(other) == connector {
			return true
		}
	}
	return false
}

// roomBeyond reports whether the car fits on the lane after the connector,
// counting others already cleared to go there.
func (s *Sim) roomBeyond(c *car, connector int) bool {
	to := s.city.Lanes[connector].To
	room := s.city.Lanes[to].Path.Len()
	if last := s.lastOn(c, to); last != nil {
		// Even if that car is moving: it may stop, and strand this one in the
		// junction.
		room = last.tail()
	}
	for _, id := range s.incoming(s.city.Lanes[connector].Node) {
		if s.city.Lanes[id].To != to {
			continue
		}
		for _, other := range s.claims[id] {
			if other.lane != to {
				room -= other.length() + standGap
			}
		}
	}
	return room > c.length()+standGap
}

// ─── Lane changes ────────────────────────────────────────────────────────────

// considerLaneChange moves a car over when its route needs another lane, or
// when the lane beside it is clearly faster.
func (s *Sim) considerLaneChange(c *car) {
	c.merging = none
	lane := &s.city.Lanes[c.lane]
	if c.gap != 0 && lane.Link >= 0 && c.connector == none {
		s.slipOver(c, &s.city.Links[lane.Link], lane.Index)
		return
	}
	if lane.Link < 0 || c.connector != none || c.crashed || c.aside != 0 || c.side > 0.1 || c.side < -0.1 {
		return
	}
	link := &s.city.Links[lane.Link]
	if len(link.Lanes) < 2 || c.s < 14 {
		return
	}
	left := lane.Path.Len() - c.s

	need := s.lanesToMove(c, link, lane.Index)
	if s.wreckAhead(c, c.lane) {
		need = 1 // around it, on whichever side there is a free lane
		if lane.Index+1 >= len(link.Lanes) || s.wreckAhead(c, link.Lanes[lane.Index+1]) {
			need = -1
		}
	}
	if need == 0 {
		if c.laneCooldown > 0 || left < 70 || c.v < 1.5 {
			return
		}
		gap, speed, _ := s.ahead(c)
		if gap > 45 || speed > lane.Speed*s.pace(c)*0.9 {
			return
		}
		here := s.follow(c, lane.Speed*s.pace(c), gap, speed, standGap)
		for _, to := range []int{lane.Index - 1, lane.Index + 1} {
			if to < 0 || to >= len(link.Lanes) || s.lanesToMove(c, link, to) != 0 {
				continue
			}
			if there, ok := s.gapIn(c, link.Lanes[to], 1); ok && there > here+0.5 {
				s.changeLane(c, link.Lanes[to], to-lane.Index)
				return
			}
		}
		return
	}

	step := 1
	if need < 0 {
		step = -1
	}
	if to := lane.Index + step; to < 0 || to >= len(link.Lanes) || s.wreckAhead(c, link.Lanes[to]) {
		return // wait until past the crash
	}
	if left < 220 {
		c.signalling = int8(step)
		c.merging = link.Lanes[lane.Index+step]
	}
	// The closer the turn, the smaller the gap a driver accepts.
	urgency := max(0.35, min(1, left/150))
	if _, ok := s.gapIn(c, link.Lanes[lane.Index+step], urgency); ok {
		s.changeLane(c, link.Lanes[lane.Index+step], step)
	}
}

// askForGaps finds, for every car that must change lanes, the driver behind the
// place it needs. That driver holds back, but only while rolling: a standing
// one could hold up its whole lane for a car that can't move either.
func (s *Sim) askForGaps() {
	for _, c := range s.cars {
		c.lets = nil
	}
	for _, c := range s.cars {
		if c.state != Driving || c.merging == none {
			continue
		}
		for _, other := range s.onLane[c.merging] {
			if other.s < c.tail() {
				if other.v > 1 && other.connector == none && other.lets == nil {
					other.lets = c
				}
				break
			}
		}
	}
}

// lanesToMove is how many lanes right (or left, if negative) the car must go
// to follow its route.
func (s *Sim) lanesToMove(c *car, link *city.Link, index int) int {
	if len(c.route) == 1 {
		return len(link.Lanes) - 1 - index // parking is on the right
	}
	best := 0
	found := false
	for i, id := range link.Lanes {
		for _, next := range s.city.Lanes[id].Connectors {
			if s.city.Lanes[s.city.Lanes[next].To].Link == c.route[1] {
				if d := i - index; !found || abs(d) < abs(best) {
					best, found = d, true
				}
			}
		}
	}
	return best
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// gapIn checks whether the car fits into another lane, and returns how it
// could accelerate there. care scales the space it wants.
func (s *Sim) gapIn(c *car, lane int, care float64) (float64, bool) {
	for _, other := range s.astride[lane] {
		if other != c && other.tail() < c.s+standGap*care+s.brakingRoom(c.v, other.v) && other.s > c.tail()-standGap*care-s.brakingRoom(other.v, c.v) {
			return 0, false
		}
	}
	acc := s.accel(c)
	for _, other := range s.onLane[lane] {
		if other.s >= c.s {
			gap := other.tail() - c.s
			if gap < standGap*care+s.brakingRoom(c.v, other.v) {
				return 0, false
			}
			acc = s.follow(c, s.city.Lanes[lane].Speed*s.pace(c), gap, other.v, standGap)
			continue
		}
		gap := c.tail() - other.s
		return acc, gap > standGap*care+other.v*0.5*care+s.brakingRoom(other.v, c.v)
	}
	// Nobody behind on this street yet: look at those about to enter it.
	for _, id := range s.incoming(s.city.Links[s.city.Lanes[lane].Link].From) {
		path := &s.city.Lanes[id]
		if path.To != lane {
			continue
		}
		for _, other := range s.claims[id] {
			gap := c.tail() + path.Path.Len() - other.s
			switch other.lane {
			case lane:
				continue // its tail is still on the junction
			case path.From:
				gap += s.city.Lanes[path.From].Path.Len()
			}
			if gap < standGap*care+other.v*0.5*care+s.brakingRoom(other.v, c.v) {
				return 0, false
			}
		}
	}
	return acc, true
}

// brakingRoom is the space a faster car needs behind a slower one, which may
// brake as well.
func (s *Sim) brakingRoom(v, ahead float64) float64 {
	return max(0, (v-ahead)*1.5, (v*v-ahead*ahead)/(2*0.8*s.inWet(hardest, wetGrip)))
}

func (s *Sim) changeLane(c *car, to, direction int) {
	s.leaveLane(c)
	list := s.onLane[to]
	at := 0
	for at < len(list) && list[at].s >= c.s {
		at++
	}
	list = append(list, nil)
	copy(list[at+1:], list[at:])
	list[at] = c
	s.onLane[to] = list

	if !c.siren { // it drives between the lanes
		c.from = c.lane
		s.astride[c.from] = append(s.astride[c.from], c)
	}
	c.lane = to
	c.side = -float64(direction) * city.LaneWidth
	c.laneCooldown = 5
	c.signalling = int8(direction)
}
