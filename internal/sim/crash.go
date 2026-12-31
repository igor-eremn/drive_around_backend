package sim

import (
	"math"
	"slices"
)

// Now and then a driver doesn't look and hits the car in front. The wreck
// blocks its lane until an ambulance or a police car has been there. On its way
// that one gets green at every light.

const (
	clearing  = 40.0  // seconds from the moment help arrives
	wreckStay = 420.0 // seconds a wreck stays at most, if help can't get through
	helpReach = 25.0  // metres from the wreck
	helpWalks = 150.0 // metres the crew walks on a ramp, where nobody can let them pass
	sirenSees = 160.0 // metres before a light that it starts to clear the way
	sirenPace = 1.3   // times the driver's normal speed
	wreckSeen = 90.0  // metres ahead that drivers change lanes for a wreck
)

type crash struct {
	cars   []int // ids, the one in front first
	link   int
	at     float64 // position along the link
	since  int     // step
	helper int     // car id, or none while nobody is free
	there  int     // step at which help arrived, or 0
}

// CrashView is a crash as the browser shows it.
type CrashView struct {
	Car     int     `json:"car"` // the one in front
	Street  string  `json:"street"`
	X       float64 `json:"x"`
	Y       float64 `json:"y"`
	Z       float64 `json:"z"`
	Helper  int     `json:"helper"`  // car id, or -1 while nobody is free
	Arrived bool    `json:"arrived"` // help is there
	Seconds int     `json:"seconds"` // since the crash
}

// SetCrashes sets how many crashes happen per hour of city time.
func (s *Sim) SetCrashes(perHour int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.crashRate = perHour
}

func (s *Sim) Crashes() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.crashRate
}

// Crash lets a car run into the one in front, or break down if the road ahead
// of it is free. It reports whether that was possible where the car is now.
func (s *Sim) Crash(id int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return id >= 0 && id < len(s.cars) && s.crash(s.cars[id])
}

func (s *Sim) crash(c *car) bool {
	lane := &s.city.Lanes[c.lane]
	if c.state != Driving || c.crashed || c.siren || lane.Link < 0 || c.connector != none || c.leaving != none || s.closed[lane.Link] {
		return false
	}
	if _, parking := s.toSpot(c); parking || c.s < 20 || lane.Path.Len()-c.s < 25 {
		return false
	}
	w := crash{cars: []int{c.id}, link: lane.Link, at: c.s, since: s.steps, helper: none}
	if gap, _, hit := s.ahead(c); hit != nil && gap < 15 && hit.lane == c.lane && hit.connector == none && !hit.siren && !hit.crashed {
		w.cars, w.at = []int{hit.id, c.id}, hit.s
	}
	for _, id := range w.cars {
		hurt := s.cars[id]
		hurt.crashed, hurt.signalling, hurt.merging = true, 0, none
	}
	s.wrecks = append(s.wrecks, w)
	s.liveSeconds[w.link] += 120 // navigation hears of it at once
	return true
}

// tendCrashes runs once a second.
func (s *Sim) tendCrashes() {
	if s.crashRate > 0 && s.chance.float() < float64(s.crashRate)/3600 {
		for range 20 { // until one is somewhere a crash can happen
			if c := s.cars[s.chance.Uint64()%uint64(len(s.cars))]; c.v > 5 && c.kind != Bus && s.crash(c) {
				break
			}
		}
	}
	s.wrecks = slices.DeleteFunc(s.wrecks, func(w crash) bool {
		seconds := float64(s.steps-w.since) * Step
		if seconds < wreckStay && (w.there == 0 || float64(s.steps-w.there)*Step < clearing) {
			return false
		}
		for _, id := range w.cars {
			s.cars[id].crashed = false
		}
		if w.helper != none {
			s.dismiss(s.cars[w.helper])
		}
		return true
	})
	for i := range s.wrecks {
		w := &s.wrecks[i]
		if w.helper == none {
			w.helper = s.sendHelp(w)
			continue
		}
		if help := s.cars[w.helper]; w.there == 0 && s.beside(help, w) {
			w.there = s.steps
		}
	}
}

