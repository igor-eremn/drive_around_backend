package sim

import (
	"math"
	"slices"

	"backend/internal/city"
)

const (
	lineCount = 6
	lineStops = 14
)

// busLines makes loops around the city. Each takes every few stops in order of
// their direction from the center, so a bus never doubles back.
func busLines(c *city.City, stops []int) [][]int {
	bearing := func(spot int) float64 {
		pos, _ := c.SpotPose(c.Spots[spot])
		return math.Atan2(pos.Y, pos.X)
	}
	slices.SortFunc(stops, func(a, b int) int {
		if bearing(a) < bearing(b) {
			return -1
		}
		return 1
	})
	lines := make([][]int, lineCount)
	for i := range lines {
		for k := range lineStops {
			lines[i] = append(lines[i], stops[(k*len(stops)/lineStops+i*len(stops)/(lineStops*lineCount))%len(stops)])
		}
		if i%2 == 1 {
			slices.Reverse(lines[i]) // half the lines run the other way
		}
	}
	return lines
}

// nextStop moves the bus on to the next free stop of its line, or returns none
// if all of them are taken.
func (s *Sim) nextStop(c *car) int {
	line := s.lines[c.line]
	for range line {
		c.stop = (c.stop + 1) % len(line)
		if !s.taken[line[c.stop]] {
			return line[c.stop]
		}
	}
	return none
}
