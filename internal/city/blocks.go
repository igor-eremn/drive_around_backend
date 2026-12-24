package city

import (
	"math"
	"math/rand"

	"backend/internal/geom"
)

// Building is a box on the ground, turned to face its street.
type Building struct {
	Pos    geom.Vec // center
	W, D   float64  // along and away from the street
	Angle  float64
	Floors int
	Style  int
}

type AreaKind string

const (
	Pavement AreaKind = "pavement" // raised block surface, including sidewalks
	Park     AreaKind = "park"
	Plaza    AreaKind = "plaza"
)

type Area struct {
	Kind    AreaKind
	Outline []geom.Vec
}

// City is the finished world.
type City struct {
	*Network
	River      geom.Path
	RiverWidth float64
	Areas      []Area
	Buildings  []Building
}

const (
	sidewalk      = 4.0
	buildingStyle = 6
)

// rect is a block in plan coordinates, before warping.
type rect struct{ x0, y0, x1, y1 float64 }

func (r rect) inset(d float64) rect { return rect{r.x0 + d, r.y0 + d, r.x1 - d, r.y1 - d} }
func (r rect) w() float64           { return r.x1 - r.x0 }
func (r rect) h() float64           { return r.y1 - r.y0 }

// Build creates the city. It is deterministic.
func Build() *City {
	c := &City{
		Network:    buildNetwork(),
		River:      warpedLine(-2200, riverY, 2200, riverY),
		RiverWidth: riverWidth,
	}
	b := blockBuilder{city: c, rng: rand.New(rand.NewSource(7))}
	for col := 0; col+1 < len(cols); col++ {
		for row := 0; row+1 < len(rows); row++ {
			b.cell(col, row)
		}
	}
	return c
}

type blockBuilder struct {
	city *City
	rng  *rand.Rand
}

func halfWidth(class Class) float64 {
	s := classes[class]
	return Road{Fwd: s.lanes, Back: s.lanes, Median: s.median, Parking: s.parking}.HalfWidth()
}

// cell fills the land between two columns and two rows.
func (b *blockBuilder) cell(col, row int) {
	margin := func(missing bool, class Class) float64 {
		if missing {
			return 0 // no road here: the blocks on both sides meet
		}
		return halfWidth(class)
	}
	block := rect{
		x0: cols[col].at + margin(missingColumn[[2]int{col, row}], cols[col].class),
		x1: cols[col+1].at - margin(missingColumn[[2]int{col + 1, row}], cols[col+1].class),
		y0: rows[row].at + margin(missingRow[[2]int{row, col}], rows[row].class),
		y1: rows[row+1].at - margin(missingRow[[2]int{row + 1, col}], rows[row+1].class),
	}

	switch {
	case rows[row].at < riverY && riverY < rows[row+1].at:
		north, south := block, block
		north.y1 = riverY - riverWidth/2
		south.y0 = riverY + riverWidth/2
		b.pave(north)
		b.pave(south)
		// Buildings face the streets; the banks stay green.
		b.quay(north, north.y0+sidewalk, true)
		b.quay(south, south.y1-sidewalk, false)
	case row == 1 && (col == 4 || col == 5):
		b.pave(block)
		b.area(Park, block.inset(sidewalk))
	case row == 3:
		// The expressway corridor: one row of buildings along each avenue.
		b.pave(block)
		b.area(Park, rect{block.x0 + sidewalk, block.y0 + sidewalk + 26, block.x1 - sidewalk, block.y1 - sidewalk - 26})
		b.row(block.x0+sidewalk, block.x1-sidewalk, block.y0+sidewalk, 20, true)
		b.row(block.x0+sidewalk, block.x1-sidewalk, block.y1-sidewalk, 20, false)
	default:
		b.pave(block)
		b.fill(block.inset(sidewalk))
	}
}

func (b *blockBuilder) pave(r rect) { b.area(Pavement, r) }

