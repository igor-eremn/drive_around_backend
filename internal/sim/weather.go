package sim

import "math"

// Rain makes tyres grip less, so drivers go slower, brake earlier and keep more
// distance. The roads get wet, and dry again, within half a minute.

const (
	soakTime = 30.0 // seconds

	// On a road that is fully wet, compared with a dry one:
	wetGrip    = 0.5  // full braking, so the distance doubles (UK Highway Code, rule 227)
	wetPace    = 0.88 // speed; heavy rain takes 6 to 17% (US Federal Highway Administration)
	wetBraking = 0.7  // how hard drivers plan to brake
	wetHeadway = 1.45 // time kept to the car ahead
	wetStart   = 0.85 // pulling away
)

// SetRain starts or ends the rain.
func (s *Sim) SetRain(on bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rain = on
}

func (s *Sim) Rain() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.rain
}

// soak moves the roads toward wet or dry, one step at a time.
func (s *Sim) soak() {
	if s.rain {
		s.wet = min(1, s.wet+Step/soakTime)
	} else {
		s.wet = max(0, s.wet-Step/soakTime)
	}
}

// inWet is what becomes of a dry-road value, given its share on a wet one.
func (s *Sim) inWet(dry, share float64) float64 { return dry * (1 - s.wet*(1-share)) }

// pace is the share of the speed limit a driver aims for in this weather.
func (s *Sim) pace(c *car) float64 { return s.inWet(c.pace, wetPace) }

func (s *Sim) accel(c *car) float64 { return s.inWet(kinds[c.kind].accel, wetStart) }

// stopping is the distance a car needs if it brakes this hard on a dry road.
func (s *Sim) stopping(v, brake float64) float64 { return v * v / (2 * s.inWet(brake, wetBraking)) }

// follow is the acceleration that keeps a safe gap to something ahead.
func (s *Sim) follow(c *car, wanted, gap, aheadSpeed, stand float64) float64 {
	a := s.accel(c)
	keep := stand + max(0, c.v*s.inWet(headway, wetHeadway)+c.v*(c.v-aheadSpeed)/(2*math.Sqrt(a*s.inWet(comfortable, wetBraking))))
	pull := keep / max(gap, 0.1)
	return a * (1 - fourth(c.v/wanted) - pull*pull)
}
