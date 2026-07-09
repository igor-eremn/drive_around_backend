package comms

import "testing"

// TestCornerExitsAreDrivable checks the fixed-point corner resolution used
// by BuildRoadGraph: every corner tile on the generated map must resolve to
// exactly one neighbor, and that neighbor must itself be a drivable tile —
// if resolution picked the wrong component (arrival vs exit swapped), the
// "exit" would routinely land on a non-drivable tile or dead-end.
func TestCornerExitsAreDrivable(t *testing.T) {
	grid, intersections, _, _, _ := CityMap()
	exits := resolveCornerExits(grid)

	checked := 0
	for y := 0; y < grid.Height; y++ {
		for x := 0; x < grid.Width; x++ {
			t2 := grid.Tiles[y][x]
			if t2.Type != TileRoad {
				continue
			}
			switch t2.Dir {
			case RoadNE, RoadNW, RoadSE, RoadSW:
			default:
				continue
			}
			checked++
			to, ok := exits[cell{x, y}]
			if !ok {
				t.Fatalf("corner (%d,%d) dir=%s has no resolved exit", x, y, t2.Dir)
			}
			if !inBoundsGrid(grid, to.X, to.Y) {
				t.Fatalf("corner (%d,%d) exits out of bounds to (%d,%d)", x, y, to.X, to.Y)
			}
			target := grid.Tiles[to.Y][to.X]
			if target.Type != TileRoad && target.Type != TileIntersection {
				t.Fatalf("corner (%d,%d) dir=%s exits to non-drivable (%d,%d) type=%s",
					x, y, t2.Dir, to.X, to.Y, target.Type)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no corner tiles found on the generated map")
	}
	t.Logf("resolved %d corner tiles", checked)

	// Building the full graph must not panic and must produce a non-trivial
	// adjacency (sanity check independent of the per-corner loop above).
	g := BuildRoadGraph(grid, intersections)
	if len(g.adj) < checked {
		t.Fatalf("graph has only %d nodes, expected at least %d corners represented", len(g.adj), checked)
	}
}

// TestAStarFindsRoute exercises pathfinding across a long stretch of the
// highway ring — start and goal are far apart, forcing the search through
// many corners, ramps and (if present) intersections.
func TestAStarFindsRoute(t *testing.T) {
	grid, intersections, _, _, _ := CityMap()
	g := BuildRoadGraph(grid, intersections)

	// Two points on the highway's outer ring, opposite sides of the map.
	start := cell{100, 1}
	goal := cell{1, 100}
	if grid.Tiles[start.Y][start.X].Type != TileRoad {
		t.Fatalf("start (%d,%d) is not a road tile", start.X, start.Y)
	}
	if grid.Tiles[goal.Y][goal.X].Type != TileRoad {
		t.Fatalf("goal (%d,%d) is not a road tile", goal.X, goal.Y)
	}

	path, ok := g.AStar(start, goal)
	if !ok {
		t.Fatal("no path found between two highway points")
	}
	if path[0] != start || path[len(path)-1] != goal {
		t.Fatalf("path endpoints wrong: got %v..%v, want %v..%v",
			path[0], path[len(path)-1], start, goal)
	}

	// Every consecutive pair must be an actual edge in the graph (no
	// teleporting) and every cell must be drivable.
	for i := 0; i < len(path); i++ {
		c := path[i]
		typ := grid.Tiles[c.Y][c.X].Type
		if typ != TileRoad && typ != TileIntersection && typ != TileParking {
			t.Fatalf("path cell %d (%d,%d) is non-drivable type=%s", i, c.X, c.Y, typ)
		}
		if i == 0 {
			continue
		}
		prev := path[i-1]
		found := false
		for _, e := range g.adj[prev] {
			if e.to == c {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("no graph edge from %v to %v (path step %d)", prev, c, i)
		}
	}
}
