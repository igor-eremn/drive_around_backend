package comms

import (
	"math/rand"
	"sync"
)

const emptyAgentVal = 0 // change if your coordMap uses -1 for empty

// Cap on cars inside one intersection box. The 2x2 ring can only deadlock
// when all four tiles are occupied by circulating cars, so three is safe.
const maxAgentsInBox = 3

// How long a car dwells at a parking spot before picking its next trip, in
// ticks. At the default 2 Hz that's ~3-8s ("a couple of seconds"); it scales
// with tick rate like everything else in the simulation.
const (
	parkDwellMin  = 6
	parkDwellSpan = 10
)

// A driving car blocked this many consecutive ticks abandons its trip and
// replans to a different destination — the escape valve for pathological
// jams that occupancy rules alone can't untangle.
const replanAfterBlockedTicks = 40

// RouteUpdate is the wire format for a freshly planned trip, broadcast only
// when an agent starts a new trip (not every tick) so the frontend can draw
// its route line without per-tick bandwidth cost.
type RouteUpdate struct {
	ID    string `json:"id"`
	Cells []cell `json:"cells"`
}

type Simulation struct {
	mu            sync.RWMutex
	grid          Grid
	agents        []Agent
	intersections []Intersection
	interIndex    map[cell]int // box tile -> index into intersections
	buildings     []Building   // static; served to clients on request
	parkingSpots  []cell       // every parking spot cell; trip destinations are drawn from here
	// Spot -> agent id that is currently driving toward it. A spot can be
	// the destination of at most one car, and only if unoccupied — without
	// this, a car waiting to pull into an occupied spot blocks the road
	// tile that is the occupant's only way out: a permanent deadlock.
	reserved map[cell]string
	graph    *RoadGraph
	coordMap CoordMap
	tick     uint64
	paused   bool
	rng      *rand.Rand
	initial  initialSnapshot
}

type initialSnapshot struct {
	grid   Grid
	agents []Agent
}

func NewSimulation(grid Grid, agents []Agent, intersections []Intersection, buildings []Building, parkingSpots []cell) *Simulation {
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
		parkingSpots:  parkingSpots,
		reserved:      make(map[cell]string),
		graph:         BuildRoadGraph(gridCopy, intersections),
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

// RoutesSnapshot returns the current planned path for every driving agent —
// sent once to a newly connected client so it can render route lines for
// trips already in progress.
func (s *Simulation) RoutesSnapshot() []RouteUpdate {
	s.mu.RLock()
	defer s.mu.RUnlock()

	updates := make([]RouteUpdate, 0, len(s.agents))
	for _, a := range s.agents {
		if a.State != AgentDriving || len(a.Path) == 0 {
			continue
		}
		full := append([]cell{{a.X, a.Y}}, a.Path...)
		updates = append(updates, RouteUpdate{ID: a.ID, Cells: full})
	}
	return updates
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
	s.reserved = make(map[cell]string)
	s.coordMap = BuildCoordMap(s.grid, s.agents)
	s.tick = 0
	s.paused = false
	s.rng = rand.New(rand.NewSource(1))

	return s.tick, cloneAgents(s.agents), cloneCoordMap(s.coordMap)
}

// Step advances the simulation one tick: parked cars count down their dwell
// timer (and start a new trip via A* once it expires), driving cars advance
// along their precomputed path. It returns any trips that were freshly
// planned this tick, for the sparse route-line broadcast.
func (s *Simulation) Step() (uint64, []Agent, []LightState, []RouteUpdate) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.paused {
		return s.tick, cloneAgents(s.agents), s.lightsLocked(), nil
	}

	var routeUpdates []RouteUpdate

	for i := range s.agents {
		if s.agents[i].State != AgentDriving {
			s.tickParking(i, &routeUpdates)
			continue
		}
		moved := s.stepAgent(i)
		if moved {
			s.agents[i].BlockedTicks = 0
			continue
		}
		s.agents[i].BlockedTicks++
		if s.agents[i].BlockedTicks >= replanAfterBlockedTicks {
			if path, ok := s.replanTrip(i); ok {
				routeUpdates = append(routeUpdates, RouteUpdate{ID: s.agents[i].ID, Cells: path})
			}
		}
	}

	s.tick++
	return s.tick, cloneAgents(s.agents), s.lightsLocked(), routeUpdates
}

func (s *Simulation) tickParking(index int, routeUpdates *[]RouteUpdate) {
	s.agents[index].ParkTicksLeft--
	if s.agents[index].ParkTicksLeft > 0 {
		total := s.agents[index].ParkTotalTicks
		if total > 0 {
			s.agents[index].ParkProgress = 1 - float64(s.agents[index].ParkTicksLeft)/float64(total)
		}
		return
	}

	if path, ok := s.startNewTrip(index); ok {
		*routeUpdates = append(*routeUpdates, RouteUpdate{ID: s.agents[index].ID, Cells: path})
	}
}

