package comms

import "container/heap"

// The road network never changes after CityMap() runs, so the graph is built
// exactly once at startup and reused by every A* call for the life of the
// process — trip planning never re-derives adjacency.

type edge struct {
	to     cell
	weight float64
}

// RoadGraph is the static directed graph of the drivable network: every
// road/intersection/parking tile is a node, edges are the physically legal
// one-tile moves (including corner turns, ramp forks, intersection-ring
// circulation, and parking spot entry/exit).
type RoadGraph struct {
	adj map[cell][]edge
}

// Highway tiles are "faster", modeled as cheaper edges so A* naturally
// prefers the highway for trips it shortens, exactly like real routers
// weighting by travel time instead of raw distance.
const highwayWeight = 0.4
const normalWeight = 1.0

// BuildRoadGraph analyzes the static grid once: it resolves which single
// neighbor each corner tile actually exits to (the same physical tile can
// carry different arrival/exit pairings at different spots in the map, so
// this can't be read off the Dir value alone — see resolveCornerExits),
// then assembles every edge: straight/corner flow, ramp forks, intersection
// ring circulation, and parking spot access.
func BuildRoadGraph(grid Grid, intersections []Intersection) *RoadGraph {
	g := &RoadGraph{adj: make(map[cell][]edge, grid.Width*grid.Height)}

	cornerExit := resolveCornerExits(grid)

	add := func(from, to cell, weight float64) {
		if !inBoundsGrid(grid, to.X, to.Y) {
			return
		}
		t := grid.Tiles[to.Y][to.X].Type
		if t != TileRoad && t != TileIntersection && t != TileParking {
			return
		}
		g.adj[from] = append(g.adj[from], edge{to: to, weight: weight})
	}

	weightFor := func(t Tile) float64 {
		if t.Highway {
			return highwayWeight
		}
		return normalWeight
	}

	for y := 0; y < grid.Height; y++ {
		for x := 0; x < grid.Width; x++ {
			c := cell{x, y}
			t := grid.Tiles[y][x]

			switch t.Dir {
			case RoadN, RoadS, RoadE, RoadW:
				dx, dy := dirDelta(t.Dir)
				add(c, cell{x + dx, y + dy}, weightFor(t))
			case RoadNE, RoadNW, RoadSE, RoadSW:
				if to, ok := cornerExit[c]; ok {
					add(c, to, weightFor(t))
				}
			}

			// Ramp fork: an extra edge alongside the normal flow above.
			if t.Ramp != RoadNone {
				rdx, rdy := dirDelta(t.Ramp)
				rc := cell{x + rdx, y + rdy}
				if inBoundsGrid(grid, rc.X, rc.Y) {
					rt := grid.Tiles[rc.Y][rc.X]
					if rt.Type == TileRoad && dirMatches(rt.Dir, t.Ramp) {
						add(c, rc, weightFor(t))
					}
				}
			}

			// Parking spot: bidirectional edge to/from its owning road tile.
			if t.Type == TileParking && t.Dir != RoadNone {
				dx, dy := dirDelta(t.Dir)
				owner := cell{x + dx, y + dy}
				add(c, owner, normalWeight)
				add(owner, c, normalWeight)
			}
		}
	}

	// Intersection boxes: the 4 ring tiles always connect to the next one in
	// circulation order, and each ring tile that's an exit point for an
	// existing arm also connects straight out to the first tile past the box.
	for _, it := range intersections {
		ring := it.ring()
		for i := 0; i < 4; i += 1 {
			add(ring[i], ring[(i+1)%4], normalWeight)
		}
		for _, arm := range []RoadDir{RoadN, RoadE, RoadS, RoadW} {
			if !it.Arms[arm] {
				continue
			}
			exitIdx, exitCell, ok := exitRingIndex(it, arm)
			if !ok {
				continue
			}
			add(ring[exitIdx], exitCell, normalWeight)
		}
	}

	return g
}

