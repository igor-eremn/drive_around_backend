package comms

import (
	"math/rand"
	"strconv"
)

// Building is a block-shaped structure occupying WxD tiles at (X, Y).
// Floors drives rendered height; Kind selects the facade style.
type Building struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	W      int `json:"w"`
	D      int `json:"d"`
	Floors int `json:"floors"`
	Kind   int `json:"kind"`
}

// CityMap builds the 200x200 city:
//
//   - a 4-lane ONE-WAY ring highway around everything (rings 1..4, clockwise)
//     with no traffic lights; fast cars overtake across lanes
//   - exit and entry RAMPS crossing the gap (rings 5..11) connect the
//     highway's inner lane with the city perimeter, so traffic circulates
//     between highway and city
//   - a river (water tiles, rows 95..100) crossing the whole map; every road
//     that crosses it becomes a bridge
//   - inside: a 2-lane city perimeter (rings 12/13) and internal 2-lane
//     roads every 24 tiles, with traffic lights at every crossing
//   - city blocks densely filled with buildings, taller toward downtown
//
// Lane convention on two-way roads:
//
//	horizontal pair: top row = W, bottom row = E
//	vertical pair:   left col = S, right col = N
func CityMap() (Grid, []Intersection, []Agent, []Building, []cell) {
	const size = 200
	const hwMin, hwLanes = 1, 4      // one-way highway rings 1..4
	const cityLo = 12                // city perimeter outer ring
	const cityHi = size - 1 - cityLo // 187
	riverRows := [2]int{95, 100}     // inclusive band
	internal := []int{36, 60, 84, 108, 132, 156}
	exitRampsAt := []int{70, 120}  // highway -> city, per side
	entryRampsAt := []int{58, 148} // city -> highway, per side

	tiles := make([][]Tile, size)
	for y := 0; y < size; y++ {
		tiles[y] = make([]Tile, size)
		for x := 0; x < size; x++ {
			tiles[y][x] = Tile{Type: TileEmpty}
		}
	}

	// Roads drawn over water become bridges.
	road := func(x, y int, dir RoadDir) {
		bridge := tiles[y][x].Type == TileWater
		tiles[y][x] = Tile{Type: TileRoad, Dir: dir, Bridge: bridge}
	}

	// Rectangular loop lane on the square [min..max]^2.
	// Style A: top W, left S, bottom E, right N (corners SW/NW/SE/NE).
	// Style B: the opposite circulation (corners NE/SE/SW/NW).
	loopLane := func(min, max int, styleA bool) {
		if styleA {
			for x := min; x <= max; x++ {
				road(x, min, RoadW)
				road(x, max, RoadE)
			}
			for y := min; y <= max; y++ {
				road(min, y, RoadS)
				road(max, y, RoadN)
			}
			road(min, min, RoadSW)
			road(max, min, RoadNW)
			road(min, max, RoadSE)
			road(max, max, RoadNE)
			return
		}
		for x := min; x <= max; x++ {
			road(x, min, RoadE)
			road(x, max, RoadW)
		}
		for y := min; y <= max; y++ {
			road(min, y, RoadN)
			road(max, y, RoadS)
		}
		road(min, min, RoadNE)
		road(max, min, RoadSE)
		road(min, max, RoadNW)
		road(max, max, RoadSW)
	}

	// ── River (drawn first so roads crossing it become bridges) ──
	for y := riverRows[0]; y <= riverRows[1]; y++ {
		for x := 0; x < size; x++ {
			tiles[y][x] = Tile{Type: TileWater}
		}
	}

	// ── Ring highway: 4 one-way lanes (style B = clockwise) ──
	for k := 0; k < hwLanes; k++ {
		loopLane(hwMin+k, size-1-hwMin-k, false)
	}
	// Mark highway tiles: fast cars may take two steps per tick there.
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			ring := x
			if y < ring {
				ring = y
			}
			if size-1-x < ring {
				ring = size - 1 - x
			}
			if size-1-y < ring {
				ring = size - 1 - y
			}
			if ring >= hwMin && ring < hwMin+hwLanes && tiles[y][x].Type == TileRoad {
				tiles[y][x].Highway = true
			}
		}
	}

	// ── City perimeter (2-lane) ──
	loopLane(cityLo, cityHi, true)
	loopLane(cityLo+1, cityHi-1, false)

	// ── Highway ramps across the gap (rings 5..11) ──
	// Each ramp is a diagonal STAIRCASE of corner tiles (the frontend rounds
	// corners, so it reads as a smooth curved slip road), ending in one
	// cardinal tile that merges into the destination lane. Exits leave the
	// highway's inner (right-hand) lane; entries feed it.
	hwInner := hwMin + hwLanes - 1 // innermost highway ring (4)
	hiEdge := size - 1 - hwInner   // 195

	// stair walks the same preference rule stepCorner uses (turn away from
	// the arrival direction), placing `diag` corner tiles until `terminal`,
	// where a single cardinal `exitDir` tile hands over to normal movement.
	stair := func(x, y int, diag, arrival, exitDir RoadDir, terminal func(x, y int) bool) {
		for !terminal(x, y) {
			road(x, y, diag)
			compA, compB := diagonalComponents(diag)
			d := compA
			if arrival == compA {
				d = compB
			}
			ddx, ddy := dirDelta(d)
			x, y = x+ddx, y+ddy
			arrival = d
		}
		road(x, y, exitDir)
	}

	for _, c := range exitRampsAt {
		// top: E lane peels off forward-right, curving down to the city W lane
		tiles[hwInner][c].Ramp = RoadS
		stair(c, hwInner+1, RoadSE, RoadS, RoadS, func(_, y int) bool { return y == cityLo-1 })
		// bottom: W lane -> city E lane
		tiles[hiEdge][c].Ramp = RoadN
		stair(c, hiEdge-1, RoadNW, RoadN, RoadN, func(_, y int) bool { return y == cityHi+1 })
		// left: N lane -> city S lane
		tiles[c][hwInner].Ramp = RoadE
		stair(hwInner+1, c, RoadNE, RoadE, RoadE, func(x, _ int) bool { return x == cityLo-1 })
		// right: S lane -> city N lane
		tiles[c][hiEdge].Ramp = RoadW
		stair(hiEdge-1, c, RoadSW, RoadW, RoadW, func(x, _ int) bool { return x == cityHi+1 })
	}
	for _, c := range entryRampsAt {
		// top: city W lane peels off forward-right, climbing to the E lane
		tiles[cityLo][c].Ramp = RoadN
		stair(c, cityLo-1, RoadNW, RoadN, RoadN, func(_, y int) bool { return y == hwInner+1 })
		// bottom: city E lane -> highway W lane
		tiles[cityHi][c].Ramp = RoadS
		stair(c, cityHi+1, RoadSE, RoadS, RoadS, func(_, y int) bool { return y == hiEdge-1 })
		// left: city S lane -> highway N lane
		tiles[c][cityLo].Ramp = RoadW
		stair(cityLo-1, c, RoadSW, RoadW, RoadW, func(x, _ int) bool { return x == hwInner+1 })
		// right: city N lane -> highway S lane
		tiles[c][cityHi].Ramp = RoadE
		stair(cityHi+1, c, RoadNE, RoadE, RoadE, func(x, _ int) bool { return x == hiEdge-1 })
	}

	// ── Internal roads spanning the city ──
	for _, v := range internal {
		for y := cityLo; y <= cityHi; y++ {
			road(v, y, RoadS)
			road(v+1, y, RoadN)
		}
	}
	for _, h := range internal {
		for x := cityLo; x <= cityHi; x++ {
			road(x, h, RoadW)
			road(x, h+1, RoadE)
		}
	}

	// ── Intersection boxes at every city road crossing ──
	origins := make([]cell, 0, 64)
	for _, v := range internal {
		origins = append(origins, cell{v, cityLo}, cell{v, cityHi - 1})
		for _, h := range internal {
			origins = append(origins, cell{v, h})
		}
	}
	for _, h := range internal {
		origins = append(origins, cell{cityLo, h}, cell{cityHi - 1, h})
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

	buildings, parking := placeBlocks(grid, append([]int{cityLo}, append(internal, cityHi-1)...))

	return grid, intersections, cityAgents(parking, 150), buildings, parking
}

