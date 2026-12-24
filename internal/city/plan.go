package city

import (
	"math"

	"backend/internal/geom"
)

// The plan is drawn on straight grid lines and then bent by warp, so streets
// curve gently while the layout stays easy to edit.

type gridLine struct {
	at    float64
	class Class
	name  string
}

// Running north-south.
var cols = []gridLine{
	{-990, Ring, "West Ring"},
	{-800, Avenue, "Tannery Avenue"},
	{-610, Avenue, "Mill Avenue"},
	{-430, Street, "Poplar Street"},
	{-250, Street, "Foundry Street"},
	{-60, Boulevard, "Grand Boulevard"},
	{120, Street, "Museum Street"},
	{310, Avenue, "Station Avenue"},
	{500, Street, "Garden Street"},
	{660, Avenue, "Harbor Avenue"},
	{800, Avenue, "Shipyard Avenue"},
	{990, Ring, "East Ring"},
}

// Running west-east.
var rows = []gridLine{
	{-760, Ring, "North Ring"},
	{-600, Street, "Hillside Street"},
	{-440, Street, "Linden Street"},
	{-290, Avenue, "Park Avenue"},
	{-150, Avenue, "Market Avenue"},
	{30, Avenue, "Union Avenue"},
	{170, Street, "Quay Street"},
	{350, Avenue, "Bridge Avenue"},
	{480, Street, "Orchard Street"},
	{600, Street, "Meadow Street"},
	{750, Ring, "South Ring"},
}

const (
	highwayY    = -60.0
	highwayRise = 8.0
	riverY      = 260.0
	riverWidth  = 58.0
)

// corridorRow is the row north of the expressway; the next one is south of it.
const corridorRow = 4

// Blocks of a column (first index) that are missing below a row (second
// index). They leave T junctions and larger blocks. Only some streets cross
// the river (row 6) and the expressway (row 4).
var missingColumn = map[[2]int]bool{
	{3, 6}: true, {4, 6}: true, {6, 6}: true, {8, 6}: true,
	{3, 4}: true, {6, 4}: true, {8, 4}: true,
	{6, 2}: true, {4, 8}: true, {8, 8}: true,
	{4, 0}: true, {8, 0}: true, {3, 9}: true,
}

// The same for rows: missing to the right of a column.
var missingRow = map[[2]int]bool{{2, 8}: true, {8, 5}: true}

// rampSpec joins the expressway at x to the avenues beside it at street. The
// eastbound side uses it as an exit or an entry; the westbound side is the
// mirror image and does the opposite.
type rampSpec struct {
	x, street     float64
	eastboundExit bool
}

var ramps = []rampSpec{
	{x: -560, street: -345, eastboundExit: true},
	{x: 235, street: 25, eastboundExit: false},
	{x: 375, street: 585, eastboundExit: true},
}

func warp(x, y float64) geom.Vec {
	return geom.Vec{
		X: x + 26*math.Sin(y/210+0.6) + 9*math.Sin(y/95),
		Y: y + 22*math.Sin(x/260+1.1) + 8*math.Sin(x/110),
	}
}

// warpAngle is how far the warp has rotated the grid at a point.
func warpAngle(x, y float64) float64 {
	a, b := warp(x-1, y), warp(x+1, y)
	return math.Atan2(b.Y-a.Y, b.X-a.X)
}

// warpAngleSouth is the same for lines that run north to south, which the warp
// bends differently.
func warpAngleSouth(x, y float64) float64 {
	a, b := warp(x, y-1), warp(x, y+1)
	return math.Atan2(a.X-b.X, b.Y-a.Y)
}

func warpedLine(x0, y0, x1, y1 float64) geom.Path {
	steps := max(2, int(math.Hypot(x1-x0, y1-y0)/8))
	pts := make([]geom.Vec, steps+1)
	for i := range pts {
		t := float64(i) / float64(steps)
		pts[i] = warp(x0+(x1-x0)*t, y0+(y1-y0)*t)
	}
	return geom.NewPath(pts)
}

