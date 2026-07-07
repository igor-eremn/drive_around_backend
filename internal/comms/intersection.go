package comms

import "math/rand"

// An intersection is a 2x2 box of tiles where two 2-lane roads cross.
//
// Lane convention (matches the map builder):
//   - horizontal road pair: row y0 = W lane, row y0+1 = E lane
//   - vertical road pair:   col x0 = S lane, col x0+1 = N lane
//
// Traffic inside the box circulates counter-clockwise over the ring
// SW -> SE -> NE -> NW -> SW, which makes right turns immediate and left
// turns cross the box, exactly like real right-hand traffic.
type Intersection struct {
	ID int
	X  int // box origin (top-left tile)
	Y  int
	// Arms that actually have a road attached (N/S/E/W). 4-way = all four,
	// T = three, plain corner = two.
	Arms map[RoadDir]bool
}

// Lighted reports whether this intersection runs a traffic light.
// Corners (2 arms) are just forced turns and need none.
func (it Intersection) Lighted() bool {
	return len(it.Arms) >= 3
}

type cell struct {
	X int
	Y int
}

// LightState is the wire format for one traffic light.
type LightState struct {
	ID    int       `json:"id"`
	X     int       `json:"x"`
	Y     int       `json:"y"`
	Green string    `json:"green"` // "EW" | "NS" | "none"
	Arms  []RoadDir `json:"arms"`
}

// Light timing, in simulation ticks.
const (
	lightGreenTicks = 14
	lightClearTicks = 3 // all-red clearance between phases
	lightCycleTicks = 2 * (lightGreenTicks + lightClearTicks)
)

// lightPhase returns which axis has green at the given tick.
// Phases are staggered per intersection so the city doesn't blink in sync.
func lightPhase(it Intersection, tick uint64) string {
	if !it.Lighted() {
		return "none"
	}
	local := (tick + uint64(it.ID*7)) % lightCycleTicks
	switch {
	case local < lightGreenTicks:
		return "EW"
	case local < lightGreenTicks+lightClearTicks:
		return "none"
	case local < 2*lightGreenTicks+lightClearTicks:
		return "NS"
	default:
		return "none"
	}
}

// lightAllowsEntry reports whether a car approaching while heading `dir`
// may enter the box at the given tick.
func lightAllowsEntry(it Intersection, dir RoadDir, tick uint64) bool {
	if !it.Lighted() {
		return true
	}
	phase := lightPhase(it, tick)
	switch dir {
	case RoadE, RoadW:
		return phase == "EW"
	case RoadN, RoadS:
		return phase == "NS"
	}
	return false
}

// Ring cells in counter-clockwise circulation order: SW, SE, NE, NW.
func (it Intersection) ring() [4]cell {
	return [4]cell{
		{it.X, it.Y + 1},     // SW
		{it.X + 1, it.Y + 1}, // SE
		{it.X + 1, it.Y},     // NE
		{it.X, it.Y},         // NW
	}
}

// Ring index a car occupies first, per approach heading.
func entryRingIndex(dir RoadDir) (int, bool) {
	switch dir {
	case RoadE:
		return 0, true // enters at SW
	case RoadN:
		return 1, true // enters at SE
	case RoadW:
		return 2, true // enters at NE
	case RoadS:
		return 3, true // enters at NW
	}
	return 0, false
}

// Ring index from which a car leaves toward the given exit arm, plus the
// first regular road cell after the box.
func exitRingIndex(it Intersection, arm RoadDir) (int, cell, bool) {
	switch arm {
	case RoadS:
		return 0, cell{it.X, it.Y + 2}, true // leave from SW southward
	case RoadE:
		return 1, cell{it.X + 2, it.Y + 1}, true // leave from SE eastward
	case RoadN:
		return 2, cell{it.X + 1, it.Y - 1}, true // leave from NE northward
	case RoadW:
		return 3, cell{it.X - 1, it.Y}, true // leave from NW westward
	}
	return 0, cell{}, false
}

func oppositeDir(dir RoadDir) RoadDir {
	switch dir {
	case RoadN:
		return RoadS
	case RoadS:
		return RoadN
	case RoadE:
		return RoadW
	case RoadW:
		return RoadE
	}
	return RoadNone
}

// planRoute picks a random legal exit arm for a car entering while heading
// `dir` and returns the full cell sequence: box tiles in circulation order,
// ending with the first road cell past the box.
func planRoute(it Intersection, dir RoadDir, rng *rand.Rand) ([]cell, bool) {
	entryIdx, ok := entryRingIndex(dir)
	if !ok {
		return nil, false
	}

	// Candidate exits in a stable order (map iteration is randomized in Go),
	// excluding the arm the car came from — no U-turns.
	originArm := oppositeDir(dir)
	ordered := make([]RoadDir, 0, 3)
	for _, arm := range []RoadDir{RoadN, RoadE, RoadS, RoadW} {
		if it.Arms[arm] && arm != originArm {
			ordered = append(ordered, arm)
		}
	}
	if len(ordered) == 0 {
		return nil, false
	}
	exit := ordered[rng.Intn(len(ordered))]

	exitIdx, exitCell, ok := exitRingIndex(it, exit)
	if !ok {
		return nil, false
	}

	ring := it.ring()
	route := []cell{ring[entryIdx]}
	for idx := entryIdx; idx != exitIdx; {
		idx = (idx + 1) % 4
		route = append(route, ring[idx])
	}
	route = append(route, exitCell)
	return route, true
}
