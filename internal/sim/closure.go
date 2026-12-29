package sim

import (
	"cmp"
	"errors"
	"math"
	"slices"

	"backend/internal/geom"
)

// Streets can close, now or on a schedule. When the time comes nobody may
// enter, the cars inside leave, and once the last one is gone the street is
// closed until it reopens.

type ClosureState string

const (
	Planned  ClosureState = "planned"
	Clearing ClosureState = "clearing" // no way in, and cars still leaving
	Closed   ClosureState = "closed"
)

const (
	closedSeconds = 1e5 // makes any other way better than a closed street
	never         = math.MaxInt
)

var (
	ErrNoStreet      = errors.New("There is no such street.")
	ErrAlreadyClosed = errors.New("That street already has a closure. Reopen it first.")
	ErrCutsOff       = errors.New("That street has to stay open: some places would have no other way out.")
	ErrStrands       = errors.New("Reopen the closed streets around it first: nobody could get there yet.")
)

type closure struct {
	id           int   // its lowest link, as a street has one closure at most
	links        []int // both ways
	starts, ends int   // steps
	blocks, of   int   // how many of the street's blocks it closes
	state        ClosureState
}

// ClosureView is a closure as the browser shows it.
type ClosureView struct {
	ID     int          `json:"id"`
	Links  []int        `json:"links"`
	Street string       `json:"street"`
	Blocks int          `json:"blocks"`
	Of     int          `json:"of"` // blocks the street has
	State  ClosureState `json:"state"`
	Starts int          `json:"starts"` // seconds from now
	Ends   int          `json:"ends"`   // seconds from now, or -1 if it stays closed
	Inside int          `json:"inside"` // cars that still have to leave
}

// ScheduleClosure closes one block of a street, or as much of the whole street
// as possible, after a delay and for a duration in seconds. No duration means
// until it is reopened.
func (s *Sim) ScheduleClosure(link int, whole bool, after, lasting int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if link < 0 || link >= len(s.city.Links) {
		return ErrNoStreet
	}
	blocks := s.blocks(link)
	c := closure{starts: s.steps + steps(after), ends: never, state: Planned, of: len(blocks)}
	if lasting > 0 {
		c.ends = c.starts + steps(lasting)
	}
	if !whole {
		blocks = blocks[:1]
	}
	reason := error(nil)
	for _, block := range blocks {
		if s.hasClosure(block) {
			reason = cmp.Or(reason, ErrAlreadyClosed)
			continue
		}
		// Some blocks are the only way out of a side street: leave those open.
		more := c
		more.links = append(slices.Clone(c.links), block...)
		if !s.workable(append(slices.Clone(s.closures), more)) {
			reason = cmp.Or(reason, ErrCutsOff)
			continue
		}
		c = more
		c.blocks++
	}
	if c.blocks == 0 {
		return reason
	}
	c.id = slices.Min(c.links)
	s.closures = append(s.closures, c)
	s.tendClosures()
	return nil
}

func (s *Sim) hasClosure(links []int) bool {
	return slices.ContainsFunc(s.closures, func(c closure) bool { return slices.Contains(c.links, links[0]) })
}

// Reopen ends a closure early, or cancels a planned one.
func (s *Sim) Reopen(id int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.closures, func(c closure) bool { return c.id == id })
	if i < 0 {
		return nil // it just reopened by itself
	}
	left := slices.Delete(slices.Clone(s.closures), i, i+1)
	if !s.workable(left) {
		return ErrStrands
	}
	s.open(s.closures[i])
	s.closures = left
	return nil
}

func steps(seconds int) int { return int(float64(seconds) / Step) }