// placeBlocks densely fills every city block with buildings and parking, so
// there's no leftover empty space between road and building: a one-tile-deep
// parking ring hugs two opposite edges of each block (alternating N/S vs E/W
// per block for variety, like real curbside/lot parking fronting the
// street), and buildings fill the remaining interior. Deterministic.
func placeBlocks(grid Grid, roadCols []int) ([]Building, []cell) {
	rng := rand.New(rand.NewSource(7))

	buildings := make([]Building, 0, 4096)
	spots := make([]cell, 0, 8192)

	for bi := 0; bi < len(roadCols)-1; bi++ {
		for bj := 0; bj < len(roadCols)-1; bj++ {
			// Block interior, directly against the road (no dead margin).
			x0 := roadCols[bi] + 2
			x1 := roadCols[bi+1] - 1
			y0 := roadCols[bj] + 2
			y1 := roadCols[bj+1] - 1
			if x1 < x0 || y1 < y0 {
				continue
			}

			parkNS := (bi+bj)%2 == 0
			bx0, by0, bx1, by1 := x0, y0, x1, y1

			if parkNS {
				for x := x0; x <= x1; x++ {
					spots = append(spots, markParkingSpot(grid, x, y0, RoadN))
					spots = append(spots, markParkingSpot(grid, x, y1, RoadS))
				}
				by0, by1 = y0+1, y1-1
			} else {
				for y := y0; y <= y1; y++ {
					spots = append(spots, markParkingSpot(grid, x0, y, RoadW))
					spots = append(spots, markParkingSpot(grid, x1, y, RoadE))
				}
				bx0, bx1 = x0+1, x1-1
			}

			buildings = append(buildings, placeBuildingsIn(grid, bx0, by0, bx1, by1, rng)...)
		}
	}

	return buildings, spots
}

