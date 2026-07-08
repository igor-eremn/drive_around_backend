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
//   - a 6-lane ring highway around everything (3 lanes per direction,
//     rows/cols 1..6) — a closed loop with no traffic lights where cars
//     change lanes
//   - a river (water tiles, rows 95..100) crossing the whole map; every road
//     that crosses it becomes a bridge
//   - inside the highway: a 2-lane city perimeter (rows/cols 12/13 and
//     186/187) and internal 2-lane roads every 24 tiles, with traffic lights
//     at every crossing
//   - city blocks densely filled with buildings, taller toward downtown
//
// Lane convention everywhere:
//
//	horizontal pair: top row = W, bottom row = E
//	vertical pair:   left col = S, right col = N
func CityMap() (Grid, []Intersection, []Agent, []Building) {
	const size = 200
	const hwMin, hwLanes = 1, 3 // highway occupies rings 1..6
	const cityLo = 12           // city perimeter outer ring
	const cityHi = size - 1 - cityLo // 187
	riverRows := [2]int{95, 100} // inclusive band
	internal := []int{36, 60, 84, 108, 132, 156}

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

	// ── Ring highway: 3 outer lanes one way, 3 inner lanes the other ──
	for k := 0; k < hwLanes; k++ {
		loopLane(hwMin+k, size-1-hwMin-k, true)
	}
	for k := hwLanes; k < 2*hwLanes; k++ {
		loopLane(hwMin+k, size-1-hwMin-k, false)
	}

	// ── City perimeter (2-lane) ──
	loopLane(cityLo, cityHi, true)
	loopLane(cityLo+1, cityHi-1, false)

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

	buildings := placeBuildings(grid, append([]int{cityLo}, append(internal, cityHi-1)...))

	return grid, intersections, cityAgents(grid, 150), buildings
}

// placeBuildings densely fills city blocks, leaving a one-tile sidewalk gap
// around every road. Taller toward downtown. Deterministic.
func placeBuildings(grid Grid, roadCols []int) []Building {
	rng := rand.New(rand.NewSource(7))

	// Larger footprints dominate so the skyline reads as a dense city.
	footprints := [][2]int{{1, 1}, {2, 1}, {1, 2}, {2, 2}, {2, 2}, {2, 1}, {1, 2}}
	center := float64(grid.Width) / 2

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

	for bi := 0; bi < len(roadCols)-1; bi++ {
		for bj := 0; bj < len(roadCols)-1; bj++ {
			// Block interior between road pairs, shrunk by one tile of sidewalk.
			x0 := roadCols[bi] + 3
			x1 := roadCols[bi+1] - 2
			y0 := roadCols[bj] + 3
			y1 := roadCols[bj+1] - 2

			for y := y0; y <= y1; y += 3 {
				for x := x0; x <= x1; x += 3 {
					if rng.Float64() < 0.18 {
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
