package comms

import "testing"

func nearestSpot(spots []cell, x, y int) cell {
	best := spots[0]
	bestDist := 1 << 30
	for _, c := range spots {
		dx, dy := c.X-x, c.Y-y
		if dx < 0 {
			dx = -dx
		}
		if dy < 0 {
			dy = -dy
		}
		if d := dx + dy; d < bestDist {
			bestDist = d
			best = c
		}
	}
	return best
}

func TestCityMapSimulationInvariants(t *testing.T) {
	grid, intersections, agents, buildings, parkingSpots := CityMap()

	// The irregular grid must still produce only valid 3/4-arm crossings,
	// with plenty of both kinds (perimeter Ts + partial-road dead-end Ts).
	fourWay, threeWay := 0, 0
	for _, it := range intersections {
		switch len(it.Arms) {
		case 4:
			fourWay++
		case 3:
			threeWay++
		default:
			t.Fatalf("intersection %d at (%d,%d) has %d arms", it.ID, it.X, it.Y, len(it.Arms))
		}
	}
	if fourWay < 20 || threeWay < 15 {
		t.Fatalf("suspiciously few intersections: %d four-way, %d three-way", fourWay, threeWay)
	}

	// The partial roads must dead-end into T intersections at known spots.
	wantTs := []cell{{50, 70}, {142, 46}, {30, 134}, {168, 134}}
	for _, want := range wantTs {
		found := false
		for _, it := range intersections {
			if it.X == want.X && it.Y == want.Y {
				if len(it.Arms) != 3 {
					t.Fatalf("partial-road crossing at (%d,%d) has %d arms, want 3", want.X, want.Y, len(it.Arms))
				}
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("expected a T intersection at (%d,%d)", want.X, want.Y)
		}
	}

	// The expressway must exist, be Highway-flagged, and be interruption-free
	// between crossings (rows 92/93 spanning the city).
	expresswayTiles := 0
	for x := 3; x < grid.Width-3; x++ {
		for _, y := range []int{92, 93} {
			tt := grid.Tiles[y][x]
			if tt.Type == TileRoad {
				if !tt.Highway {
					t.Fatalf("expressway tile (%d,%d) not Highway-flagged", x, y)
				}
				expresswayTiles++
			}
		}
	}
	if expresswayTiles < 300 {
		t.Fatalf("expressway looks broken: only %d highway tiles on rows 92/93", expresswayTiles)
	}

	// The river must be crossed by bridges.
	bridges := 0
	for y := 0; y < grid.Height; y++ {
		for x := 0; x < grid.Width; x++ {
			if grid.Tiles[y][x].Bridge {
				if grid.Tiles[y][x].Type != TileRoad {
					t.Fatalf("bridge tile (%d,%d) is not road", x, y)
				}
				bridges++
			}
		}
	}
	if bridges == 0 {
		t.Fatal("no bridge tiles over the river")
	}
	if len(agents) == 0 {
		t.Fatal("no agents spawned")
	}
	if len(buildings) == 0 {
		t.Fatal("no buildings placed")
	}
	for _, b := range buildings {
		for yy := b.Y; yy < b.Y+b.D; yy++ {
			for xx := b.X; xx < b.X+b.W; xx++ {
				if grid.Tiles[yy][xx].Type != TileHouse {
					t.Fatalf("building at (%d,%d) footprint tile (%d,%d) is %q, want house",
						b.X, b.Y, xx, yy, grid.Tiles[yy][xx].Type)
				}
			}
		}
		if b.Floors < 1 {
			t.Fatalf("building at (%d,%d) has %d floors", b.X, b.Y, b.Floors)
		}
	}

	// Every parking spot must be a TileParking tile whose Dir points at an
	// adjacent road tile (its access point for the road graph).
	if len(parkingSpots) == 0 {
		t.Fatal("no parking spots placed")
	}
	for _, c := range parkingSpots {
		tile := grid.Tiles[c.Y][c.X]
		if tile.Type != TileParking {
			t.Fatalf("parking spot (%d,%d) is type %q, want parking", c.X, c.Y, tile.Type)
		}
		dx, dy := dirDelta(tile.Dir)
		ownerX, ownerY := c.X+dx, c.Y+dy
		if !inBoundsGrid(grid, ownerX, ownerY) || grid.Tiles[ownerY][ownerX].Type != TileRoad {
			t.Fatalf("parking spot (%d,%d) dir=%s does not border a road tile", c.X, c.Y, tile.Dir)
		}
	}

	// Every agent must spawn parked exactly on a parking spot.
	for _, a := range agents {
		if a.State != AgentParking {
			t.Fatalf("agent %s spawned in state %q, want parking", a.ID, a.State)
		}
		if grid.Tiles[a.Y][a.X].Type != TileParking {
			t.Fatalf("agent %s spawned at (%d,%d) which is not a parking tile", a.ID, a.X, a.Y)
		}
	}

	sim := NewSimulation(grid, agents, intersections, buildings, parkingSpots)

	crossedBox := false
	leftHighway := false
	enteredHighway := false
	wasOnHighway := map[string]bool{}
	wasDriving := map[string]bool{}
	tripsCompleted := map[string]int{}
	for _, a := range agents {
		wasOnHighway[a.ID] = false
		wasDriving[a.ID] = false
	}

	for step := 0; step < 4000; step++ {
		_, snapshot, _, _ := sim.Step()

		seen := map[cell]bool{}
		for _, a := range snapshot {
			tile := grid.Tiles[a.Y][a.X]
			if tile.Type != TileRoad && tile.Type != TileIntersection && tile.Type != TileParking {
				t.Fatalf("step %d: agent %s on non-drivable tile (%d,%d) type=%s",
					step, a.ID, a.X, a.Y, tile.Type)
			}
			if tile.Type == TileIntersection {
				crossedBox = true
			}
			if a.State == AgentParking && (a.ParkProgress < 0 || a.ParkProgress > 1) {
				t.Fatalf("step %d: agent %s has invalid parkProgress=%f", step, a.ID, a.ParkProgress)
			}

			pos := cell{a.X, a.Y}
			if seen[pos] {
				t.Fatalf("step %d: two agents on tile (%d,%d)", step, a.X, a.Y)
			}
			seen[pos] = true

			driving := a.State == AgentDriving
			if wasDriving[a.ID] && !driving {
				tripsCompleted[a.ID]++
			}
			wasDriving[a.ID] = driving

			onHighway := tile.Type == TileRoad && tile.Highway
			if tile.Type == TileRoad {
				if wasOnHighway[a.ID] && !onHighway {
					leftHighway = true
				}
				if !wasOnHighway[a.ID] && onHighway {
					enteredHighway = true
				}
				wasOnHighway[a.ID] = onHighway
			}
		}
	}

	if !crossedBox {
		t.Fatal("no agent ever entered an intersection in 4000 steps")
	}
	// EVERY agent must complete at least one full park→drive→park trip —
	// the strongest available signal against the reservation-deadlock class
	// of bug (a wedged car never re-parks).
	for _, a := range agents {
		if tripsCompleted[a.ID] == 0 {
			t.Fatalf("agent %s never completed a trip in 4000 steps (stuck?)", a.ID)
		}
	}
	if !leftHighway {
		t.Fatal("no agent ever exited the highway in 4000 steps")
	}
	if !enteredHighway {
		t.Fatal("no agent ever entered the highway in 4000 steps")
	}
}

func TestRedLightBlocksEntry(t *testing.T) {
	grid, intersections, _, _, _ := CityMap()

	// Pick a lighted intersection and park one car right before its
	// west entry, heading E (approach tile is (x0-1, y0+1)).
	var target Intersection
	found := false
	for _, it := range intersections {
		if it.Lighted() && it.Arms[RoadW] && it.Arms[RoadE] {
			target = it
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no suitable lighted intersection")
	}

	approach := cell{target.X - 1, target.Y + 1}
	if grid.Tiles[approach.Y][approach.X].Dir != RoadE {
		t.Fatalf("expected E lane at approach (%d,%d), got %q",
			approach.X, approach.Y, grid.Tiles[approach.Y][approach.X].Dir)
	}

	// Give the agent a manual path straight through the box (bypassing trip
	// planning) so this test stays focused on the light-gating behavior.
	graph := BuildRoadGraph(grid, intersections)
	exitCell := cell{target.X + 2, target.Y + 1} // first tile east of the box
	path, ok := graph.AStar(approach, exitCell)
	if !ok {
		t.Fatal("no path found across the intersection")
	}

	agent := Agent{ID: "car", X: approach.X, Y: approach.Y, State: AgentDriving, Path: path[1:]}
	sim := NewSimulation(grid, []Agent{agent}, intersections, nil, []cell{approach, exitCell})

	enteredOnRed := false
	enteredOnGreen := false
	for step := 0; step < int(lightCycleTicks)*3; step++ {
		phaseBefore := lightPhase(target, sim.tick)
		_, agents, _, _ := sim.Step()
		a := agents[0]
		inBox := grid.Tiles[a.Y][a.X].Type == TileIntersection

		if inBox {
			if phaseBefore == "EW" {
				enteredOnGreen = true
			} else {
				enteredOnRed = true
			}
			break
		}
	}

	if enteredOnRed {
		t.Fatal("car entered the box while its light was not green")
	}
	if !enteredOnGreen {
		t.Fatal("car never entered the box on green within 3 light cycles")
	}
}

// TestHighwayEdgesAreCheaper confirms the mechanism that makes A* prefer the
// highway on trips where it's worthwhile: edges leaving a highway tile must
// cost less than edges leaving a normal road tile, so a longer highway
// detour can still win on total path cost for a sufficiently long trip.
func TestHighwayEdgesAreCheaper(t *testing.T) {
	grid, intersections, _, _, _ := CityMap()
	g := BuildRoadGraph(grid, intersections)

	sawHighwayEdge := false
	sawNormalEdge := false

	for y := 0; y < grid.Height && !(sawHighwayEdge && sawNormalEdge); y++ {
		for x := 0; x < grid.Width; x++ {
			tile := grid.Tiles[y][x]
			if tile.Type != TileRoad {
				continue
			}
			edges := g.adj[cell{x, y}]
			if len(edges) == 0 {
				continue
			}
			if tile.Highway && !sawHighwayEdge {
				if edges[0].weight != highwayWeight {
					t.Fatalf("highway tile (%d,%d) has edge weight %v, want %v", x, y, edges[0].weight, highwayWeight)
				}
				sawHighwayEdge = true
			}
			if !tile.Highway && !sawNormalEdge {
				if edges[0].weight != normalWeight {
					t.Fatalf("normal road tile (%d,%d) has edge weight %v, want %v", x, y, edges[0].weight, normalWeight)
				}
				sawNormalEdge = true
			}
		}
	}

	if !sawHighwayEdge {
		t.Fatal("no highway tile with outgoing edges found")
	}
	if !sawNormalEdge {
		t.Fatal("no normal road tile with outgoing edges found")
	}
	if highwayWeight >= normalWeight {
		t.Fatalf("highwayWeight (%v) must be cheaper than normalWeight (%v)", highwayWeight, normalWeight)
	}
}

// TestAStarPrefersHighwayForLongTrips confirms the emergent routing behavior
// the weighting exists for: given two points on opposite sides of downtown,
// the highway detour is geometrically longer but should be cheaper overall,
// and A* must actually find that route rather than cutting straight across
// through dozens of light-controlled intersections.
func TestAStarPrefersHighwayForLongTrips(t *testing.T) {
	grid, intersections, _, _, parkingSpots := CityMap()
	g := BuildRoadGraph(grid, intersections)

	// Two parking spots near opposite corners of downtown — close enough to
	// the ring highway's ramps to make the detour worthwhile, but not
	// sitting exactly on the perimeter loop itself (which would trivially
	// be its own efficient direct route). Real trips always start/end at
	// spots, so this also matches actual simulation usage.
	start := nearestSpot(parkingSpots, 14, 14)
	goal := nearestSpot(parkingSpots, 185, 185)

	path, ok := g.AStar(start, goal)
	if !ok {
		t.Fatal("no path found between opposite corners of downtown")
	}

	highwayTiles := 0
	for _, c := range path {
		if grid.Tiles[c.Y][c.X].Highway {
			highwayTiles++
		}
	}
	if highwayTiles == 0 {
		t.Fatal("A* did not route via the highway for a cross-city trip, expected it to be cheaper")
	}
}
