package comms

import (
	"math/rand"
	"sync"
	"time"
)

type Simulation struct {
	mu       sync.RWMutex
	grid     Grid
	agents   []Agent
	coordMap CoordMap
	tick     uint64
	paused   bool
	initial  initialSnapshot
	rng      *rand.Rand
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
		rng: rand.New(rand.NewSource(time.Now().UnixNano())),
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

// Step advances all agents by one simulation tick.
func (s *Simulation) Step() (uint64, []Agent, CoordMap) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.paused {
		return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
	}

	for i := range s.agents {
		s.stepAgent(i)
	}
	s.coordMap = BuildCoordMap(s.grid, s.agents)
	s.tick++

	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

func (s *Simulation) stepAgent(index int) {
	agent := s.agents[index]
	forward := agent.Dir
	left := turnLeft(forward)
	right := turnRight(forward)

	fx, fy := nextCoord(agent.X, agent.Y, forward)
	lx, ly := nextCoord(agent.X, agent.Y, left)
	rx, ry := nextCoord(agent.X, agent.Y, right)

	type candidate struct {
		x   int
		y   int
		dir Direction
	}
	options := make([]candidate, 0, 3)
	if s.canMoveTo(fx, fy) {
		options = append(options, candidate{x: fx, y: fy, dir: forward})
	}
	if s.canMoveTo(lx, ly) {
		options = append(options, candidate{x: lx, y: ly, dir: left})
	}
	if s.canMoveTo(rx, ry) {
		options = append(options, candidate{x: rx, y: ry, dir: right})
	}

	if len(options) > 0 {
		choice := options[s.rng.Intn(len(options))]
		agent.X, agent.Y = choice.x, choice.y
		agent.Dir = choice.dir
	}

	s.agents[index] = agent
}

func (s *Simulation) canMoveTo(x int, y int) bool {
	if x < 0 || y < 0 || x >= s.grid.Width || y >= s.grid.Height {
		return false
	}
	return s.coordMap.Road[y][x] == 1
}

func nextCoord(x int, y int, dir Direction) (int, int) {
	switch dir {
	case DirUp:
		return x, y - 1
	case DirRight:
		return x + 1, y
	case DirDown:
		return x, y + 1
	case DirLeft:
		return x - 1, y
	default:
		return x, y
	}
}

func turnLeft(dir Direction) Direction {
	switch dir {
	case DirUp:
		return DirLeft
	case DirRight:
		return DirUp
	case DirDown:
		return DirRight
	case DirLeft:
		return DirDown
	default:
		return DirUp
	}
}

func turnRight(dir Direction) Direction {
	switch dir {
	case DirUp:
		return DirRight
	case DirRight:
		return DirDown
	case DirDown:
		return DirLeft
	case DirLeft:
		return DirUp
	default:
		return DirUp
	}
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