// blocks lists the links of every block of a street, both ways, nearest to the
// given link first. The first block is the link's own.
func (s *Sim) blocks(link int) [][]int {
	l := s.city.Links[link]
	middle := func(road int) geom.Vec { path := s.city.Roads[road].Center; return path.At(path.Len() / 2) }
	byRoad := map[int][]int{}
	var roads []int
	for _, o := range s.city.Links {
		if s.city.Roads[o.Road].Name != s.city.Roads[l.Road].Name {
			continue
		}
		if byRoad[o.Road] == nil {
			roads = append(roads, o.Road)
		}
		byRoad[o.Road] = append(byRoad[o.Road], o.ID)
	}
	from := middle(l.Road)
	slices.SortStableFunc(roads, func(a, b int) int {
		return cmp.Compare(middle(a).Dist(from), middle(b).Dist(from))
	})
	blocks := make([][]int, len(roads))
	for i, road := range roads {
		blocks[i] = byRoad[road]
	}
	return blocks
}

// workable reports whether every open street can be reached and left at all
// times under a schedule. The closed set only changes when a closure starts or
// ends, so those moments are enough.
func (s *Sim) workable(schedule []closure) bool {
	moments := []int{s.steps}
	for _, c := range schedule {
		moments = append(moments, max(c.starts, s.steps), c.ends)
	}
	for _, at := range moments {
		closed := make([]bool, len(s.city.Links))
		for _, c := range schedule {
			if c.starts <= at && at < c.ends {
				for _, l := range c.links {
					closed[l] = true
				}
			}
		}
		if !s.connected(closed) {
			return false
		}
	}
	return true
}

// tendClosures starts, finishes clearing, and ends closures that are due.
func (s *Sim) tendClosures() {
	started := false
	// Ends go first, so streets that swap at the same moment are never both shut.
	s.closures = slices.DeleteFunc(s.closures, func(c closure) bool {
		if s.steps < c.ends {
			return false
		}
		s.open(c)
		return true
	})
	for i := range s.closures {
		c := &s.closures[i]
		if c.state == Planned && s.steps >= c.starts {
			c.state, started = Clearing, true
			for _, l := range c.links {
				s.closed[l] = true
				s.freeSeconds[l], s.liveSeconds[l] = closedSeconds, closedSeconds
			}
		}
		if c.state == Clearing && s.inside(c.links) == 0 {
			c.state = Closed
		}
	}
	if !started {
		return
	}
	for _, c := range s.cars {
		if c.state == Driving {
			s.avoidClosed(c)
		}
	}
}

func (s *Sim) open(c closure) {
	if c.state == Planned {
		return
	}
	for _, l := range c.links {
		s.closed[l] = false
		s.freeSeconds[l] = s.emptyRoad(l)
		s.liveSeconds[l] = s.freeSeconds[l]
	}
}

// inside counts the cars on some links, parked there, or already on their way
// in through a junction.
func (s *Sim) inside(links []int) int {
	n := 0
	for _, c := range s.cars {
		lane := &s.city.Lanes[c.lane]
		if lane.Link < 0 {
			lane = &s.city.Lanes[lane.To]
		}
		if slices.Contains(links, lane.Link) {
			n++
		} else if c.connector != none && slices.Contains(links, s.city.Lanes[s.city.Lanes[c.connector].To].Link) {
			n++
		}
	}
	return n
}

// avoidClosed sends a car another way if its route uses a closed street, and
// to another parking place if its own is on one.
func (s *Sim) avoidClosed(c *car) {
	ahead := c.route[1:]
	if c.connector != none && s.city.Lanes[c.lane].Link >= 0 && len(ahead) > 0 {
		ahead = ahead[1:] // already cleared to enter that street
	}
	from := c.route[:len(c.route)-len(ahead)]
	here := from[len(from)-1]
	goal := c.route[len(c.route)-1]
	if s.closed[goal] {
		old := c.spot
		if s.planTrip(c, here) {
			s.taken[old] = false
			c.route = append(slices.Clone(from), c.route[1:]...)
		}
		return
	}
	if !slices.ContainsFunc(ahead, func(link int) bool { return s.closed[link] }) {
		return
	}
	if path, ok := s.planner.Find(here, goal, s.seconds(c)); ok {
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
