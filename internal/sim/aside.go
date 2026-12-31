package sim

import (
	"slices"

	"backend/internal/city"
)

// Drivers who hear a siren behind them move to the sides and slow down, so the
// ambulance or police car can drive through the gap between them. On streets
// with one lane each way, oncoming cars make room as well.

const (
	sirenHeard = 80.0 // metres ahead of the siren
	asideBy    = 0.65 // metres a driver moves over
	asidePace  = 4.0  // m/s, while the siren is near
	gapPace    = 10.0 // m/s, between the others
	gapAhead   = 45.0 // metres before the first car that the siren heads for the gap
	alongside  = 15.0 // metres around a standing siren that others stay aside
)

// clearTheWay decides anew who has to make room, and which gap each siren takes.
func (s *Sim) clearTheWay() {
	if len(s.wrecks) == 0 && !s.parted {
		return
	}
	for _, c := range s.cars {
		c.aside, c.gap = 0, 0
	}
	s.parted = len(s.wrecks) > 0
	for i := range s.wrecks {
		w := &s.wrecks[i]
		if w.helper == none {
			continue
		}
		c := s.cars[w.helper]
		lane := &s.city.Lanes[c.lane]
		if w.there > 0 || (lane.Link == w.link && c.v < 0.1) {
			// It stands between the lanes: pass it slowly, and at the side.
			if lane.Link >= 0 && (c.side > 0.5 || c.side < -0.5) {
				s.part(lane.Link, s.gapBeside(c, lane), c.s-alongside, c.s+alongside)
			}
			continue
		}
		ahead := sirenHeard
		if lane.Link >= 0 {
			gap := s.gapBeside(c, lane)
			near := s.part(lane.Link, gap, c.tail(), c.s+sirenHeard)
			if near[lane.Index] < c.s+gapAhead {
				c.gap = s.gapFrom(lane, gap)
			}
			ahead -= lane.Path.Len() - c.s
		} else {
			ahead -= lane.Path.Len() - c.s
			to := &s.city.Lanes[lane.To]
			gap := s.gapBeside(c, to)
			if near := s.part(to.Link, gap, 0, ahead); near[to.Index] < gapAhead {
				c.gap = s.gapFrom(to, gap)
			}
			continue
		}
		if next := s.nextConnector(c); next != none && ahead > 0 {
			to := &s.city.Lanes[s.city.Lanes[next].To]
			s.part(to.Link, max(1, to.Index), 0, ahead)
		}
	}
}

// gapBeside is the gap a siren takes on a street: 1 is between the two leftmost
// lanes, and so on. It is on the side it has to change to.
func (s *Sim) gapBeside(c *car, lane *city.Lane) int {
	link := &s.city.Links[lane.Link]
	left, right := max(1, lane.Index), lane.Index+1
	if lane.ID == c.lane && right < len(link.Lanes) && (c.side > 0.5 || c.side < -0.5) && s.besideOthers(c) {
		// No room to cross over to the other gap.
		if c.side > 0 {
			return right
		}
		return left
	}
	if len(c.route) > 0 && c.route[0] == lane.Link && s.lanesToMove(c, link, lane.Index) > 0 {
		return right
	}
	return left
}

// besideOthers reports whether a siren is passing someone in its own lane.
func (s *Sim) besideOthers(c *car) bool {
	for _, other := range s.onLane[c.lane] {
		if other != c && other.s > c.tail()-2 && other.tail() < c.s+8 {
			return true
		}
	}
	return false
}

// gapFrom is how far a gap is to the side of a lane.
func (s *Sim) gapFrom(lane *city.Lane, gap int) float64 {
	if len(s.city.Links[lane.Link].Lanes) == 1 {
		if !s.shared(lane.Link) {
			return 0
		}
		return -city.LaneWidth/2 + 0.15 // over the centre line
	}
	if lane.Index < gap {
		return city.LaneWidth / 2
	}
	return -city.LaneWidth / 2
}

// shared reports whether nothing but paint divides a street from its oncoming lane.
func (s *Sim) shared(link int) bool {
	road := &s.city.Roads[s.city.Links[link].Road]
	return road.Median == 0 && road.Fwd == 1 && road.Back == 1
}

// part moves the cars on a stretch of a street aside. It returns the position
// of the first one by lane, or noLimit.
func (s *Sim) part(link, gap int, from, to float64) [8]float64 {
	var first [8]float64
	for i := range first {
		first[i] = noLimit
	}
	l := &s.city.Links[link]
	if len(l.Lanes) == 1 {
		if !s.shared(link) {
			return first
		}
		for _, other := range s.bothWays(link) {
			if other != link {
				s.moveOver(s.city.Links[other].Lanes[0], 1, l.Length-to, l.Length-from)
			}
		}
		first[0] = s.moveOver(l.Lanes[0], 1, from, to)
		return first
	}
	for i, lane := range l.Lanes {
		side := int8(1)
		if i < gap {
			side = -1
		}
		first[i] = s.moveOver(lane, side, from, to)
	}
	return first
}

func (s *Sim) moveOver(lane int, side int8, from, to float64) float64 {
	first := noLimit
	for _, c := range s.onLane[lane] {
		if c.siren || c.crashed || c.s < from || c.tail() > to {
			continue
		}
		c.aside = side
		first = c.tail() // the list runs from front to back
	}
	return first
}

// madeRoom reports whether a driver has moved over far enough to be passed.
func (c *car) madeRoom() bool { return c.aside != 0 && c.side*float64(c.aside) > asideBy-0.2 }

// passes reports whether a car needn't stop for another one in its lane:
// a siren for those who made room, and they for the siren.
func (c *car) passes(other *car) bool {
	if !c.siren {
		return c.aside != 0 && other.siren
	}
	inGap := c.gap != 0 && c.side-c.gap < 0.4 && c.side-c.gap > -0.4
	return other.madeRoom() && (inGap || other.lane != c.lane || other.tail() < c.s)
}

// slipOver changes the lane a siren counts as being in, while it drives between two.
func (s *Sim) slipOver(c *car, link *city.Link, index int) {
	need := s.lanesToMove(c, link, index)
	if need == 0 {
		return
	}
	step := 1
	if need < 0 {
		step = -1
	}
	after := c.side - float64(step)*city.LaneWidth
	if after > city.LaneWidth/2+0.3 || after < -city.LaneWidth/2-0.3 || s.wreckAhead(c, link.Lanes[index+step]) {
		return
	}
	for _, other := range s.onLane[link.Lanes[index+step]] {
		if other.s > c.tail()-1 && other.tail() < c.s+1 && !other.madeRoom() {
			return
		}
	}
	s.changeLane(c, link.Lanes[index+step], step)
	c.side = after
}

// overtake keeps a lane's list in order while a siren passes others in it,
// or they roll past the siren.
func (s *Sim) overtake(c *car) {
	list := s.onLane[c.lane]
	for i := slices.Index(list, c); i > 0 && list[i-1].s < c.s; i-- {
		list[i-1], list[i] = c, list[i-1]
	}
}
