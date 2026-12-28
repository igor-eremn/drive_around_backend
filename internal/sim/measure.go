package sim

// Result sums up a stretch of traffic. Waiting means standing still while
// driving, so a parked car doesn't wait.
type Result struct {
	Trips   int     // finished
	AvgWait float64 // seconds per trip
	MaxWait float64 // seconds on the worst trip
	Stuck   int     // cars that haven't moved for two minutes
}

type tally struct {
	trips         int
	waited, worst float64
}

func (t *tally) add(waited float64) {
	t.trips++
	t.waited += waited
	t.worst = max(t.worst, waited)
}

// Measure lets the traffic settle, then runs it for a while and sums it up.
func (s *Sim) Measure(settleMinutes, minutes int) Result {
	s.Advance(steps(settleMinutes * 60))
	s.mu.Lock()
	s.tally = tally{}
	s.mu.Unlock()
	s.Advance(steps(minutes * 60))

	s.mu.RLock()
	defer s.mu.RUnlock()
	r := Result{Trips: s.tally.trips}
	// Trips still going count too: a jammed city must not hide its stuck cars.
	all := s.tally
	for _, c := range s.cars {
		if c.state == Driving {
			all.add(c.waited)
			if c.held > 120 {
				r.Stuck++
			}
		}
	}
	r.AvgWait, r.MaxWait = all.waited/float64(max(1, all.trips)), all.worst
	return r
}