// resolveCornerExits determines, for every corner tile, which of its two
// diagonal components is the real exit. The same Dir value (e.g. SW) is
// reused at different corners with opposite arrival/exit pairings — see
// map.go's per-corner comments — so this can't be read off Dir alone.
//
// Instead: a corner's exit is whichever component ISN'T where traffic
// arrives from, and "arrives from" is discoverable structurally — the
// predecessor is whichever neighbor flows into this tile, either via its
// normal cardinal exit OR a ramp fork (ramp staircases enter their first
// tile through a Ramp edge, not a cardinal one, so both must count).
// Straight tiles resolve trivially; corners resolve via a fixed-point pass
// once at least one of their two candidate predecessors is known.
func resolveCornerExits(grid Grid) map[cell]cell {
	exit := make(map[cell]cell, grid.Width*grid.Height)
	ramp := make(map[cell]cell, 64)
	corners := make([]cell, 0, 512)

	for y := 0; y < grid.Height; y++ {
		for x := 0; x < grid.Width; x++ {
			t := grid.Tiles[y][x]
			c := cell{x, y}

			if t.Ramp != RoadNone {
				rdx, rdy := dirDelta(t.Ramp)
				ramp[c] = cell{x + rdx, y + rdy}
			}

			if t.Type != TileRoad {
				continue
			}
			switch t.Dir {
			case RoadN, RoadS, RoadE, RoadW:
				dx, dy := dirDelta(t.Dir)
				exit[c] = cell{x + dx, y + dy}
			case RoadNE, RoadNW, RoadSE, RoadSW:
				corners = append(corners, c)
			}
		}
	}

	flowsInto := func(from, target cell) bool {
		if to, ok := exit[from]; ok && to == target {
			return true
		}
		if to, ok := ramp[from]; ok && to == target {
			return true
		}
		return false
	}

	pending := corners
	for len(pending) > 0 {
		next := pending[:0:0]
		progressed := false

		for _, c := range pending {
			compA, compB := diagonalComponents(grid.Tiles[c.Y][c.X].Dir)
			adx, ady := dirDelta(compA)
			bdx, bdy := dirDelta(compB)
			prevA := cell{c.X - adx, c.Y - ady}
			prevB := cell{c.X - bdx, c.Y - bdy}

			if flowsInto(prevA, c) {
				exit[c] = cell{c.X + bdx, c.Y + bdy}
				progressed = true
				continue
			}
			if flowsInto(prevB, c) {
				exit[c] = cell{c.X + adx, c.Y + ady}
				progressed = true
				continue
			}
			next = append(next, c)
		}

		pending = next
		if !progressed {
			break
		}
	}

	// Defensive fallback for anything left unresolved (shouldn't occur on a
	// map generated by map.go, but a broken corner is worse than a merely
	// arbitrary one): exit via the second component.
	for _, c := range pending {
		_, compB := diagonalComponents(grid.Tiles[c.Y][c.X].Dir)
		dx, dy := dirDelta(compB)
		exit[c] = cell{c.X + dx, c.Y + dy}
	}

	return exit
}

func inBoundsGrid(grid Grid, x, y int) bool {
	return x >= 0 && y >= 0 && x < grid.Width && y < grid.Height
}

// ─── A* ──────────────────────────────────────────────────────────────────────

// heuristic must never overestimate the true remaining cost, so it uses the
// cheapest possible per-tile weight (highway) against Manhattan distance.
func heuristic(a, b cell) float64 {
	dx := a.X - b.X
	if dx < 0 {
		dx = -dx
	}
	dy := a.Y - b.Y
	if dy < 0 {
		dy = -dy
	}
	return float64(dx+dy) * highwayWeight
}

type pqItem struct {
	cell     cell
	priority float64
}

type priorityQueue []pqItem

func (pq priorityQueue) Len() int            { return len(pq) }
func (pq priorityQueue) Less(i, j int) bool  { return pq[i].priority < pq[j].priority }
func (pq priorityQueue) Swap(i, j int)       { pq[i], pq[j] = pq[j], pq[i] }
func (pq *priorityQueue) Push(x interface{}) { *pq = append(*pq, x.(pqItem)) }
func (pq *priorityQueue) Pop() interface{} {
	old := *pq
	n := len(old)
	item := old[n-1]
	*pq = old[:n-1]
	return item
}

// AStar finds the lowest-cost route from start to goal. Both must be nodes
// in the graph (drivable tiles); parking spots are valid start/goal nodes.
func (g *RoadGraph) AStar(start, goal cell) ([]cell, bool) {
	if start == goal {
		return []cell{start}, true
	}

	gScore := map[cell]float64{start: 0}
	cameFrom := map[cell]cell{}
	visited := map[cell]bool{}

	pq := &priorityQueue{{cell: start, priority: heuristic(start, goal)}}
	heap.Init(pq)

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(pqItem).cell
		if visited[cur] {
			continue
		}
		visited[cur] = true
		if cur == goal {
			return reconstructPath(cameFrom, start, goal), true
		}

		for _, e := range g.adj[cur] {
			tentative := gScore[cur] + e.weight
			if best, ok := gScore[e.to]; ok && tentative >= best {
				continue
			}
			gScore[e.to] = tentative
			cameFrom[e.to] = cur
			heap.Push(pq, pqItem{cell: e.to, priority: tentative + heuristic(e.to, goal)})
		}
	}

	return nil, false
}

func reconstructPath(cameFrom map[cell]cell, start, goal cell) []cell {
	path := []cell{goal}
	cur := goal
	for cur != start {
		prev := cameFrom[cur]
		path = append(path, prev)
		cur = prev
	}
	// Reverse into start->goal order.
	for i, j := 0, len(path)-1; i < j; i, j = i+1, j-1 {
		path[i], path[j] = path[j], path[i]
	}
	return path
}
