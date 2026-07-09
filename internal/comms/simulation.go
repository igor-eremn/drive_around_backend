package comms

import (
	"math/rand"
	"sync"
)

const emptyAgentVal = 0 // change if your coordMap uses -1 for empty

// Cap on cars inside one intersection box. The 2x2 ring can only deadlock
// when all four tiles are occupied by circulating cars, so three is safe.
const maxAgentsInBox = 3

// Chance that a car on a ramp-fork tile actually takes the ramp.
const rampTakeChance = 0.35

// Chance per tick that an unobstructed car merges back toward the right
// lane (keep-right discipline; overtaking happens on the left when blocked).
const keepRightChance = 0.15

type Simulation struct {
	mu            sync.RWMutex
	grid          Grid
	agents        []Agent
	intersections []Intersection
	interIndex    map[cell]int // box tile -> index into intersections
	buildings     []Building   // static; served to clients on request
	coordMap      CoordMap
	tick          uint64
	paused        bool
	rng           *rand.Rand
	initial       initialSnapshot
}

type initialSnapshot struct {
	grid   Grid
	agents []Agent
}

func NewSimulation(grid Grid, agents []Agent, intersections []Intersection, buildings []Building) *Simulation {
	gridCopy := cloneGrid(grid)
	agentsCopy := cloneAgents(agents)

	interIndex := make(map[cell]int, len(intersections)*4)
	for i, it := range intersections {
		for _, c := range it.ring() {
			interIndex[c] = i
		}
	}

	return &Simulation{
		grid:          gridCopy,
		agents:        agentsCopy,
		intersections: intersections,
		interIndex:    interIndex,
		buildings:     buildings,
		coordMap:      BuildCoordMap(gridCopy, agentsCopy),
		rng:           rand.New(rand.NewSource(1)),
		initial: initialSnapshot{
			grid:   cloneGrid(gridCopy),
			agents: cloneAgents(agentsCopy),
		},
	}
}

func (s *Simulation) Snapshot() (Grid, []Agent, CoordMap) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneGrid(s.grid), cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

// Buildings returns the static building list (never mutated after init).
func (s *Simulation) Buildings() []Building {
	return s.buildings
}

// LightsSnapshot returns the current state of every traffic light.
func (s *Simulation) LightsSnapshot() []LightState {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.lightsLocked()
}

func (s *Simulation) lightsLocked() []LightState {
	lights := make([]LightState, 0, len(s.intersections))
	for _, it := range s.intersections {
		if !it.Lighted() {
			continue
		}
		arms := make([]RoadDir, 0, 4)
		for _, arm := range []RoadDir{RoadN, RoadE, RoadS, RoadW} {
			if it.Arms[arm] {
				arms = append(arms, arm)
			}
		}
		lights = append(lights, LightState{
			ID:    it.ID,
			X:     it.X,
			Y:     it.Y,
			Green: lightPhase(it, s.tick),
			Arms:  arms,
		})
	}
	return lights
}

func (s *Simulation) IsPaused() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.paused
}

func (s *Simulation) Pause() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = true
}

func (s *Simulation) Resume() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.paused = false
}

func (s *Simulation) Restart() (uint64, []Agent, CoordMap) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.grid = cloneGrid(s.initial.grid)
	s.agents = cloneAgents(s.initial.agents)
	s.coordMap = BuildCoordMap(s.grid, s.agents)
	s.tick = 0
	s.paused = false
	s.rng = rand.New(rand.NewSource(1))

	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

func (s *Simulation) Step() (uint64, []Agent, []LightState) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.paused {
		return s.tick, cloneAgents(s.agents), s.lightsLocked()
	}

	// The occupancy map is maintained incrementally by moveTo — rebuilding
	// and cloning the full 200x200 grid every tick was pure GC pressure.
	for i := range s.agents {
		s.stepAgent(i)
	}

	s.tick++
	return s.tick, cloneAgents(s.agents), s.lightsLocked()
}

func (s *Simulation) stepAgent(index int) {
	if !s.stepAgentOnce(index) {
		return
	}
	// Fast cars take a second step per tick while on highway tiles.
	a := s.agents[index]
	if a.Speed >= 2 && len(a.Route) == 0 && s.inBounds(a.X, a.Y) && s.grid.Tiles[a.Y][a.X].Highway {
		s.stepAgentOnce(index)
	}
}

func (s *Simulation) stepAgentOnce(index int) bool {
	a := s.agents[index]

	if !s.inBounds(a.X, a.Y) {
		return false
	}

	// Mid-intersection: follow the planned route, queueing if blocked.
	if len(a.Route) > 0 {
		next := a.Route[0]
		if !s.cellFree(next.X, next.Y) {
			return false
		}
		s.moveTo(index, next.X, next.Y)
		s.agents[index].Route = a.Route[1:]
		return true
	}

	tile := s.grid.Tiles[a.Y][a.X]
	if tile.Type != TileRoad {
		return false
	}

	switch tile.Dir {
	case RoadN, RoadS, RoadE, RoadW:
		return s.stepStraight(index, a, tile)
	case RoadNE, RoadNW, RoadSE, RoadSW:
		return s.stepCorner(index, a, tile.Dir)
	}
	return false
}

