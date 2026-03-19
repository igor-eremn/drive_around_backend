package comms

import "sync"

const emptyAgentVal = 0 // change if your coordMap uses -1 for empty

type Simulation struct {
	mu       sync.RWMutex
	grid     Grid
	agents   []Agent
	coordMap CoordMap
	tick     uint64
	paused   bool
	initial  initialSnapshot
}

type initialSnapshot struct {
	grid   Grid
	agents []Agent
}

func NewSimulation(grid Grid, agents []Agent) *Simulation {
	gridCopy := cloneGrid(grid)
	agentsCopy := cloneAgents(agents)

	return &Simulation{
		grid:     gridCopy,
		agents:   agentsCopy,
		coordMap: BuildCoordMap(gridCopy, agentsCopy),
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

	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

func (s *Simulation) Step() (uint64, []Agent, CoordMap) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.paused {
		return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
	}

	s.coordMap = BuildCoordMap(s.grid, s.agents)

	for i := range s.agents {
		s.stepAgent(i)
	}

	s.tick++
	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

func (s *Simulation) stepAgent(index int) {
	a := s.agents[index]

	if !s.inBounds(a.X, a.Y) {
		return
	}

	tile := s.grid.Tiles[a.Y][a.X]
	if tile.Type != TileRoad {
		return
	}

	nx, ny, ok := s.nextByTileDirection(a.X, a.Y, tile.Dir)
	if !ok {
		return
	}

	// update occupancy
	s.coordMap.Agent[a.Y][a.X] = emptyAgentVal
	s.coordMap.Agent[ny][nx] = index + 1

	a.X, a.Y = nx, ny
	s.agents[index] = a
}

func (s *Simulation) nextByTileDirection(x, y int, dir RoadDir) (int, int, bool) {

	// helper to test candidate
	try := func(nx, ny int) (int, int, bool) {
		if !s.inBounds(nx, ny) {
			return 0, 0, false
		}
		if s.grid.Tiles[ny][nx].Type != TileRoad {
			return 0, 0, false
		}
		if s.coordMap.Agent[ny][nx] != emptyAgentVal {
			return 0, 0, false
		}
		return nx, ny, true
	}

	switch dir {

	case RoadN:
		return try(x, y-1)

	case RoadS:
		return try(x, y+1)

	case RoadE:
		return try(x+1, y)

	case RoadW:
		return try(x-1, y)

	// diagonals = corner tiles
	// try one axis then the other
	// whichever is road wins

	case RoadNE:
		if nx, ny, ok := try(x+1, y); ok {
			return nx, ny, true
		}
		return try(x, y-1)

	case RoadNW:
		// y-1 must come first: x-1 would cross into the adjacent outer lane
		if nx, ny, ok := try(x, y-1); ok {
			return nx, ny, true
		}
		return try(x-1, y)

	case RoadSE:
		// y+1 must come first: x+1 would cross into the adjacent outer lane
		if nx, ny, ok := try(x, y+1); ok {
			return nx, ny, true
		}
		return try(x+1, y)

	case RoadSW:
		if nx, ny, ok := try(x-1, y); ok {
			return nx, ny, true
		}
		return try(x, y+1)
	}

	return 0, 0, false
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