// sendHelp turns the nearest free ambulance or police car around, or returns none.
func (s *Sim) sendHelp(w *crash) int {
	best, least := none, math.Inf(1)
	var way []int
	for _, c := range s.cars {
		if (c.kind != Ambulance && c.kind != Police) || c.state != Driving || c.siren || c.crashed {
			continue
		}
		here := s.committed(c)
		for _, goal := range s.bothWays(w.link) { // from the other side of the street is fine
			path, ok := s.planner.Find(here[len(here)-1], goal, s.liveSeconds)
			if !ok {
				continue
			}
			total := 0.0
			for _, link := range path {
				total += s.liveSeconds[link]
			}
			if total < least {
				best, least = c.id, total
				way = append(slices.Clone(here), path[1:]...)
			}
		}
	}
	if best != none {
		c := s.cars[best]
		c.siren, c.route = true, way
	}
	return best
}

// dismiss sends a helper back to where it was going.
func (s *Sim) dismiss(c *car) {
	c.siren = false
	here := s.committed(c)
	last := here[len(here)-1]
	goal := s.city.Lanes[s.city.Spots[c.spot].Lane].Link
	if path, ok := s.planner.Find(last, goal, s.freeSeconds); ok && goal != last {
		c.route = append(here, path[1:]...)
		return
	}
	old := c.spot
	if s.planTrip(c, last) {
		s.taken[old] = false
		c.route = append(here, c.route[1:]...)
	}
}

// committed is the part of a car's route it can't change any more: the street
// it is on, and the next one once it may enter it.
func (s *Sim) committed(c *car) []int {
	if c.connector != none && s.city.Lanes[c.lane].Link >= 0 && len(c.route) > 1 {
		return slices.Clone(c.route[:2])
	}
	return slices.Clone(c.route[:1])
}

func (s *Sim) bothWays(link int) []int {
	var out []int
	for _, l := range s.city.Links {
		if l.Road == s.city.Links[link].Road {
			out = append(out, l.ID)
		}
	}
	return out
}

// toWreck is how far a helper still has to go on the street of the crash.
func (s *Sim) toWreck(c *car) (float64, bool) {
	lane := &s.city.Lanes[c.lane]
	if !c.siren || lane.Link < 0 || len(c.route) != 1 {
		return 0, false
	}
	for i := range s.wrecks {
		w := &s.wrecks[i]
		if w.helper != c.id {
			continue
		}
		if lane.Link != w.link {
			return s.city.Links[w.link].Length - w.at - c.s, true
		}
		return w.at - 14 - c.s, true
	}
	return 0, false
}

func (s *Sim) beside(c *car, w *crash) bool {
	left, ok := s.toWreck(c)
	reach := helpReach
	if link := s.city.Lanes[c.lane].Link; link == w.link && len(s.city.Links[link].Lanes) == 1 && !s.shared(link) {
		reach = helpWalks
	}
	return ok && left < reach && c.v < 1
}

// wreckAhead reports whether a crash blocks a lane a little ahead of a car.
func (s *Sim) wreckAhead(c *car, lane int) bool {
	if len(s.wrecks) == 0 {
		return false
	}
	for _, other := range s.onLane[lane] {
		if other.crashed && other != c && other.s > c.tail() && other.tail()-c.s < wreckSeen {
			return true
		}
	}
	return false
}

// sirenPhase is the phase a siren needs at a junction, or none.
func (s *Sim) sirenPhase(node int) int {
	for i := range s.wrecks {
		if s.wrecks[i].helper == none {
			continue
		}
		c := s.cars[s.wrecks[i].helper]
		lane := &s.city.Lanes[c.lane]
		if lane.Link < 0 || s.city.Links[lane.Link].To != node || len(c.route) < 2 || lane.Path.Len()-c.s > sirenSees {
			continue
		}
		// Any of its lanes will do: it may still have to change.
		for _, from := range s.city.Links[lane.Link].Lanes {
			for _, id := range s.city.Lanes[from].Connectors {
				if s.city.Lanes[s.city.Lanes[id].To].Link == c.route[1] {
					return s.city.Lanes[id].Phase
				}
			}
		}
	}
	return none
}

func (s *Sim) crashViews() []CrashView {
	out := make([]CrashView, len(s.wrecks))
	for i, w := range s.wrecks {
		front := s.cars[w.cars[0]]
		pos, _ := s.pose(front)
		out[i] = CrashView{
			Car: front.id, Street: s.streetName(front.lane), X: math.Round(pos.X), Y: math.Round(pos.Y), Z: math.Round(pos.Z),
			Helper: w.helper, Arrived: w.there > 0, Seconds: int(float64(s.steps-w.since) * Step),
		}
	}
	return out
}
