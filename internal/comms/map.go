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
//   - a two-lane perimeter loop (rows/cols 1,2 and 197,198) with diagonal
//     corner tiles
//   - internal vertical and horizontal two-lane roads every 24 tiles
//     (cols/rows 25/26, 49/50, ... 169/170), spanning the whole map
//   - every road crossing becomes a 2x2 intersection box; all of them run
//     traffic lights (four-way inside, three-way T along the perimeter)
//   - city blocks are filled with procedurally placed buildings (1x1 up to
//     2x2 footprints), taller toward the map center
//
// Lane convention everywhere:
//
//	horizontal pair: top row = W, bottom row = E
//	vertical pair:   left col = S, right col = N
func CityMap() (Grid, []Intersection, []Agent, []Building) {
	const size = 200
	const lo = 1        // first road row/col
	const hi = size - 3 // top row/col of the far road pair
	const roadSpacing = 24

	internal := []int{}
	for v := lo + roadSpacing; v <= hi-roadSpacing/2; v += roadSpacing {
		internal = append(internal, v)
	}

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
	// Top pair: row lo = W (outer), row lo+1 = E (inner)
	for x := lo + 1; x <= hi+1; x++ {
		road(x, lo, RoadW)
	}
	for x := lo + 2; x <= hi; x++ {
		road(x, lo+1, RoadE)
	}
	// Bottom pair: row hi = W (inner), row hi+1 = E (outer)
	for x := lo + 2; x <= hi; x++ {
		road(x, hi, RoadW)
	}
	for x := lo + 1; x <= hi+1; x++ {
		road(x, hi+1, RoadE)
	}
	// Left pair: col lo = S (outer), col lo+1 = N (inner)
	for y := lo + 1; y <= hi+1; y++ {
		road(lo, y, RoadS)
	}
	for y := lo + 2; y <= hi; y++ {
		road(lo+1, y, RoadN)
	}
	// Right pair: col hi = S (inner), col hi+1 = N (outer)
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

	// ── Intersection boxes at every road crossing ──
	origins := make([]cell, 0, 128)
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

	buildings := placeBuildings(grid, lo, hi, internal)

	return grid, intersections, cityAgents(grid, 150), buildings
}

// placeBuildings fills city blocks with buildings on a coarse lattice,
// leaving a one-tile sidewalk gap around every road. Deterministic.
func placeBuildings(grid Grid, lo, hi int, internal []int) []Building {
	rng := rand.New(rand.NewSource(7))

	// Left column of every vertical road pair (perimeter + internal), sorted.
	roadCols := append([]int{lo}, internal...)
	roadCols = append(roadCols, hi)

	footprints := [][2]int{{1, 1}, {1, 1}, {1, 1}, {2, 1}, {1, 2}, {2, 2}}
	center := float64(grid.Width) / 2

	buildings := make([]Building, 0, 2048)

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
					if rng.Float64() < 0.35 {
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
					boost := int((1 - dist) * 9)
					if boost < 0 {
						boost = 0
					}
					floors := 1 + rng.Intn(3)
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
