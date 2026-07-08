package comms

import (
	"math/rand"
	"sync"
)

const emptyAgentVal = 0 // change if your coordMap uses -1 for empty

// Cap on cars inside one intersection box. The 2x2 ring can only deadlock
// when all four tiles are occupied by circulating cars, so three is safe.
const maxAgentsInBox = 3

// Chance per tick that a car on a straight lane drifts into an adjacent
// same-direction lane even when not blocked (keeps multi-lane roads alive).
const laneChangeChance = 0.04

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

func (s *Simulation) Step() (uint64, []Agent, CoordMap, []LightState) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.paused {
		return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap), s.lightsLocked()
	}

	s.coordMap = BuildCoordMap(s.grid, s.agents)

	for i := range s.agents {
		s.stepAgent(i)
	}

	s.tick++
	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap), s.lightsLocked()
}

func (s *Simulation) stepAgent(index int) {
	a := s.agents[index]

	if !s.inBounds(a.X, a.Y) {
		return
	}

	// Mid-intersection: follow the planned route, queueing if blocked.
	if len(a.Route) > 0 {
		next := a.Route[0]
		if !s.cellFree(next.X, next.Y) {
			return
		}
		s.moveTo(index, next.X, next.Y)
		s.agents[index].Route = a.Route[1:]
		return
	}

	tile := s.grid.Tiles[a.Y][a.X]
	if tile.Type != TileRoad {
		return
	}

	switch tile.Dir {
	case RoadN, RoadS, RoadE, RoadW:
		s.stepStraight(index, a, tile.Dir)
	case RoadNE, RoadNW, RoadSE, RoadSW:
		s.stepCorner(index, a, tile.Dir)
	}
}

func (s *Simulation) stepStraight(index int, a Agent, dir RoadDir) {
	dx, dy := dirDelta(dir)
	fx, fy := a.X+dx, a.Y+dy

	// Occasional voluntary lane change (also advances one tile forward).
	if s.rng.Float64() < laneChangeChance && s.tryLaneChange(index, a, dir, dx, dy) {
		return
	}

	if !s.inBounds(fx, fy) {
		return
	}
	target := s.grid.Tiles[fy][fx]

	if target.Type == TileIntersection {
		s.tryEnterIntersection(index, cell{fx, fy}, dir)
		return
	}
	if target.Type != TileRoad {
		return
	}
	if s.coordMap.Agent[fy][fx] == emptyAgentVal {
		s.moveTo(index, fx, fy)
		return
	}
	// Blocked: overtake into an adjacent same-direction lane.
	s.tryLaneChange(index, a, dir, dx, dy)
}

// tryLaneChange moves diagonally forward into a neighbouring lane that runs
// the same direction (never across a divider — the target must share the
// exact lane direction).
func (s *Simulation) tryLaneChange(index int, a Agent, dir RoadDir, dx, dy int) bool {
	px, py := dy, dx // perpendicular to the travel direction
	sides := [2]int{1, -1}
	if s.rng.Intn(2) == 0 {
		sides = [2]int{-1, 1}
	}
	for _, side := range sides {
		tx, ty := a.X+dx+px*side, a.Y+dy+py*side
		if !s.inBounds(tx, ty) {
			continue
		}
		t := s.grid.Tiles[ty][tx]
		if t.Type != TileRoad || t.Dir != dir {
			continue
		}
		if s.coordMap.Agent[ty][tx] != emptyAgentVal {
			continue
		}
		s.moveTo(index, tx, ty)
		return true
	}
	return false
}

// stepCorner resolves diagonal corner tiles. The two exits are the diagonal's
// components; the preferred one is the *turn* relative to how the car entered
// (arriving heading W on a SW tile means exit S). Targets must be lanes that
// run exactly the way we'd move, which structurally prevents ever crossing
// into an opposite-direction lane.
func (s *Simulation) stepCorner(index int, a Agent, dir RoadDir) {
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
		if t.Type != TileRoad || t.Dir != d {
			continue
		}
		if s.coordMap.Agent[ny][nx] != emptyAgentVal {
			continue
		}
		s.moveTo(index, nx, ny)
		return
	}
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
// is green for its approach, the box has room, and the entry tile is free.
func (s *Simulation) tryEnterIntersection(index int, entry cell, heading RoadDir) {
	interIdx, ok := s.interIndex[entry]
	if !ok {
		return
	}
	it := s.intersections[interIdx]

	if !lightAllowsEntry(it, heading, s.tick) {
		return
	}
	if s.boxOccupancy(it) >= maxAgentsInBox {
		return
	}

	route, ok := planRoute(it, heading, s.rng)
	if !ok {
		return
	}
	first := route[0]
	if !s.cellFree(first.X, first.Y) {
		return
	}

	s.moveTo(index, first.X, first.Y)
	s.agents[index].Route = route[1:]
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
