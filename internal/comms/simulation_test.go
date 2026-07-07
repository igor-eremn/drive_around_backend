package comms

import "testing"

func TestCityMapSimulationInvariants(t *testing.T) {
	grid, intersections, agents := CityMap()

	if len(intersections) != 12 {
		t.Fatalf("expected 12 intersections, got %d", len(intersections))
	}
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
	if fourWay != 4 || threeWay != 8 {
		t.Fatalf("expected 4 four-way and 8 three-way, got %d and %d", fourWay, threeWay)
	}
	if len(agents) == 0 {
		t.Fatal("no agents spawned")
	}

	sim := NewSimulation(grid, agents, intersections)

	crossedBox := false
	for step := 0; step < 2000; step++ {
		_, snapshot, _, _ := sim.Step()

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
		}
	}

	if !crossedBox {
		t.Fatal("no agent ever entered an intersection in 2000 steps")
	}
}

func TestRedLightBlocksEntry(t *testing.T) {
	grid, intersections, _ := CityMap()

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

	sim := NewSimulation(grid, []Agent{{ID: "car", X: approach.X, Y: approach.Y}}, intersections)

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
