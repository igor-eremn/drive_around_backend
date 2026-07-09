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

// roadSeg is one 2-lane road pair: `pos` is the left/top tile index of the
// pair, `from..to` the inclusive tile range it spans (boxes overwrite the
// crossings later). Partial segments (not spanning the whole map) end at a
// crossing, which automatically becomes a T intersection.
type roadSeg struct {
	pos, from, to int
	highway       bool
}

// CityMap builds the 200x200 city:
//
//   - a 2-lane perimeter loop (rings 1/2) with diagonal corner tiles
//   - an irregularly spaced internal grid, including PARTIAL roads that
//     dead-end into T intersections mid-map, so the layout isn't a uniform
//     checkerboard
//   - a river (rows 95..100) with a riverside EXPRESSWAY along its north
//     bank (rows 92/93, Highway-flagged: cheaper A* edges + fast cars
//     double-step) — the through-city highway that long east-west trips
//     genuinely prefer
//   - curbside parking runs on the driver's right of every normal lane,
//     denser in the edge districts near the map border
//   - mini parks (grass + trees) scattered through the blocks
//   - tall buildings with strongly varied heights: high-rise downtown AND
//     high-rise edge districts, lower in between
//
// Lane convention on two-way roads:
//
//	horizontal pair: top row = W, bottom row = E
//	vertical pair:   left col = S, right col = N
func CityMap() (Grid, []Intersection, []Agent, []Building, []cell) {
	const size = 200
	riverRows := [2]int{95, 100} // inclusive band

	// Perimeter pairs are listed for crossing computation but drawn by
	// loopLane (they need corner tiles). Internal spacing is deliberately
	// irregular; two verticals and one horizontal are partial.
	verticals := []roadSeg{
		{pos: 1, from: 1, to: 198},                // west perimeter
		{pos: 30, from: 1, to: 198},
		{pos: 50, from: 1, to: 71},                // ends at h=70 (T)
		{pos: 82, from: 1, to: 198},
		{pos: 108, from: 1, to: 198},
		{pos: 142, from: 46, to: 198},             // starts at h=46 (T)
		{pos: 168, from: 1, to: 198},
		{pos: 197, from: 1, to: 198},              // east perimeter
	}
	horizontals := []roadSeg{
		{pos: 1, from: 1, to: 198},                // north perimeter
		{pos: 24, from: 1, to: 198},
		{pos: 46, from: 1, to: 198},
		{pos: 70, from: 1, to: 198},
		{pos: 92, from: 1, to: 198, highway: true}, // riverside expressway
		{pos: 112, from: 1, to: 198},
		{pos: 134, from: 30, to: 169},             // between v=30 and v=168 (T both ends)
		{pos: 160, from: 1, to: 198},
		{pos: 197, from: 1, to: 198},              // south perimeter
	}

	tiles := make([][]Tile, size)
	for y := 0; y < size; y++ {
		tiles[y] = make([]Tile, size)
		for x := 0; x < size; x++ {
			tiles[y][x] = Tile{Type: TileEmpty}
		}
	}

	// Roads drawn over water become bridges.
	road := func(x, y int, dir RoadDir, highway bool) {
		bridge := tiles[y][x].Type == TileWater
		tiles[y][x] = Tile{Type: TileRoad, Dir: dir, Bridge: bridge, Highway: highway}
	}

	// Rectangular loop lane on the square [min..max]^2.
	// Style A: top W, left S, bottom E, right N (corners SW/NW/SE/NE).
	// Style B: the opposite circulation (corners NE/SE/SW/NW).
	loopLane := func(min, max int, styleA bool) {
		if styleA {
			for x := min; x <= max; x++ {
				road(x, min, RoadW, false)
				road(x, max, RoadE, false)
			}
			for y := min; y <= max; y++ {
				road(min, y, RoadS, false)
				road(max, y, RoadN, false)
			}
			road(min, min, RoadSW, false)
			road(max, min, RoadNW, false)
			road(min, max, RoadSE, false)
			road(max, max, RoadNE, false)
			return
		}
		for x := min; x <= max; x++ {
			road(x, min, RoadE, false)
			road(x, max, RoadW, false)
		}
		for y := min; y <= max; y++ {
			road(min, y, RoadN, false)
			road(max, y, RoadS, false)
		}
		road(min, min, RoadNE, false)
		road(max, min, RoadSE, false)
		road(min, max, RoadNW, false)
		road(max, max, RoadSW, false)
	}

	// ── River (drawn first so roads crossing it become bridges) ──
	for y := riverRows[0]; y <= riverRows[1]; y++ {
		for x := 0; x < size; x++ {
			tiles[y][x] = Tile{Type: TileWater}
		}
	}

	// ── Perimeter loop ──
	loopLane(1, 198, true)
	loopLane(2, 197, false)

	// ── Internal roads (perimeter entries skipped — already drawn) ──
	for _, v := range verticals {
		if v.pos == 1 || v.pos == 197 {
			continue
		}
		for y := v.from; y <= v.to; y++ {
			road(v.pos, y, RoadS, v.highway)
			road(v.pos+1, y, RoadN, v.highway)
		}
	}
	for _, h := range horizontals {
		if h.pos == 1 || h.pos == 197 {
			continue
		}
		for x := h.from; x <= h.to; x++ {
			road(x, h.pos, RoadW, h.highway)
			road(x, h.pos+1, RoadE, h.highway)
		}
	}

	// ── Intersection boxes at every actual crossing ──
	// A crossing exists where both segments' spans cover each other's pair.
	// Perimeter x perimeter pairings are the four map corners — those stay
	// diagonal corner tiles, not boxes.
	origins := make([]cell, 0, 64)
	for _, v := range verticals {
		for _, h := range horizontals {
			vIsPerim := v.pos == 1 || v.pos == 197
			hIsPerim := h.pos == 1 || h.pos == 197
			if vIsPerim && hIsPerim {
				continue
			}
			if v.from <= h.pos && h.pos+1 <= v.to && h.from <= v.pos && v.pos+1 <= h.to {
				origins = append(origins, cell{v.pos, h.pos})
			}
		}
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

	parkingSpots := placeParking(grid)
	placeParks(grid)
	buildings := placeBuildings(grid)

	return grid, intersections, cityAgents(parkingSpots, 150), buildings, parkingSpots
}

// placeParking lines the driver's-right side of every normal lane with
// curbside parking runs (grouped with gaps, like painted stalls), denser in
// the edge districts near the map border. Expressway lanes get none.
func placeParking(grid Grid) []cell {
	size := grid.Width
	spots := make([]cell, 0, 4096)

	// For a lane heading dir, the driver's right offset and the spot's own
	// Dir (pointing from the spot back onto the road).
	rightOffset := map[RoadDir][2]int{
		RoadE: {0, 1},  // heading east: right = south
		RoadW: {0, -1}, // heading west: right = north
		RoadN: {1, 0},  // heading north: right = east
		RoadS: {-1, 0}, // heading south: right = west
	}
	spotDir := map[RoadDir]RoadDir{
		RoadE: RoadN,
		RoadW: RoadS,
		RoadN: RoadW,
		RoadS: RoadE,
	}

	nearBox := func(x, y int) bool {
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				nx, ny := x+dx, y+dy
				if nx < 0 || ny < 0 || nx >= size || ny >= size {
					continue
				}
				if grid.Tiles[ny][nx].Type == TileIntersection {
					return true
				}
			}
		}
		return false
	}

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			t := grid.Tiles[y][x]
			if t.Type != TileRoad || t.Highway {
				continue
			}
			off, ok := rightOffset[t.Dir]
			if !ok {
				continue // corner tiles get no curbside spots
			}
			sx, sy := x+off[0], y+off[1]
			if sx < 0 || sy < 0 || sx >= size || sy >= size {
				continue
			}
			if grid.Tiles[sy][sx].Type != TileEmpty {
				continue
			}
			if nearBox(sx, sy) {
				continue
			}

			// Grouped runs with gaps; longer runs in the edge districts.
			key := x
			if t.Dir == RoadN || t.Dir == RoadS {
				key = y
			}
			borderDist := minInt(minInt(sx, sy), minInt(size-1-sx, size-1-sy))
			runLen := 4
			if borderDist < 26 {
				runLen = 6
			}
			if key%9 >= runLen {
				continue
			}

			grid.Tiles[sy][sx] = Tile{Type: TileParking, Dir: spotDir[t.Dir]}
			spots = append(spots, cell{sx, sy})
		}
	}

	return spots
}