func buildNetwork() *Network {
	n := &Network{}

	crossing := make([][]int, len(cols))
	for c, col := range cols {
		crossing[c] = make([]int, len(rows))
		for r, row := range rows {
			crossing[c][r] = n.addNode(Crossing, warp(col.at, row.at))
		}
	}

	// Junctions that aren't on the grid: expressway ends and ramp feet.
	west := n.addNode(Crossing, warp(cols[0].at, highwayY))
	east := n.addNode(Crossing, warp(cols[len(cols)-1].at, highwayY))
	type foot struct {
		x    float64
		node int
	}
	feet := map[int][]foot{} // by row
	for _, ramp := range ramps {
		for _, r := range []int{corridorRow, corridorRow + 1} {
			feet[r] = append(feet[r], foot{ramp.street, n.addNode(Crossing, warp(ramp.street, rows[r].at))})
		}
	}

	for c, col := range cols {
		for r := 0; r+1 < len(rows); r++ {
			if missingColumn[[2]int{c, r}] {
				continue
			}
			from, to := crossing[c][r], crossing[c][r+1]
			y0, y1 := rows[r].at, rows[r+1].at
			if r == corridorRow && (c == 0 || c == len(cols)-1) {
				mid := west
				if c > 0 {
					mid = east
				}
				n.addRoad(col.name, col.class, from, mid, warpedLine(col.at, y0, col.at, highwayY))
				from, y0 = mid, highwayY
			}
			n.addRoad(col.name, col.class, from, to, warpedLine(col.at, y0, col.at, y1))
		}
	}

	for r, row := range rows {
		for c := 0; c+1 < len(cols); c++ {
			if missingRow[[2]int{r, c}] {
				continue
			}
			from, x0 := crossing[c][r], cols[c].at
			for _, f := range feet[r] {
				if f.x > x0 && f.x < cols[c+1].at {
					n.addRoad(row.name, row.class, from, f.node, warpedLine(x0, row.at, f.x, row.at))
					from, x0 = f.node, f.x
				}
			}
			n.addRoad(row.name, row.class, from, crossing[c+1][r], warpedLine(x0, row.at, cols[c+1].at, row.at))
		}
	}

	n.addExpressway(west, east, func(r, i int) int { return feet[r][i].node })
	n.connect()
	return n
}

// addExpressway draws the elevated road and its ramps. An extra outer lane runs
// between an entry and the exit that follows it.
func (n *Network) addExpressway(west, east int, footNode func(row, ramp int) int) {
	x0, x1 := cols[0].at, cols[len(cols)-1].at
	raise := func(p geom.Path) geom.Path {
		pts := make([]geom.Vec, len(p.Pts))
		for i, v := range p.Pts {
			fromEnd := min(v.Dist(warp(x0, highwayY)), v.Dist(warp(x1, highwayY)))
			t := min(1, fromEnd/170)
			v.Z = highwayRise * t * t * (3 - 2*t)
			pts[i] = v
		}
		return geom.NewPath(pts)
	}

	from, x := west, x0
	extraLane := ramps[0].eastboundExit
	section := func(to int, end float64) {
		road := n.addRoad("Riverline Expressway", Highway, from, to, raise(warpedLine(x, highwayY, end, highwayY)))
		if extraLane {
			road.Fwd++
			road.Back++
		}
		from, x = to, end
		extraLane = !extraLane
	}

	outer := classes[Highway].median/2 + (float64(classes[Highway].lanes)+0.5)*LaneWidth
	for i, ramp := range ramps {
		pos := warp(ramp.x, highwayY)
		pos.Z = highwayRise
		join := n.addNode(Interchange, pos)
		section(join, ramp.x)

		heading := warpAngle(ramp.x, highwayY)
		// side -1 is the westbound carriageway (north), 1 the eastbound.
		for _, side := range []float64{-1, 1} {
			row := corridorRow
			if side > 0 {
				row++
			}
			foot := footNode(row, i)
			top := pos.Add(geom.Right(heading).Scale(side * outer))
			end := n.Nodes[foot].Pos
			away := math.Copysign(1, ramp.street-ramp.x)
			down := geom.Right(warpAngle(ramp.street, rows[row].at)).Scale(side)
			curve := geom.Bezier(top, top.Add(geom.Dir(heading).Scale(away*110)), end.Sub(down.Scale(55)), end, 40)
			for k := range curve.Pts {
				t := float64(k) / 40
				curve.Pts[k].Z = highwayRise * (1 - t*t*(3-2*t))
			}
			if exits := ramp.eastboundExit == (side > 0); exits {
				n.addRoad("Expressway exit", Ramp, join, foot, curve).Back = 0
			} else {
				n.addRoad("Expressway entry", Ramp, foot, join, curve.Reverse()).Back = 0
			}
		}
	}
	section(east, x1)
}