func (s *Simulation) stepStraight(index int, a Agent, tile Tile) bool {
	dir := tile.Dir
	dx, dy := dirDelta(dir)
	fx, fy := a.X+dx, a.Y+dy

	// Ramp fork: some cars leave their lane toward the ramp direction
	// (highway exits and entries).
	if tile.Ramp != RoadNone && s.rng.Float64() < rampTakeChance {
		rdx, rdy := dirDelta(tile.Ramp)
		rx, ry := a.X+rdx, a.Y+rdy
		if s.inBounds(rx, ry) {
			t := s.grid.Tiles[ry][rx]
			if t.Type == TileRoad && dirMatches(t.Dir, tile.Ramp) && s.coordMap.Agent[ry][rx] == emptyAgentVal {
				s.moveTo(index, rx, ry)
				return true
			}
		}
	}

	if !s.inBounds(fx, fy) {
		return false
	}
	target := s.grid.Tiles[fy][fx]

	if target.Type == TileIntersection {
		return s.tryEnterIntersection(index, cell{fx, fy}, dir)
	}
	if target.Type != TileRoad {
		return false
	}

	if s.coordMap.Agent[fy][fx] == emptyAgentVal {
		// Keep-right discipline: unobstructed cars occasionally merge back
		// toward the right lane, freeing the left lane for overtaking.
		if s.rng.Float64() < keepRightChance {
			rx, ry := -dy, dx // driver's right
			if s.tryMerge(index, a, dir, a.X+dx+rx, a.Y+dy+ry) {
				return true
			}
		}
		s.moveTo(index, fx, fy)
		return true
	}

	// Blocked: overtake on the left first, then the right.
	lx, ly := dy, -dx // driver's left
	if s.tryMerge(index, a, dir, a.X+dx+lx, a.Y+dy+ly) {
		return true
	}
	return s.tryMerge(index, a, dir, a.X+dx-lx, a.Y+dy-ly)
}

// tryMerge moves diagonally forward into a neighbouring lane that runs the
// same direction (never across a divider — the target must share the exact
// lane direction).
func (s *Simulation) tryMerge(index int, a Agent, dir RoadDir, tx, ty int) bool {
	if !s.inBounds(tx, ty) {
		return false
	}
	t := s.grid.Tiles[ty][tx]
	if t.Type != TileRoad || t.Dir != dir {
		return false
	}
	if s.coordMap.Agent[ty][tx] != emptyAgentVal {
		return false
	}
	s.moveTo(index, tx, ty)
	return true
}

// stepCorner resolves diagonal corner tiles. The two exits are the diagonal's
// components; the preferred one is the *turn* relative to how the car entered
// (arriving heading W on a SW tile means exit S). Targets must be lanes that
// run exactly the way we'd move, which structurally prevents ever crossing
// into an opposite-direction lane.
func (s *Simulation) stepCorner(index int, a Agent, dir RoadDir) bool {
	compA, compB := diagonalComponents(dir)

	first, second := compA, compB
	if arrival, ok := arrivalDir(a.X-a.PrevX, a.Y-a.PrevY); ok && arrival == compA {
		first, second = compB, compA
	}

	for _, d := range [2]RoadDir{first, second} {
		dx, dy := dirDelta(d)
		nx, ny := a.X+dx, a.Y+dy
		if !s.inBounds(nx, ny) {
			continue
		}
		t := s.grid.Tiles[ny][nx]
		if t.Type != TileRoad || !dirMatches(t.Dir, d) {
			continue
		}
		if s.coordMap.Agent[ny][nx] != emptyAgentVal {
			continue
		}
		s.moveTo(index, nx, ny)
		return true
	}
	return false
}

// dirMatches reports whether a tile carries flow along cardinal d — either
// exactly (straight lane) or as one component of a corner tile. This is what
// lets corner tiles chain into diagonal ramp staircases.
func dirMatches(tileDir, d RoadDir) bool {
	if d == RoadNone {
		return false
	}
	if tileDir == d {
		return true
	}
	a, b := diagonalComponents(tileDir)
	return a == d || b == d
}

func dirDelta(dir RoadDir) (int, int) {
	switch dir {
	case RoadN:
		return 0, -1
	case RoadS:
		return 0, 1
	case RoadE:
		return 1, 0
	case RoadW:
		return -1, 0
	}
	return 0, 0
}

