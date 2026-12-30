package sim

// Every stopped car knows what holds it: the car ahead, or something at the
// junction. Following those links leads to where a jam starts.

type Reason string

const (
	ReasonLight    Reason = "light"    // red light
	ReasonCrossing Reason = "crossing" // cars crossing its path
	ReasonYield    Reason = "yield"    // giving way to oncoming traffic
	ReasonFull     Reason = "full"     // no room on the street ahead
	ReasonLane     Reason = "lane"     // needs a gap in another lane
	ReasonParking  Reason = "parking"  // pulling into a parking spot or stop
	ReasonCrash    Reason = "crash"    // it crashed, or helps at a crash
	ReasonLoop     Reason = "loop"     // cars waiting for each other in a circle
	ReasonMoving   Reason = "moving"   // nothing any more: the queue is clearing
)

// Jam is a queue seen from one car in it.
type Jam struct {
	Chain  []int  `json:"chain"` // car ids, from this car to the one the jam starts with
	Why    Reason `json:"why"`   // what holds the first car
	Street string `json:"street"`
	Held   int    `json:"held"` // cars standing still because of the first car, in all queues behind it
}

// holds puts a car's reason for waiting at a junction on record.
func (c *car) holds(why Reason, by *car) { c.why, c.by = why, by }

func (c *car) stuck() bool { return c.state == Driving && c.held > 0 }

// heldBy is the car this one waits for, or nil and the reason if the trouble
// starts here.
func (s *Sim) heldBy(c *car) (*car, Reason) {
	if gap, _, other := s.ahead(c); other != nil && gap < 2*standGap+1 {
		return other, ""
	}
	if !c.stuck() {
		if _, ok := s.toSpot(c); ok {
			return nil, ReasonParking
		}
		return nil, ReasonMoving
	}
	switch c.why {
	case ReasonFull:
		if c.by != nil {
			return c.by, ""
		}
		return nil, ReasonFull
	case "":
		return nil, ReasonMoving
	}
	return nil, c.why
}

type start struct {
	car *car
	why Reason
}

// trace finds where the queue a car stands in starts. known remembers the
// answers for cars already visited.
func (s *Sim) trace(c *car, known map[*car]start) start {
	var path []*car
	onPath := map[*car]bool{}
	var found start
	for {
		if k, ok := known[c]; ok {
			found = k
			break
		}
		if onPath[c] {
			found = start{c, ReasonLoop}
			break
		}
		path = append(path, c)
		onPath[c] = true
		next, why := s.heldBy(c)
		if next == nil {
			found = start{c, why}
			break
		}
		c = next
	}
	for _, p := range path {
		known[p] = found
	}
	return found
}

// jams counts the cars standing still behind every starting point.
func (s *Sim) jams() (known map[*car]start, held map[*car]int) {
	known, held = map[*car]start{}, map[*car]int{}
	for _, c := range s.cars {
		if c.stuck() {
			held[s.trace(c, known).car]++
		}
	}
	return known, held
}

func (s *Sim) jamOf(c *car) *Jam {
	if !c.stuck() {
		return nil
	}
	known, held := s.jams()
	first := known[c]
	j := &Jam{Why: first.why, Street: s.streetName(first.car.lane), Held: held[first.car]}
	seen := map[*car]bool{}
	for at := c; at != nil && !seen[at]; {
		seen[at] = true
		j.Chain = append(j.Chain, at.id)
		if at == first.car {
			break
		}
		at, _ = s.heldBy(at)
	}
	return j
}

// worstJam is the longest queue in the city that isn't clearing yet, seen from
// the car it starts with.
func (s *Sim) worstJam() *Jam {
	known, held := s.jams()
	var worst *car
	for _, c := range s.cars { // in order, so ties don't flicker
		if n := held[c]; n > 0 && known[c].why != ReasonMoving && (worst == nil || n > held[worst]) {
			worst = c
		}
	}
	if worst == nil {
		return nil
	}
	return &Jam{Chain: []int{worst.id}, Why: known[worst].why, Street: s.streetName(worst.lane), Held: held[worst]}
}

const bigJam = 10 // cars

type jamList struct {
	known map[*car]start
	held  map[*car]int
}

// bigJams lists the long queues that aren't clearing yet.
func (s *Sim) bigJams() jamList {
	known, held := s.jams()
	for c, n := range held {
		if n < bigJam || known[c].why == ReasonMoving {
			delete(held, c)
		}
	}
	return jamList{known, held}
}