// markParkingSpot turns an empty tile into a parking spot whose Dir points
// back out toward the adjacent road tile at (x,y) offset by dir's inverse —
// i.e. `dir` is the direction OUT of the spot, which is also the direction
// FROM the road TO the spot, matching how the road tile sits just outside
// the block interior.
func markParkingSpot(grid Grid, x, y int, dir RoadDir) cell {
	grid.Tiles[y][x] = Tile{Type: TileParking, Dir: dir}
	return cell{x, y}
}

// placeBuildingsIn fills an interior rectangle with wide-footprint
// buildings, taller toward downtown (map center).
func placeBuildingsIn(grid Grid, x0, y0, x1, y1 int, rng *rand.Rand) []Building {
	if x1 < x0 || y1 < y0 {
		return nil
	}

	// Wide footprints dominate so blocks read as solid city fabric with
	// narrow alleys instead of scattered towers on empty lots.
	footprints := [][2]int{{2, 2}, {2, 2}, {2, 2}, {3, 2}, {2, 3}, {3, 3}, {3, 3}, {2, 1}, {1, 2}}
	center := float64(grid.Width) / 2

	buildings := make([]Building, 0, 32)

	free := func(x, y, w, d int) bool {
		for yy := y; yy < y+d; yy++ {
			for xx := x; xx < x+w; xx++ {
				if grid.Tiles[yy][xx].Type != TileEmpty {
					return false
				}
			}
		}
		return true
	}

	for y := y0; y <= y1; y += 4 {
		for x := x0; x <= x1; x += 4 {
			if rng.Float64() < 0.08 {
				continue
			}
			fp := footprints[rng.Intn(len(footprints))]
			w, d := fp[0], fp[1]
			if x+w-1 > x1 || y+d-1 > y1 || !free(x, y, w, d) {
				continue
			}

			// Taller toward downtown (map center).
			dx := (float64(x) - center) / center
			dy := (float64(y) - center) / center
			dist := dx*dx + dy*dy // 0 center .. ~1 edge
			boost := int((1 - dist) * 14)
			if boost < 0 {
				boost = 0
			}
			floors := 2 + rng.Intn(4)
			if boost > 0 {
				floors += rng.Intn(boost + 1)
			}

			for yy := y; yy < y+d; yy++ {
				for xx := x; xx < x+w; xx++ {
					grid.Tiles[yy][xx] = Tile{Type: TileHouse}
				}
			}
			buildings = append(buildings, Building{
				X:      x,
				Y:      y,
				W:      w,
				D:      d,
				Floors: floors,
				Kind:   rng.Intn(3),
			})
		}
	}

	return buildings
}

func isRoadTile(grid Grid, x, y int) bool {
	if x < 0 || y < 0 || x >= grid.Width || y >= grid.Height {
		return false
	}
	return grid.Tiles[y][x].Type == TileRoad
}

// cityAgents spawns `count` agents parked at distinct, evenly spread spots.
// Dwell timers are staggered (short random head start) so cars pull out
// gradually instead of all launching on the very first tick.
func cityAgents(spots []cell, count int) []Agent {
	if len(spots) == 0 || count <= 0 {
		return nil
	}
	if count > len(spots) {
		count = len(spots)
	}

	step := len(spots) / count
	if step < 1 {
		step = 1
	}

	rng := rand.New(rand.NewSource(11))
	agents := make([]Agent, 0, count)
	for i := 0; i < len(spots) && len(agents) < count; i += step {
		c := spots[i]
		speed := 1
		if len(agents)%3 == 0 {
			speed = 2 // every third car is a fast one (double-steps on highway)
		}
		// Short, staggered head start so cars pull out gradually instead of
		// all launching on the very first tick.
		ticks := 1 + rng.Intn(parkDwellSpan)
		agents = append(agents, Agent{
			ID:             "agent-" + strconv.Itoa(len(agents)+1),
			X:              c.X,
			Y:              c.Y,
			Speed:          speed,
			State:          AgentParking,
			ParkTicksLeft:  ticks,
			ParkTotalTicks: ticks,
		})
	}
	return agents
}