// placeParks scatters small grass parks through the blocks. Deterministic.
func placeParks(grid Grid) {
	size := grid.Width
	rng := rand.New(rand.NewSource(21))

	for ay := 8; ay < size-14; ay += 17 {
		for ax := 8; ax < size-14; ax += 19 {
			if rng.Float64() > 0.35 {
				continue
			}
			w := 4 + rng.Intn(4)
			d := 4 + rng.Intn(4)

			fits := true
			for yy := ay; yy < ay+d && fits; yy++ {
				for xx := ax; xx < ax+w; xx++ {
					if grid.Tiles[yy][xx].Type != TileEmpty {
						fits = false
						break
					}
				}
			}
			if !fits {
				continue
			}
			for yy := ay; yy < ay+d; yy++ {
				for xx := ax; xx < ax+w; xx++ {
					grid.Tiles[yy][xx] = Tile{Type: TilePark}
				}
			}
		}
	}
}

// placeBuildings fills all remaining empty space with buildings: wide
// footprints, strongly varied heights — high-rise downtown, high-rise edge
// districts ("tall houses instead of highway" along the map sides), lower
// mid-ring. Deterministic.
func placeBuildings(grid Grid) []Building {
	size := grid.Width
	rng := rand.New(rand.NewSource(7))

	footprints := [][2]int{{2, 2}, {2, 2}, {3, 2}, {2, 3}, {3, 3}, {3, 3}, {4, 3}, {3, 4}}
	center := float64(size) / 2

	buildings := make([]Building, 0, 4096)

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

	for y := 4; y < size-6; y += 4 {
		for x := 4; x < size-6; x += 4 {
			if rng.Float64() < 0.12 {
				continue
			}
			fp := footprints[rng.Intn(len(footprints))]
			w, d := fp[0], fp[1]
			if !free(x, y, w, d) {
				continue
			}

			// Downtown boost: tall toward the map center.
			dx := (float64(x) - center) / center
			dy := (float64(y) - center) / center
			dist := dx*dx + dy*dy // 0 center .. ~1 edge
			downtown := int((1 - dist) * 16)
			if downtown < 0 {
				downtown = 0
			}
			// Edge-district boost: tall along the map border too.
			borderDist := minInt(minInt(x, y), minInt(size-1-x, size-1-y))
			edge := 0
			if borderDist < 26 {
				edge = 6 + rng.Intn(10)
			}

			floors := 3 + rng.Intn(5)
			if downtown > 0 {
				floors += rng.Intn(downtown + 1)
			}
			floors += edge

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

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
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
