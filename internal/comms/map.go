package comms

import "strconv"

// CityMap builds the 60x60 city:
//
//   - a two-lane perimeter loop (rows/cols 1,2 and 57,58) with diagonal
//     corner tiles, same pattern as the old 20x20 map
//   - two internal vertical roads (cols 19/20 and 39/40) and two internal
//     horizontal roads (rows 19/20 and 39/40) spanning the whole map
//   - every road crossing becomes a 2x2 intersection box: 4 four-way boxes
//     inside, 8 three-way (T) boxes where internal roads meet the perimeter;
//     all of them run traffic lights
//
// Lane convention everywhere:
//
//	horizontal pair: top row = W, bottom row = E
//	vertical pair:   left col = S, right col = N
func CityMap() (Grid, []Intersection, []Agent) {
	const size = 60
	const lo = 1        // first road row/col
	const hi = size - 3 // top row/col of the far road pair (57)
	internal := []int{19, 39}

	tiles := make([][]Tile, size)
	for y := 0; y < size; y++ {
		tiles[y] = make([]Tile, size)
		for x := 0; x < size; x++ {
			tiles[y][x] = Tile{Type: TileEmpty}
		}
	}

	road := func(x, y int, dir RoadDir) {
		tiles[y][x] = Tile{Type: TileRoad, Dir: dir}
	}

	// ── Perimeter loop (with diagonal corner tiles) ──
	// Top pair: row 1 = W (outer), row 2 = E (inner)
	for x := lo + 1; x <= hi+1; x++ {
		road(x, lo, RoadW)
	}
	for x := lo + 2; x <= hi; x++ {
		road(x, lo+1, RoadE)
	}
	// Bottom pair: row 57 = W (inner), row 58 = E (outer)
	for x := lo + 2; x <= hi; x++ {
		road(x, hi, RoadW)
	}
	for x := lo + 1; x <= hi+1; x++ {
		road(x, hi+1, RoadE)
	}
	// Left pair: col 1 = S (outer), col 2 = N (inner)
	for y := lo + 1; y <= hi+1; y++ {
		road(lo, y, RoadS)
	}
	for y := lo + 2; y <= hi; y++ {
		road(lo+1, y, RoadN)
	}
	// Right pair: col 57 = S (inner), col 58 = N (outer)
	for y := lo + 2; y <= hi; y++ {
		road(hi, y, RoadS)
	}
	for y := lo + 1; y <= hi+1; y++ {
		road(hi+1, y, RoadN)
	}
	// Corner tiles (diagonal = try one axis, then the other)
	road(lo, lo, RoadSW)     // outer top-left:  W -> S
	road(lo+1, lo+1, RoadNE) // inner top-left:  N -> E
	road(hi+1, lo, RoadNW)   // outer top-right: N -> W
	road(hi, lo+1, RoadSE)   // inner top-right: E -> S
	road(lo, hi+1, RoadSE)   // outer bottom-left:  S -> E
	road(lo+1, hi, RoadNW)   // inner bottom-left:  W -> N
	road(hi+1, hi+1, RoadNE) // outer bottom-right: E -> N
	road(hi, hi, RoadSW)     // inner bottom-right: S -> W

	// ── Internal roads (full span; crossings become boxes below) ──
	for _, v := range internal {
		for y := lo; y <= hi+1; y++ {
			road(v, y, RoadS)
			road(v+1, y, RoadN)
		}
	}
	for _, h := range internal {
		for x := lo; x <= hi+1; x++ {
			road(x, h, RoadW)
			road(x, h+1, RoadE)
		}
	}

	// ── Intersection boxes at every internal/road crossing ──
	// Internal verticals cross: top perimeter, both internal horizontals,
	// bottom perimeter. Internal horizontals additionally cross the left and
	// right perimeter verticals.
	origins := make([]cell, 0, 12)
	for _, v := range internal {
		origins = append(origins, cell{v, lo}, cell{v, hi})
		for _, h := range internal {
			origins = append(origins, cell{v, h})
		}
	}
	for _, h := range internal {
		origins = append(origins, cell{lo, h}, cell{hi, h})
	}

	grid := Grid{Width: size, Height: size, Tiles: tiles}

	intersections := make([]Intersection, 0, len(origins))
	for i, o := range origins {
		for _, c := range []cell{{o.X, o.Y}, {o.X + 1, o.Y}, {o.X, o.Y + 1}, {o.X + 1, o.Y + 1}} {
			tiles[c.Y][c.X] = Tile{Type: TileIntersection}
		}
		arms := map[RoadDir]bool{}
		if isRoadTile(grid, o.X, o.Y-1) {
			arms[RoadN] = true
		}
		if isRoadTile(grid, o.X, o.Y+2) {
			arms[RoadS] = true
		}
		if isRoadTile(grid, o.X-1, o.Y) {
			arms[RoadW] = true
		}
		if isRoadTile(grid, o.X+2, o.Y) {
			arms[RoadE] = true
		}
		intersections = append(intersections, Intersection{
			ID:   i,
			X:    o.X,
			Y:    o.Y,
			Arms: arms,
		})
	}

	return grid, intersections, cityAgents(grid, 150)
}

func isRoadTile(grid Grid, x, y int) bool {
	if x < 0 || y < 0 || x >= grid.Width || y >= grid.Height {
		return false
	}
	return grid.Tiles[y][x].Type == TileRoad
}

// cityAgents spreads roughly `count` agents evenly over straight lane tiles.
func cityAgents(grid Grid, count int) []Agent {
	candidates := make([]cell, 0, 512)
	for y := 0; y < grid.Height; y++ {
		for x := 0; x < grid.Width; x++ {
			t := grid.Tiles[y][x]
			if t.Type != TileRoad {
				continue
			}
			switch t.Dir {
			case RoadN, RoadS, RoadE, RoadW:
				candidates = append(candidates, cell{x, y})
			}
		}
	}
	if len(candidates) == 0 || count <= 0 {
		return nil
	}

	step := len(candidates) / count
	if step < 1 {
		step = 1
	}

	agents := make([]Agent, 0, count)
	for i := 0; i < len(candidates) && len(agents) < count; i += step {
		c := candidates[i]
		agents = append(agents, Agent{
			ID: "agent-" + strconv.Itoa(len(agents)+1),
			X:  c.X,
			Y:  c.Y,
		})
	}
	return agents
}
