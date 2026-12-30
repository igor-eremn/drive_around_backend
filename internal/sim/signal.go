package sim

import "math"

// The safety rules, in seconds. They hold for every controller.
const (
	minGreen   = 5.0
	maxGreen   = 60.0 // if someone waits on the other side
	yellowTime = 3.0
	allRedTime = 1.5
	phases     = 2

	decideEvery = 1.0
)

type Light uint8

const (
	Red Light = iota
	Yellow
	Green
)

// signal is one junction's traffic light. Phase 0 serves one street, phase 1
// the street crossing it.
type signal struct {
	phase int
	light Light    // of the current phase; the other phase is always red
	since float64  // seconds since the light last changed
	last  Decision // why it last switched
}

func (s *signal) show(phase int) Light {
	if phase != s.phase {
		return Red
	}
	return s.light
}

// Controller decides when lights switch. It is asked about one junction at a
// time, once a second, and only when the safety rules leave a choice.
type Controller interface {
	wantsSwitch(s *Sim, node int) bool
}

func (s *Sim) stepSignals() {
	deciding := s.steps%int(decideEvery/Step) == 0
	for node := range s.signals {
		if !s.city.Nodes[node].Signal {
			continue
		}
		sig := &s.signals[node]
		sig.since += Step
		over := func(seconds float64) bool { return sig.since > seconds-Step/2 }
		switch sig.light {
		case Green:
			if !deciding || !over(minGreen) {
				continue
			}
			if wants := s.sirenPhase(node); wants != none {
				if wants != sig.phase {
					sig.last = s.explain(node)
					sig.light, sig.since = Yellow, 0
				}
				continue
			}
			if (over(maxGreen) && s.someoneWaits(node, 1-sig.phase)) || s.control.wantsSwitch(s, node) {
				sig.last = s.explain(node)
				sig.light, sig.since = Yellow, 0
			}
		case Yellow:
			if over(yellowTime) {
				sig.light, sig.since = Red, 0
			}
		case Red:
			if over(allRedTime) {
				sig.phase, sig.light, sig.since = (sig.phase+1)%phases, Green, 0
			}
		}
	}
}

// approaches calls visit for every lane that leads into a junction and gets
// green in a phase.
func (s *Sim) approaches(node, phase int, visit func(lane int)) {
	for _, id := range s.incoming(node) {
		path := &s.city.Lanes[id]
		if path.Phase == phase && s.city.Lanes[path.From].Connectors[0] == id {
			visit(path.From)
		}
	}
}

func (s *Sim) someoneWaits(node, phase int) bool {
	found := false
	s.approaches(node, phase, func(lane int) {
		for _, c := range s.onLane[lane] {
			found = found || (c.held > 0 && len(c.route) > 1)
		}
	})
	return found
}

// ─── Controllers ─────────────────────────────────────────────────────────────

// Timer gives both streets the same green, whatever the traffic.
type Timer struct{ Green float64 }

// DefaultTimer is the best one for 2,000 cars, found on training traffic.
var DefaultTimer = Timer{Green: 12}

func (t Timer) wantsSwitch(s *Sim, node int) bool {
	return t.phase(node, float64(s.steps)*Step) != s.signals[node].phase
}

// phase follows the clock. Junctions start at different points in the cycle,
// so the whole city doesn't switch at once.
func (t Timer) phase(node int, seconds float64) int {
	return int(t.turns(node, seconds)) % phases
}

// left is how many seconds the phase still has.
func (t Timer) left(node int, seconds float64) float64 {
	_, part := math.Modf(t.turns(node, seconds))
	return (1 - part) * t.half()
}

func (t Timer) half() float64 { return t.Green + yellowTime + allRedTime }

func (t Timer) turns(node int, seconds float64) float64 {
	_, offset := math.Modf(float64(node) * math.Phi)
	return seconds/t.half() + offset*phases
}

// MaxPressure gives green to the street with the most cars at the junction,
// minus those already filling the streets they want to enter.
type MaxPressure struct {
	Margin float64 // how much more the other street needs before it gets green
}

func (m MaxPressure) wantsSwitch(s *Sim, node int) bool {
	now := s.signals[node].phase
	return s.pressure(node, 1-now) > s.pressure(node, now)+m.Margin
}

const pressureReach = 80.0 // metres from the junction, both ways

func (s *Sim) pressure(node, phase int) float64 {
	total := 0.0
	s.approaches(node, phase, func(lane int) {
		s.nearJunction(lane, func(c *car) {
			if next := s.nextConnector(c); next != none {
				total += 1 - s.fullness(s.city.Lanes[next].To)
			}
		})
	})
	return total
}

// nearJunction visits the cars at the end of a lane, the first one first.
func (s *Sim) nearJunction(lane int, visit func(*car)) {
	length := s.city.Lanes[lane].Path.Len()
	for _, c := range s.onLane[lane] {
		if length-c.s > pressureReach {
			break
		}
		visit(c)
	}
}

// fullness is the share of the start of a lane taken up by standing cars.
func (s *Sim) fullness(lane int) float64 {
	taken := 0.0
	for _, c := range s.onLane[lane] {
		if c.s < pressureReach && c.v < 2 {
			taken += c.length() + standGap
		}
	}
	return min(1, taken/min(pressureReach, s.city.Lanes[lane].Path.Len()))
}
