package sim

import (
	"math"
)

// Rush hour: everyone who works downtown drives there at the same time and
// leaves the car in a garage. Once they are at work, they all drive home.

const (
	downtown    = 450.0 // metres around the centre
	everyNth    = 4     // curb place downtown is the way into a garage
	leaveWithin = 300.0 // seconds in which everyone sets off
	almostAll   = 0.95  // of the commuters have to arrive before they turn around
	untilNext   = 1e6   // seconds: they stay until the next rush
)

// rush is the direction of the rush hour.
type rush uint8

const (
	noRush rush = iota
	toWork
	goHome
)

// commutes reports whether a car takes someone to work. The others keep
// driving about all day.
func (c *car) commutes() bool {
	switch c.kind {
	case Sedan, SUV, Hatchback, Pickup, Sports, Motorbike:
		return true
	}
	return false
}

// addGarages marks some curb places downtown as ways into a garage, and lists
// all places farther out, where commuters live.
func (s *Sim) addGarages() {
	s.garages = make([]bool, len(s.city.Spots))
	downtowns := 0
	for _, spot := range s.parking {
		pos, _ := s.city.SpotPose(s.city.Spots[spot])
		if math.Hypot(pos.X, pos.Y) > downtown {
			s.homes = append(s.homes, spot)
			continue
		}
		if downtowns%everyNth == 0 {
			s.garages[spot] = true
			s.doors = append(s.doors, spot)
		}
		downtowns++
	}
}

// SetRush starts the rush hour with the way to work, or ends it.
func (s *Sim) SetRush(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case on && s.rush == noRush:
		s.startRush(toWork)
	case !on && s.rush != noRush:
		s.startRush(noRush)
	}
}

// Rush reports whether it is rush hour.
func (s *Sim) Rush() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rush != noRush
}

func (s *Sim) startRush(to rush) {
	s.rush, s.rushed, s.rushTook = to, s.steps, 0
	for _, c := range s.cars {
		if !c.commutes() {
			continue
		}
		c.arrived = false
		if c.state == Parked {
			c.dwell = c.random.float() * leaveWithin
		} else if here := s.committed(c); !c.siren && len(c.route) > len(here) && s.replan(c, here[len(here)-1]) {
			c.route = append(here, c.route[1:]...)
		}
	}
}

// tendRush turns the traffic around once almost everyone has arrived. It runs
// once a second.
func (s *Sim) tendRush() {
	if s.rush == noRush {
		return
	}
	if there, all := s.commuters(); float64(there) >= almostAll*float64(all) {
		took := s.steps - s.rushed
		s.startRush(toWork + goHome - s.rush)
		s.rushTook = took
	}
}

// RushView is how far a rush hour is.
type RushView struct {
	To    string `json:"to"`    // work or home
	There int    `json:"there"` // commuters who have arrived
	All   int    `json:"all"`
	Took  int    `json:"took"` // seconds the way before this one took, or 0
}

func (s *Sim) rushView() *RushView {
	if s.rush == noRush {
		return nil
	}
	v := RushView{To: "work", Took: int(float64(s.rushTook) * Step)}
	if s.rush == goHome {
		v.To = "home"
	}
	v.There, v.All = s.commuters()
	return &v
}

// commuters counts those who have arrived in this rush, and all of them.
func (s *Sim) commuters() (there, all int) {
	for _, c := range s.cars {
		if c.commutes() {
			all++
			if c.arrived {
				there++
			}
		}
	}
	return there, all
}
