package comms

import (
	"math/rand"
	"sync"
)

const emptyAgentVal = 0 // change if your coordMap uses -1 for empty

// Cap on cars inside one intersection box. The 2x2 ring can only deadlock
// when all four tiles are occupied by circulating cars, so three is safe.
const maxAgentsInBox = 3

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

	for _, c := range candidateCells(a.X, a.Y, tile.Dir) {
		if !s.inBounds(c.X, c.Y) {
			continue
		}
		target := s.grid.Tiles[c.Y][c.X]

		if target.Type == TileIntersection {
			s.tryEnterIntersection(index, c, tile.Dir)
			return
		}
		if target.Type == TileRoad && s.coordMap.Agent[c.Y][c.X] == emptyAgentVal {
			s.moveTo(index, c.X, c.Y)
			return
		}
	}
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

// candidateCells lists target cells for a tile direction, in priority order.
// Diagonals are corner tiles: try one axis, then the other. The order is
// chosen so cars never cross into the adjacent opposite lane.
func candidateCells(x, y int, dir RoadDir) []cell {
	switch dir {
	case RoadN:
		return []cell{{x, y - 1}}
	case RoadS:
		return []cell{{x, y + 1}}
	case RoadE:
		return []cell{{x + 1, y}}
	case RoadW:
		return []cell{{x - 1, y}}
	case RoadNE:
		return []cell{{x + 1, y}, {x, y - 1}}
	case RoadNW:
		return []cell{{x, y - 1}, {x - 1, y}}
	case RoadSE:
		return []cell{{x, y + 1}, {x + 1, y}}
	case RoadSW:
		return []cell{{x - 1, y}, {x, y + 1}}
	}
	return nil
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