// diagonalComponents returns the two cardinal flows a corner tile carries,
// in the legacy priority order (used when the arrival direction is unknown).
func diagonalComponents(dir RoadDir) (RoadDir, RoadDir) {
	switch dir {
	case RoadNE:
		return RoadE, RoadN
	case RoadNW:
		return RoadN, RoadW
	case RoadSE:
		return RoadS, RoadE
	case RoadSW:
		return RoadW, RoadS
	}
	return RoadNone, RoadNone
}

func arrivalDir(dx, dy int) (RoadDir, bool) {
	switch {
	case dx == 1 && dy == 0:
		return RoadE, true
	case dx == -1 && dy == 0:
		return RoadW, true
	case dx == 0 && dy == 1:
		return RoadS, true
	case dx == 0 && dy == -1:
		return RoadN, true
	}
	return RoadNone, false
}

// tryEnterIntersection moves the agent onto the box entry tile if the light
// is green for its approach, the box has room, the entry tile is free, and —
// for left turns — there is a gap in oncoming traffic.
func (s *Simulation) tryEnterIntersection(index int, entry cell, heading RoadDir) bool {
	interIdx, ok := s.interIndex[entry]
	if !ok {
		return false
	}
	it := s.intersections[interIdx]

	if !lightAllowsEntry(it, heading, s.tick) {
		return false
	}
	if s.boxOccupancy(it) >= maxAgentsInBox {
		return false
	}

	route, ok := planRoute(it, heading, s.rng)
	if !ok {
		return false
	}
	// A left turn crosses the oncoming flow: 3 box cells + the exit cell.
	// Straight-through traffic has priority — the left-turner waits for a
	// gap (and may re-plan a different exit next tick).
	if len(route) == 4 && s.oncomingApproaching(it, heading) {
		return false
	}
	first := route[0]
	if !s.cellFree(first.X, first.Y) {
		return false
	}

	s.moveTo(index, first.X, first.Y)
	s.agents[index].Route = route[1:]
	return true
}

// oncomingApproaching reports whether a car is at or just before the
// opposite approach of the intersection (the traffic a left turn crosses).
func (s *Simulation) oncomingApproaching(it Intersection, heading RoadDir) bool {
	if !it.Arms[heading] {
		return false // no oncoming arm at all
	}
	oncoming := oppositeDir(heading)
	idx, ok := entryRingIndex(oncoming)
	if !ok {
		return false
	}
	entry := it.ring()[idx]
	dx, dy := dirDelta(oncoming)
	appX, appY := entry.X-dx, entry.Y-dy

	if s.inBounds(entry.X, entry.Y) && s.coordMap.Agent[entry.Y][entry.X] != emptyAgentVal {
		return true
	}
	if s.inBounds(appX, appY) && s.coordMap.Agent[appY][appX] != emptyAgentVal {
		return true
	}
	return false
}

func (s *Simulation) boxOccupancy(it Intersection) int {
	count := 0
	for _, c := range it.ring() {
		if s.inBounds(c.X, c.Y) && s.coordMap.Agent[c.Y][c.X] != emptyAgentVal {
			count++
		}
	}
	return count
}

// cellFree reports whether a cell is drivable (road or intersection) and
// unoccupied.
func (s *Simulation) cellFree(x, y int) bool {
	if !s.inBounds(x, y) {
		return false
	}
	t := s.grid.Tiles[y][x].Type
	if t != TileRoad && t != TileIntersection {
		return false
	}
	return s.coordMap.Agent[y][x] == emptyAgentVal
}

func (s *Simulation) moveTo(index int, x, y int) {
	a := s.agents[index]
	s.coordMap.Agent[a.Y][a.X] = emptyAgentVal
	s.coordMap.Agent[y][x] = index + 1
	a.PrevX, a.PrevY = a.X, a.Y
	a.X, a.Y = x, y
	s.agents[index] = a
}

func (s *Simulation) inBounds(x, y int) bool {
	return x >= 0 && y >= 0 && x < s.grid.Width && y < s.grid.Height
}

func cloneGrid(grid Grid) Grid {
	tiles := make([][]Tile, len(grid.Tiles))
	for y := range grid.Tiles {
		tiles[y] = make([]Tile, len(grid.Tiles[y]))
		copy(tiles[y], grid.Tiles[y])
	}
	return Grid{
		Width:  grid.Width,
		Height: grid.Height,
		Tiles:  tiles,
	}
}

func cloneAgents(agents []Agent) []Agent {
	out := make([]Agent, len(agents))
	copy(out, agents)
	return out
}

func cloneCoordMap(c CoordMap) CoordMap {
	road := make([][]uint8, len(c.Road))
	for y := range c.Road {
		road[y] = make([]uint8, len(c.Road[y]))
		copy(road[y], c.Road[y])
	}

	agent := make([][]int, len(c.Agent))
	for y := range c.Agent {
		agent[y] = make([]int, len(c.Agent[y]))
		copy(agent[y], c.Agent[y])
	}

	return CoordMap{
		Width:  c.Width,
		Height: c.Height,
		Road:   road,
		Agent:  agent,
	}
}
