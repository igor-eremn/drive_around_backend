package sim

import (
	"math"
	"slices"
	"strings"

	"backend/internal/learn"
)

// Why is what a light's decision rests on.
type Why string

const (
	WhyNew     Why = "new"     // a green lasts at least minGreen
	WhySiren   Why = "siren"   // an ambulance or police car is coming
	WhyLimit   Why = "limit"   // after maxGreen, someone who waits gets a turn
	WhyClock   Why = "clock"   // the timer
	WhyNear    Why = "near"    // only one street has cars near
	WhySoon    Why = "soon"    // nobody is near, and a car arrives soon on one street only
	WhyNetwork Why = "network" // the network expects this choice to cost less
)

// Decision is what a green light wants to do now, and why.
type Decision struct {
	Switch bool `json:"switch"`
	Why    Why  `json:"why"`

	Costs [learn.Choices]float64 `json:"costs"` // of keeping and of switching, if the network decides; about 1 per standing car and second
	Left  float64                `json:"left"`  // seconds until the timer switches, if it decides
}

// explain asks the same questions as stepSignals and the controllers do.
func (s *Sim) explain(node int) Decision {
	sig := &s.signals[node]
	switch {
	case sig.since < minGreen-Step/2:
		return Decision{Why: WhyNew}
	case s.sirenPhase(node) != none:
		return Decision{Switch: s.sirenPhase(node) != sig.phase, Why: WhySiren}
	case sig.since > maxGreen-Step/2 && s.someoneWaits(node, 1-sig.phase):
		return Decision{Switch: true, Why: WhyLimit}
	}
	var d Decision
	switch control := s.control.(type) { // a Student must not be asked twice: it records its choices
	case Timer:
		d.Switch = control.wantsSwitch(s, node)
		d.Why, d.Left = WhyClock, control.left(node, float64(s.steps)*Step)
	case Learned:
		d.Switch = control.wantsSwitch(s, node)
		if _, sure := s.obvious(node); !sure {
			seen := s.look(node)
			costs := control.Net.Costs(&seen)
			d.Why = WhyNetwork
			for choice, cost := range costs {
				d.Costs[choice] = math.Round(cost/costScale*10) / 10
			}
		} else if s.anyone(node, 0, near) || s.anyone(node, 1, near) {
			d.Why = WhyNear
		} else {
			d.Why = WhySoon
		}
	}
	return d
}

// Crowd is what a light sees on the streets that get green together.
type Crowd struct {
	Street   string  `json:"street"`
	Near     int     `json:"near"` // cars within 80 m
	Standing int     `json:"standing"`
	Longest  float64 `json:"longest"` // seconds the longest has stood here
	Ahead    int     `json:"ahead"`   // percent of the room behind the junction that is taken
}

func (s *Sim) crowd(node, phase int) Crowd {
	var out Crowd
	var names []string
	full := 0.0
	for _, link := range s.streets(node, phase) {
		if link == none {
			continue
		}
		if name := s.city.Roads[s.city.Links[link].Road].Name; !slices.Contains(names, name) {
			names = append(names, name)
		}
		for _, lane := range s.city.Links[link].Lanes {
			s.nearJunction(lane, func(c *car) {
				out.Near++
				if c.held > 0 {
					out.Standing++
				}
				out.Longest = max(out.Longest, c.held)
				if next := s.nextConnector(c); next != none {
					full += s.fullness(s.city.Lanes[next].To)
				}
			})
		}
	}
	out.Street = strings.Join(names, " and ")
	out.Longest = math.Round(out.Longest)
	out.Ahead = int(math.Round(100 * full / float64(max(1, out.Near))))
	return out
}

// Junction describes one traffic light.
type Junction struct {
	ID     int           `json:"id"`
	Phase  int           `json:"phase"` // the crowd whose turn it is
	Green  bool          `json:"green"` // or it is just changing to the other one
	Since  float64       `json:"since"` // seconds
	Crowds [phases]Crowd `json:"crowds"`

	Decision Decision `json:"decision"` // the last one, while the light changes
}

func (s *Sim) Junction(node int) (Junction, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if node < 0 || node >= len(s.signals) || !s.city.Nodes[node].Signal {
		return Junction{}, false
	}
	sig := &s.signals[node]
	j := Junction{ID: node, Phase: sig.phase, Green: sig.light == Green, Since: math.Floor(sig.since + Step/2), Decision: sig.last}
	if j.Green {
		j.Decision = s.explain(node)
	}
	for phase := range phases {
		j.Crowds[phase] = s.crowd(node, phase)
	}
	return j, true
}
