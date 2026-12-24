package city

import (
	"fmt"
	"testing"

	"backend/internal/geom"
)

func TestEveryLaneLeadsSomewhere(t *testing.T) {
	c := Build()
	for _, l := range c.Links {
		if len(l.Next) == 0 {
			t.Errorf("link %d on %s has no way out", l.ID, c.Roads[l.Road].Name)
		}
		for _, id := range l.Lanes {
			if len(c.Lanes[id].Connectors) == 0 {
				t.Errorf("lane %d of link %d on %s is a dead end", c.Lanes[id].Index, l.ID, c.Roads[l.Road].Name)
			}
		}
		if l.Length < 30 {
			t.Errorf("link %d on %s is only %.0f m long", l.ID, c.Roads[l.Road].Name, l.Length)
		}
	}
}

func TestEveryLinkIsReachable(t *testing.T) {
	c := Build()
	for start := range c.Links {
		seen := map[int]bool{start: true}
		queue := []int{start}
		for len(queue) > 0 {
			next := c.Links[queue[0]].Next
			queue = queue[1:]
			for _, id := range next {
				if !seen[id] {
					seen[id] = true
					queue = append(queue, id)
				}
			}
		}
		if len(seen) != len(c.Links) {
			t.Fatalf("from link %d only %d of %d links are reachable", start, len(seen), len(c.Links))
		}
	}
}

func TestConnectorsJoinTheirLanes(t *testing.T) {
	c := Build()
	for _, l := range c.Lanes {
		if l.Link >= 0 {
			continue
		}
		from, to := c.Lanes[l.From].Path, c.Lanes[l.To].Path
		if d := l.Path.At(0).Dist(from.At(from.Len())); d > 0.1 {
			t.Errorf("connector %d starts %.1f m from its lane", l.ID, d)
		}
		if d := l.Path.At(l.Path.Len()).Dist(to.At(0)); d > 0.1 {
			t.Errorf("connector %d ends %.1f m from its lane", l.ID, d)
		}
		if turn := geom.AngleDiff(from.Heading(from.Len()), to.Heading(0)); turn > 2.4 || turn < -2.4 {
			t.Errorf("connector %d turns %.1f rad", l.ID, turn)
		}
	}
}

func TestExpresswayClearsTheStreets(t *testing.T) {
	c := Build()
	for _, h := range c.Roads {
		if h.Class != Highway {
			continue
		}
		for _, r := range c.Roads {
			if r.Class == Highway || r.Class == Ramp {
				continue
			}
			for s := 0.0; s < h.Center.Len(); s += 4 {
				p := h.Center.At(s)
				for u := 0.0; u < r.Center.Len(); u += 4 {
					if p.Dist(r.Center.At(u)) < 5 && p.Z < 5 {
						t.Fatalf("%s passes under the expressway where it is only %.1f m high", r.Name, p.Z)
					}
				}
			}
		}
	}
}

func TestBuildingsStayOffTheRoads(t *testing.T) {
	c := Build()
	if len(c.Buildings) < 500 {
		t.Fatalf("only %d buildings", len(c.Buildings))
	}
	for i, b := range c.Buildings {
		for _, sx := range []float64{-0.5, 0, 0.5} {
			for _, sy := range []float64{-0.5, 0, 0.5} {
				p := b.Pos.Add(geom.Dir(b.Angle).Scale(sx * b.W)).Add(geom.Right(b.Angle).Scale(sy * b.D))
				for _, l := range c.Lanes {
					if l.Link < 0 {
						continue
					}
					if l.Path.At(0).Dist(p) > l.Path.Len()+20 {
						continue
					}
					for s := 0.0; s < l.Path.Len(); s += 5 {
						if l.Path.At(s).Dist(p) < 2 {
							t.Fatalf("building %d stands on lane %d", i, l.ID)
						}
					}
				}
			}
		}
	}
	t.Logf("%d nodes, %d links, %d lanes, %d spots, %d buildings", len(c.Nodes), len(c.Links), len(c.Lanes), len(c.Spots), len(c.Buildings))
}

// Pedestrians walk 3.3 m in from the curb, so the sidewalk must stay clear.
func TestBuildingsAndLandmarksLeaveTheSidewalkClear(t *testing.T) {
	c := Build()
	clear := func(what string, p geom.Vec, need float64) {
		for _, r := range c.Roads {
			if r.Class == Highway || r.Class == Ramp {
				continue
			}
			for s := 0.0; s < r.Center.Len(); s += 2 {
				if gap := r.Center.At(s).Dist(p) - r.HalfWidth(); gap < need {
					t.Fatalf("%s is %.1f m from the curb of %s", what, gap, r.Name)
				}
			}
		}
	}
	for i, b := range c.Buildings {
		for _, u := range []float64{-0.5, 0, 0.5} {
			front := b.Pos.Add(geom.Dir(b.Angle).Scale(u * b.W)).Add(geom.Right(b.Angle).Scale(-0.5 * b.D))
			clear(fmt.Sprintf("building %d", i), front, 3.8)
		}
	}
	kinds := map[LandmarkKind]bool{}
	for _, l := range c.Landmarks {
		kinds[l.Kind] = true
		if l.Kind == Stadium {
			// An oval, 108 by 86 m.
			for _, side := range []float64{-1, 1} {
				clear("stadium", l.Pos.Add(geom.Dir(l.Angle).Scale(side*54)), 3.8)
				clear("stadium", l.Pos.Add(geom.Right(l.Angle).Scale(side*43)), 3.8)
			}
			continue
		}
		clear(string(l.Kind), l.Pos, l.Radius)
	}
	if len(kinds) != 5 {
		t.Errorf("only %d kinds of landmark", len(kinds))
	}
}
