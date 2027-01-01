package sim

import (
	"testing"

	"backend/internal/city"
)

// In the rain everyone drives slower, and still nobody hits anyone.
func TestRainSlowsTrafficSafely(t *testing.T) {
	t.Parallel()
	average := func(rain bool) (speed float64, trips int) {
		s := New(city.Build(), 300, 1)
		s.SetRain(rain)
		cars := 0
		for range steps(12 * 60) {
			s.step()
			check(t, s)
			for _, c := range s.cars {
				if c.state == Driving && c.v > 5 {
					speed, cars = speed+c.v, cars+1
				}
			}
		}
		return speed / float64(cars), s.trips
	}
	dry, dryTrips := average(false)
	wet, wetTrips := average(true)
	t.Logf("rolling at %.1f and %.1f m/s, %d and %d trips", dry, wet, dryTrips, wetTrips)
	if wet > dry*0.95 || wet < dry*0.75 {
		t.Errorf("speed went from %.1f to %.1f m/s", dry, wet)
	}
}

// A downpour in full traffic, with crashes: the hardest moment for the gaps.
func TestSuddenRainIsSafe(t *testing.T) {
	t.Parallel()
	s := New(city.Build(), 2000, 3)
	s.SetCrashes(30)
	for m := range 14 {
		s.SetRain(m/2%2 == 1) // two dry minutes, two wet ones
		for range steps(60) {
			s.step()
			check(t, s)
		}
	}
}

// Stopping from 50 km/h takes at least twice the distance on a wet road.
func TestWetRoadDoublesBraking(t *testing.T) {
	distance := func(wet float64) (d float64) {
		s := &Sim{wet: wet}
		for v := 13.9; v > 0; v -= s.inWet(hardest, wetGrip) * Step {
			d += v * Step
		}
		return d
	}
	if dry, wet := distance(0), distance(1); wet < 1.9*dry {
		t.Errorf("braking takes %.1f m dry and %.1f m wet", dry, wet)
	}
}

// A queue that gets green empties slower. Real streets carry 10 to 30% fewer
// cars in heavy rain.
func TestRainTakesCapacity(t *testing.T) {
	t.Parallel()
	passed := func(rain bool) int {
		s := New(city.Build(), 2, 1)
		s.rain = rain
		s.soak()
		if rain {
			s.wet = 1
		}
		// One long queue on the longest lane, with free road ahead: count who gets past its middle.
		lane, longest := 0, 0.0
		for i := range s.city.Lanes {
			if l := s.city.Lanes[i].Path.Len(); s.city.Lanes[i].Link >= 0 && l > longest {
				lane, longest = i, l
			}
		}
		cars := []*car{}
		for i := 0; float64(i)*6.5 < longest/2; i++ {
			cars = append(cars, &car{kind: Sedan, pace: 1, lane: lane, s: longest/2 - float64(i)*6.5})
		}
		count := 0
		for range steps(60) {
			for i, c := range cars {
				c.acc = s.accel(c) * (1 - fourth(c.v/(s.city.Lanes[lane].Speed*s.pace(c))))
				if i > 0 {
					c.acc = min(c.acc, s.follow(c, s.city.Lanes[lane].Speed*s.pace(c), cars[i-1].tail()-c.s, cars[i-1].v, standGap))
				}
			}
			for _, c := range cars {
				c.v = max(0, c.v+c.acc*Step)
				before := c.s
				c.s += c.v * Step
				if before < longest/2+1 && c.s >= longest/2+1 {
					count++
				}
			}
		}
		t.Logf("rain %v: %d of %d cars in a minute", rain, count, len(cars))
		return count
	}
	dry, wet := passed(false), passed(true)
	if loss := 1 - float64(wet)/float64(dry); loss < 0.10 || loss > 0.30 {
		t.Errorf("capacity falls by %.0f%%", loss*100)
	}
}
