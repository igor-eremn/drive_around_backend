package comms

import "testing"

func TestCityMapSimulationInvariants(t *testing.T) {
	grid, intersections, agents, buildings := CityMap()

	// 6 internal roads each way: 6x6 four-way crossings + 4x6 perimeter Ts.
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
	if fourWay != 36 || threeWay != 24 {
		t.Fatalf("expected 36 four-way and 24 three-way, got %d and %d", fourWay, threeWay)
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

	sim := NewSimulation(grid, agents, intersections, buildings)

	crossedBox := false
	leftHighway := false
	enteredHighway := false
	wasOnHighway := map[string]bool{}
	for _, a := range agents {
		wasOnHighway[a.ID] = grid.Tiles[a.Y][a.X].Highway
	}

	for step := 0; step < 800; step++ {
		_, snapshot, _ := sim.Step()

		seen := map[cell]bool{}
		for _, a := range snapshot {
			tile := grid.Tiles[a.Y][a.X]
			if tile.Type != TileRoad && tile.Type != TileIntersection {
				t.Fatalf("step %d: agent %s on non-drivable tile (%d,%d) type=%s",
					step, a.ID, a.X, a.Y, tile.Type)
			}
			if tile.Type == TileIntersection {
				crossedBox = true
			}
			pos := cell{a.X, a.Y}
			if seen[pos] {
				t.Fatalf("step %d: two agents on tile (%d,%d)", step, a.X, a.Y)
			}
			seen[pos] = true

			// Track highway <-> city transitions (ramps must be usable).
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
		t.Fatal("no agent ever entered an intersection in 800 steps")
	}
	if !leftHighway {
		t.Fatal("no agent ever exited the highway in 800 steps")
	}
	if !enteredHighway {
		t.Fatal("no agent ever entered the highway in 800 steps")
	}
}

func TestRedLightBlocksEntry(t *testing.T) {
	grid, intersections, _, _ := CityMap()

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

	sim := NewSimulation(grid, []Agent{{ID: "car", X: approach.X, Y: approach.Y}}, intersections, nil)

	enteredOnRed := false
	enteredOnGreen := false
	for step := 0; step < int(lightCycleTicks)*3; step++ {
		phaseBefore := lightPhase(target, sim.tick)
		_, agents, _ := sim.Step()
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