// startNewTrip picks a random free, unreserved parking spot, reserves it,
// routes to it with A*, and switches the agent to AgentDriving. If no route
// is found (shouldn't happen on a connected graph) the car waits one tick
// and retries rather than busy-looping within this call.
func (s *Simulation) startNewTrip(index int) ([]cell, bool) {
	a := s.agents[index]
	origin := cell{a.X, a.Y}

	for attempt := 0; attempt < 6; attempt++ {
		dest := s.parkingSpots[s.rng.Intn(len(s.parkingSpots))]
		if dest == origin {
			continue
		}
		// Only target spots nobody occupies or is already driving toward —
		// see the `reserved` field comment for the deadlock this prevents.
		if s.coordMap.Agent[dest.Y][dest.X] != emptyAgentVal || s.reserved[dest] != "" {
			continue
		}
		path, ok := s.graph.AStar(origin, dest)
		if !ok || len(path) < 2 {
			continue
		}
		s.reserved[dest] = a.ID
		s.agents[index].Path = path[1:]
		s.agents[index].Dest = dest
		s.agents[index].State = AgentDriving
		s.agents[index].BlockedTicks = 0
		s.agents[index].ParkProgress = 0
		s.agents[index].ParkTicksLeft = 0
		s.agents[index].ParkTotalTicks = 0
		return path, true
	}

	s.agents[index].ParkTicksLeft = 1
	return nil, false
}

// replanTrip abandons the current trip (releasing its reservation) and
// routes the still-driving agent from wherever it is to a fresh destination.
func (s *Simulation) replanTrip(index int) ([]cell, bool) {
	a := s.agents[index]
	if s.reserved[a.Dest] == a.ID {
		delete(s.reserved, a.Dest)
	}
	origin := cell{a.X, a.Y}

	for attempt := 0; attempt < 6; attempt++ {
		dest := s.parkingSpots[s.rng.Intn(len(s.parkingSpots))]
		if dest == origin {
			continue
		}
		if s.coordMap.Agent[dest.Y][dest.X] != emptyAgentVal || s.reserved[dest] != "" {
			continue
		}
		path, ok := s.graph.AStar(origin, dest)
		if !ok || len(path) < 2 {
			continue
		}
		s.reserved[dest] = a.ID
		s.agents[index].Path = path[1:]
		s.agents[index].Dest = dest
		s.agents[index].BlockedTicks = 0
		return path, true
	}

	// Nothing reachable right now; keep the old path and try again later.
	s.reserved[a.Dest] = a.ID
	s.agents[index].BlockedTicks = 0
	return nil, false
}

// stepAgent advances a driving agent one tile, plus a second tile if it's a
// fast car currently on a highway tile (arrival at the destination, which
// switches state to AgentParking, naturally stops the second step). Returns
// whether the agent moved at all this tick.
func (s *Simulation) stepAgent(index int) bool {
	if !s.stepAgentOnce(index) {
		return false
	}
	a := s.agents[index]
	if a.State == AgentDriving && a.Speed >= 2 && s.inBounds(a.X, a.Y) && s.grid.Tiles[a.Y][a.X].Highway {
		s.stepAgentOnce(index)
	}
	return true
}

// stepAgentOnce advances one tile along the agent's precomputed Path. Since
// the path was already validated as a legal sequence of moves by the graph,
// the only runtime checks are dynamic: traffic lights and occupancy (both on
// fresh intersection-box entry) and whether the target cell is free.
func (s *Simulation) stepAgentOnce(index int) bool {
	a := s.agents[index]
	if a.State != AgentDriving || len(a.Path) == 0 || !s.inBounds(a.X, a.Y) {
		return false
	}

	next := a.Path[0]
	curType := s.grid.Tiles[a.Y][a.X].Type
	nextType := s.grid.Tiles[next.Y][next.X].Type

	if nextType == TileIntersection && curType != TileIntersection {
		if !s.canEnterIntersection(a, next) {
			return false
		}
	}

	if !s.cellFree(next.X, next.Y) {
		return false
	}

	s.moveTo(index, next.X, next.Y)
	remaining := a.Path[1:]
	s.agents[index].Path = remaining

	if len(remaining) == 0 {
		// Arrived: the spot is now held by occupancy, not the reservation.
		if s.reserved[a.Dest] == a.ID {
			delete(s.reserved, a.Dest)
		}
		ticks := parkDwellMin + s.rng.Intn(parkDwellSpan)
		s.agents[index].State = AgentParking
		s.agents[index].ParkTicksLeft = ticks
		s.agents[index].ParkTotalTicks = ticks
		s.agents[index].ParkProgress = 0
	}
	return true
}

// canEnterIntersection applies the light phase, box occupancy cap, and
// left-turn yield rules at the moment a driving agent is about to cross from
// a normal tile onto the box's ring.
func (s *Simulation) canEnterIntersection(a Agent, entry cell) bool {
	heading, ok := arrivalDir(entry.X-a.X, entry.Y-a.Y)
	if !ok {
		return false
	}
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
	// A left turn crosses the oncoming flow: the path spends all 3 ring
	// hops in the box before exiting. Straight-through/right-turn traffic
	// has priority; the left-turner waits for a gap.
	if boxSpan(s.grid, a.Path) == 3 && s.oncomingApproaching(it, heading) {
		return false
	}
	return true
}

// boxSpan counts how many consecutive cells at the front of path are inside
// an intersection box (used to detect a left turn — see canEnterIntersection).
func boxSpan(grid Grid, path []cell) int {
	n := 0
	for n < len(path) && grid.Tiles[path[n].Y][path[n].X].Type == TileIntersection {
		n++
	}
	return n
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

// cellFree reports whether a cell is drivable (road, intersection, or
// parking) and unoccupied.
func (s *Simulation) cellFree(x, y int) bool {
	if !s.inBounds(x, y) {
		return false
	}
	t := s.grid.Tiles[y][x].Type
	if t != TileRoad && t != TileIntersection && t != TileParking {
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

// diagonalComponents returns the two cardinal flows a corner tile carries.
// Which one is arrival vs exit depends on where the corner sits in the map
// (see graph.go's resolveCornerExits), not on the Dir value alone.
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
