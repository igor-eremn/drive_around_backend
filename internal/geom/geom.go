// Package geom holds the small amount of 2.5D math the city needs.
// X points east, Y points south, Z points up. Units are metres.
package geom

import "math"

type Vec struct{ X, Y, Z float64 }

func (a Vec) Add(b Vec) Vec             { return Vec{a.X + b.X, a.Y + b.Y, a.Z + b.Z} }
func (a Vec) Sub(b Vec) Vec             { return Vec{a.X - b.X, a.Y - b.Y, a.Z - b.Z} }
func (a Vec) Scale(k float64) Vec       { return Vec{a.X * k, a.Y * k, a.Z * k} }
func (a Vec) Lerp(b Vec, t float64) Vec { return a.Add(b.Sub(a).Scale(t)) }

// Dist is the ground distance, ignoring height.
func (a Vec) Dist(b Vec) float64 { return math.Hypot(a.X-b.X, a.Y-b.Y) }

// Dir is the unit vector for a heading.
func Dir(heading float64) Vec { return Vec{X: math.Cos(heading), Y: math.Sin(heading)} }

// Right is the unit vector pointing to the right of a heading.
func Right(heading float64) Vec { return Vec{X: -math.Sin(heading), Y: math.Cos(heading)} }

// AngleDiff returns b-a wrapped to (-Pi, Pi]. Positive means a right turn.
func AngleDiff(a, b float64) float64 {
	d := math.Mod(b-a, 2*math.Pi)
	if d > math.Pi {
		d -= 2 * math.Pi
	} else if d <= -math.Pi {
		d += 2 * math.Pi
	}
	return d
}

// Path is a polyline that can be sampled by distance along it.
type Path struct {
	Pts []Vec
	cum []float64
}

func NewPath(pts []Vec) Path {
	cum := make([]float64, len(pts))
	for i := 1; i < len(pts); i++ {
		cum[i] = cum[i-1] + pts[i].Dist(pts[i-1])
	}
	return Path{Pts: pts, cum: cum}
}

func (p Path) Len() float64 { return p.cum[len(p.cum)-1] }

func (p Path) segment(s float64) int {
	lo, hi := 0, len(p.cum)-2
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if p.cum[mid] <= s {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// At returns the point at distance s, clamped to the ends.
func (p Path) At(s float64) Vec {
	i := p.segment(s)
	span := p.cum[i+1] - p.cum[i]
	if span <= 0 {
		return p.Pts[i]
	}
	return p.Pts[i].Lerp(p.Pts[i+1], min(1, max(0, (s-p.cum[i])/span)))
}

// Heading returns the direction of travel at distance s.
func (p Path) Heading(s float64) float64 {
	const reach = 1.0 // look slightly ahead and behind so headings turn smoothly
	a, b := p.At(max(0, s-reach)), p.At(min(p.Len(), s+reach))
	return math.Atan2(b.Y-a.Y, b.X-a.X)
}

// Trim cuts a distance off each end.
func (p Path) Trim(start, end float64) Path {
	from, to := start, p.Len()-end
	pts := []Vec{p.At(from)}
	for i, c := range p.cum {
		if c > from+0.01 && c < to-0.01 {
			pts = append(pts, p.Pts[i])
		}
	}
	return NewPath(append(pts, p.At(to)))
}

// Offset shifts the path sideways; positive is to the right of travel.
func (p Path) Offset(d float64) Path {
	pts := make([]Vec, len(p.Pts))
	for i := range p.Pts {
		pts[i] = p.Pts[i].Add(Right(p.Heading(p.cum[i])).Scale(d))
	}
	return NewPath(pts)
}

func (p Path) Reverse() Path {
	pts := make([]Vec, len(p.Pts))
	for i, v := range p.Pts {
		pts[len(pts)-1-i] = v
	}
	return NewPath(pts)
}

// Bezier samples a cubic curve.
func Bezier(a, b, c, d Vec, steps int) Path {
	pts := make([]Vec, steps+1)
	for i := range pts {
		t := float64(i) / float64(steps)
		u := 1 - t
		pts[i] = a.Scale(u * u * u).Add(b.Scale(3 * u * u * t)).Add(c.Scale(3 * u * t * t)).Add(d.Scale(t * t * t))
	}
	return NewPath(pts)
}
