package sim

import "backend/internal/learn"

// The two choices of a light, as the network numbers them.
const (
	keepGreen = iota
	switchGreen
)

// Learned lets a trained network decide, except where the choice is obvious.
type Learned struct{ Net *learn.Network }

func (l Learned) wantsSwitch(s *Sim, node int) bool {
	if change, sure := s.obvious(node); sure {
		return change
	}
	seen := s.look(node)
	return cheaper(l.Net.Costs(&seen)) == switchGreen
}

const soon = 10.0 // seconds; a light needs 4.5 to change, and drivers brake early

// obvious is sure when only one street has cars near: that street gets green.
// If nobody is near, the street where a car arrives soon gets it, so the car
// needn't brake.
func (s *Sim) obvious(node int) (change, sure bool) {
	now := s.signals[node].phase
	here, there := s.anyone(node, now, near), s.anyone(node, 1-now, near)
	if !here && !there {
		arriving := func(c *car, left float64) bool { return left < soon*max(1, c.v) }
		here, there = s.anyone(node, now, arriving), s.anyone(node, 1-now, arriving)
	}
	return there, here != there
}

func near(_ *car, left float64) bool { return left <= pressureReach }

// anyone looks for a car that will cross the junction and fits. left is how
// far it still has to go.
func (s *Sim) anyone(node, phase int, fits func(c *car, left float64) bool) bool {
	found := false
	s.approaches(node, phase, func(lane int) {
		length := s.city.Lanes[lane].Path.Len()
		for _, c := range s.onLane[lane] {
			found = found || (fits(c, length-c.s) && s.nextConnector(c) != none)
		}
	})
	return found
}

func cheaper(costs [learn.Choices]float64) int {
	if costs[switchGreen] < costs[keepGreen] {
		return switchGreen
	}
	return keepGreen
}

const (
	streetsPerPhase = 2
	perStreet       = 6
)

// look describes a junction in numbers of about 0 to 1. The streets that have
// green come first, so the network needn't learn everything once per phase.
func (s *Sim) look(node int) (in learn.Input) {
	sig := &s.signals[node]
	for i, phase := range [phases]int{sig.phase, 1 - sig.phase} {
		for j, link := range s.streets(node, phase) {
			if link == none {
				continue
			}
			lanes := s.city.Links[link].Lanes
			near, standing, longest, full := 0, 0, 0.0, 0.0
			for _, lane := range lanes {
				s.nearJunction(lane, func(c *car) {
					near++
					if c.held > 0 {
						standing++
					}
					longest = max(longest, c.held)
					if next := s.nextConnector(c); next != none {
						full += s.fullness(s.city.Lanes[next].To)
					}
				})
			}
			const crowd = 10 // cars per lane that fill the 80 m
			const widest = 3 // lanes
			room := float64(len(lanes) * crowd)
			copy(in[(i*streetsPerPhase+j)*perStreet:], []float64{
				1, float64(near) / room, float64(standing) / room, min(1, longest/120), full / float64(max(1, near)),
				float64(len(lanes)) / widest, // or a full wide street would look like a full narrow one
			})
		}
	}
	in[learn.Inputs-1] = min(1, sig.since/maxGreen)
	return in
}

// streets lists the links that get green in a phase, or none.
func (s *Sim) streets(node, phase int) [streetsPerPhase]int {
	found := [streetsPerPhase]int{none, none}
	s.approaches(node, phase, func(lane int) {
		link := s.city.Lanes[lane].Link
		for i := range found {
			if found[i] == none {
				found[i] = link
			}
			if found[i] == link {
				return
			}
		}
	})
	return found
}

// ─── Practice ────────────────────────────────────────────────────────────────

const (
	costScale    = 0.01 // keeps the numbers the network must guess small
	waitCosts    = 30.0 // seconds of the longest wait that cost as much as one more standing car
	impatient    = 60.0 // seconds of standing that make a car count double
	stillMatters = 0.90 // of a cost one second later; looking further did worse
)

// cost is how bad one second at a junction is: every car counts by how much
// slower than usual it drives, up to 1 when it stands, and more the longer it
// has stood, so a few cars on a side street aren't outvoted for long. The
// longest wait counts extra, so nobody is forgotten.
func (s *Sim) cost(node int) float64 {
	slowed, longest := 0.0, 0.0
	for phase := range phases {
		s.approaches(node, phase, func(lane int) {
			s.nearJunction(lane, func(c *car) {
				slowed += (1 + c.held/impatient) * max(0, 1-c.v/(s.city.Lanes[lane].Speed*s.pace(c)))
				longest = max(longest, c.held)
			})
		})
	}
	return costScale * (slowed + longest/waitCosts)
}

// Student controls the lights of one city while a network is trained. It
// sometimes tries something at random, and hands over what came of every choice
// that wasn't obvious.
type Student struct {
	Net     *learn.Network
	Explore float64 // chance of a random choice
	Save    func(learn.Moment)

	random source
	open   map[int]*learn.Moment // choices whose cost is still counting, by junction
}

func NewStudent(net *learn.Network, seed uint64, save func(learn.Moment)) *Student {
	return &Student{Net: net, Save: save, random: source{seed}, open: map[int]*learn.Moment{}}
}

func (st *Student) wantsSwitch(s *Sim, node int) bool {
	if change, sure := s.obvious(node); sure {
		return change // the cost keeps counting for the last real choice
	}
	seen := s.look(node)
	if m := st.open[node]; m != nil {
		m.Next = seen
		st.Save(*m)
	}
	choice := cheaper(st.Net.Costs(&seen))
	if st.random.float() < st.Explore {
		choice = st.random.pick([]int{keepGreen, switchGreen})
	}
	st.open[node] = &learn.Moment{Seen: seen, Choice: choice, Later: 1}
	return choice == switchGreen
}

// Practice runs the city for some seconds under a student.
func (s *Sim) Practice(st *Student, seconds int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.control = st
	for range seconds {
		// Lights decide at the start of a second. Count just before the next one.
		for range steps(1) - 1 {
			s.step()
		}
		for node, m := range st.open {
			m.Cost += m.Later * s.cost(node)
			m.Later *= stillMatters
		}
		s.step()
	}
}
