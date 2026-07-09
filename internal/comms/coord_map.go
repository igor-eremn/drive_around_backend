package comms

type CoordMap struct {
	Width  int       `json:"width"`
	Height int       `json:"height"`
	Road   [][]uint8 `json:"road"`  // 1 = road, 0 = not road
	Agent  [][]int   `json:"agent"` // agent count per cell
}

// BuildCoordMap creates low-level simulation layers from map + agent state.
// This gives a grid-friendly representation for movement checks on each tick.
func BuildCoordMap(grid Grid, agents []Agent) CoordMap {
	road := make([][]uint8, grid.Height)
	agent := make([][]int, grid.Height)

	for y := 0; y < grid.Height; y++ {
		road[y] = make([]uint8, grid.Width)
		agent[y] = make([]int, grid.Width)

		for x := 0; x < grid.Width; x++ {
			t := grid.Tiles[y][x].Type
			if t == TileRoad || t == TileIntersection || t == TileParking {
				road[y][x] = 1
			}
		}
	}

	for _, a := range agents {
		if a.X < 0 || a.X >= grid.Width || a.Y < 0 || a.Y >= grid.Height {
			continue
		}
		agent[a.Y][a.X]++
	}

	return CoordMap{
		Width:  grid.Width,
		Height: grid.Height,
		Road:   road,
		Agent:  agent,
	}
}