// area adds a warped rectangle with rounded corners.
func (b *blockBuilder) area(kind AreaKind, r rect) {
	const radius = 4.5 // tighter than the junction curbs, so asphalt always reaches the pavement
	if r.w() < 2*radius || r.h() < 2*radius {
		return
	}
	var pts []geom.Vec
	corners := []struct{ x, y, from float64 }{
		{r.x1 - radius, r.y0 + radius, -math.Pi / 2},
		{r.x1 - radius, r.y1 - radius, 0},
		{r.x0 + radius, r.y1 - radius, math.Pi / 2},
		{r.x0 + radius, r.y0 + radius, math.Pi},
	}
	for i, c := range corners {
		for k := 0; k <= 5; k++ {
			a := c.from + float64(k)/5*math.Pi/2
			pts = append(pts, warp(c.x+radius*math.Cos(a), c.y+radius*math.Sin(a)))
		}
		// Extra points along the edge so it bends with the street.
		next := corners[(i+1)%4]
		a := next.from
		x0, y0 := c.x+radius*math.Cos(a), c.y+radius*math.Sin(a)
		x1, y1 := next.x+radius*math.Cos(a), next.y+radius*math.Sin(a)
		steps := int(math.Hypot(x1-x0, y1-y0) / 10)
		for k := 1; k < steps; k++ {
			t := float64(k) / float64(steps)
			pts = append(pts, warp(x0+(x1-x0)*t, y0+(y1-y0)*t))
		}
	}
	b.city.Areas = append(b.city.Areas, Area{Kind: kind, Outline: pts})
}

// fill lines a block with buildings and gives the middle a use.
func (b *blockBuilder) fill(r rect) {
	depth := 15 + b.rng.Float64()*5
	b.row(r.x0, r.x1, r.y0, depth, true)
	b.row(r.x0, r.x1, r.y1, depth, false)
	b.column(r.y0+depth+2, r.y1-depth-2, r.x0, depth, true)
	b.column(r.y0+depth+2, r.y1-depth-2, r.x1, depth, false)

	middle := r.inset(depth + 7)
	if middle.w() < 24 || middle.h() < 24 {
		return
	}
	switch roll := b.rng.Float64(); {
	case roll < 0.5:
		b.area(Park, middle)
	default:
		b.area(Plaza, middle)
		b.row(middle.x0+10, middle.x1-10, middle.y0+middle.h()/2-9, 18, true)
	}
}

func (b *blockBuilder) quay(r rect, y float64, south bool) {
	b.row(r.x0+sidewalk, r.x1-sidewalk, y, 14, south)
	green := rect{r.x0 + sidewalk, y + 19, r.x1 - sidewalk, r.y1 - 5}
	if !south {
		green.y0, green.y1 = r.y0+5, y-19
	}
	b.area(Park, green)
}

// row places buildings side by side along y, extending south or north of it.
func (b *blockBuilder) row(x0, x1, y, depth float64, south bool) {
	b.split(x0, x1, func(from, to float64) {
		d := depth * (0.85 + 0.15*b.rng.Float64())
		if !south {
			d = -d
		}
		b.building((from+to)/2, y+d/2, to-from, math.Abs(d), 0)
	})
}

func (b *blockBuilder) column(y0, y1, x, depth float64, east bool) {
	b.split(y0, y1, func(from, to float64) {
		d := depth * (0.85 + 0.15*b.rng.Float64())
		if !east {
			d = -d
		}
		b.building(x+d/2, (from+to)/2, to-from, math.Abs(d), math.Pi/2)
	})
}

// split cuts a street front into lots of varied width, with a few gaps.
func (b *blockBuilder) split(from, to float64, lot func(from, to float64)) {
	for from < to-9 {
		width := 13 + b.rng.Float64()*15
		if to-from-width < 11 {
			width = to - from
		}
		if b.rng.Float64() > 0.05 {
			lot(from, from+width-0.5)
		}
		from += width
	}
}

func (b *blockBuilder) building(x, y, w, d, angle float64) {
	pos := warp(x, y)
	if b.blocked(pos, math.Hypot(w, d)/2) {
		return
	}
	b.city.Buildings = append(b.city.Buildings, Building{
		Pos: pos, W: w, D: d, Angle: angle + warpAngle(x, y),
		Floors: b.floors(x, y), Style: b.rng.Intn(buildingStyle),
	})
}

// blocked reports whether a ramp or the expressway needs this land.
func (b *blockBuilder) blocked(pos geom.Vec, radius float64) bool {
	for _, r := range b.city.Roads {
		if r.Class != Ramp && r.Class != Highway {
			continue
		}
		for s := 0.0; s <= r.Center.Len(); s += 6 {
			if r.Center.At(s).Dist(pos) < radius+r.HalfWidth()+1 {
				return true
			}
		}
	}
	return false
}

// floors shapes the skyline: towers downtown, a second center south of the
// river, and low houses elsewhere.
func (b *blockBuilder) floors(x, y float64) int {
	peak := func(px, py, radius, height float64) float64 {
		dx, dy := x-px, y-py
		return height * math.Exp(-(dx*dx+dy*dy)/(radius*radius))
	}
	tall := peak(20, -190, 210, 26) + peak(-60, 80, 170, 13) + peak(330, 420, 150, 11)
	return 2 + b.rng.Intn(3) + int(tall*(0.3+0.7*b.rng.Float64()))
}
