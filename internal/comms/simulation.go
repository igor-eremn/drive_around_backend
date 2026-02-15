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
	rng      *rand.Rand
}

func NewSimulation(grid Grid, agents []Agent) *Simulation {
	gridCopy := cloneGrid(grid)
	agentsCopy := cloneAgents(agents)

	return &Simulation{
		grid:     gridCopy,
		agents:   agentsCopy,
		coordMap: BuildCoordMap(gridCopy, agentsCopy),
		rng:      rand.New(rand.NewSource(time.Now().UnixNano())),
	}
}

func (s *Simulation) Snapshot() (Grid, []Agent, CoordMap) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	return cloneGrid(s.grid), cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

// Step advances all agents by one simulation tick.
func (s *Simulation) Step() (uint64, []Agent, CoordMap) {
	s.mu.Lock()
	defer s.mu.Unlock()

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

	forwardOK := s.canMoveTo(fx, fy)
	leftOK := s.canMoveTo(lx, ly)
	rightOK := s.canMoveTo(rx, ry)

	switch {
	case forwardOK:
		agent.X, agent.Y = fx, fy
		agent.Dir = forward
	case leftOK && rightOK:
		if s.rng.Intn(2) == 0 {
			agent.X, agent.Y = lx, ly
			agent.Dir = left
		} else {
			agent.X, agent.Y = rx, ry
			agent.Dir = right
		}
	case leftOK:
		agent.X, agent.Y = lx, ly
		agent.Dir = left
	case rightOK:
		agent.X, agent.Y = rx, ry
		agent.Dir = right
	default:
		// No forward/left/right road available: stay in place.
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
