package sim

// Signal timing in seconds.
const (
	greenTime  = 18.0
	yellowTime = 3.0
	allRedTime = 1.5
	phases     = 2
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
	light Light // of the current phase; the other phase is always red
	timer float64
}

// newSignal starts lights at different points in the cycle, so the whole city
// doesn't switch at once.
func newSignal(node int) signal {
	return signal{phase: node % phases, light: Green, timer: float64(node*7%int(greenTime)) + 1}
}

func (s *signal) step(dt float64) {
	s.timer -= dt
	if s.timer > 0 {
		return
	}
	switch s.light {
	case Green:
		s.light, s.timer = Yellow, yellowTime
	case Yellow:
		s.light, s.timer = Red, allRedTime
	case Red:
		s.phase = (s.phase + 1) % phases
		s.light, s.timer = Green, greenTime
	}
}

func (s *signal) show(phase int) Light {
	if phase != s.phase {
		return Red
	}
	return s.light
}
