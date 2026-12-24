// Package city builds the static world: the road network and everything
// standing between the roads. Nothing in it changes after Build returns.
package city

import (
	"cmp"
	"math"
	"slices"

	"backend/internal/geom"
)

type Class int

const (
	Street Class = iota // one lane each way, curb parking
	Avenue
	Boulevard
	Ring
	Highway
	Ramp
)

func (c Class) String() string {
	return [...]string{"street", "avenue", "boulevard", "ring", "highway", "ramp"}[c]
}

// classSpec is what every road of a class shares.
type classSpec struct {
	lanes   int // each way
	median  float64
	speed   float64 // m/s
	parking bool
}

var classes = map[Class]classSpec{
	Street:    {lanes: 1, speed: 11, parking: true},
	Avenue:    {lanes: 2, speed: 14},
	Boulevard: {lanes: 3, median: 4, speed: 16},
	Ring:      {lanes: 2, median: 2, speed: 17},
	Highway:   {lanes: 2, median: 2, speed: 31},
	Ramp:      {lanes: 1, speed: 17},
}

const (
	LaneWidth    = 3.4
	ParkingWidth = 2.6
	shoulder     = 0.6
	spotLength   = 7.5
	BusLength    = 11.0
)

// Turn is a movement through a junction.
type Turn int

const (
	Straight Turn = iota
	Left
	Right
)

type NodeKind int

const (
	Crossing    NodeKind = iota
	Interchange          // highway split or join: every lane continues in its own lane
)

type Node struct {
	ID     int
	Kind   NodeKind
	Pos    geom.Vec
	Radius float64
	Signal bool
	// Outline is the asphalt of the junction, with rounded curbs.
	Outline []geom.Vec
	in      []int // links
	out     []int

	connectors []int
}

// Road is the physical carriageway between two nodes. Center is trimmed to
// where the junctions begin.
type Road struct {
	ID        int
	Name      string
	Class     Class
	A, B      int
	Fwd, Back int
	Median    float64
	Parking   bool
	Center    geom.Path
}

// HalfWidth is the distance from the center line to the curb.
func (r Road) HalfWidth() float64 {
	w := r.Median/2 + float64(max(r.Fwd, r.Back))*LaneWidth + shoulder
	if r.Back == 0 {
		w = float64(r.Fwd)*LaneWidth/2 + shoulder
	}
	if r.Parking {
		w += ParkingWidth
	}
	return w
}

// Link is one direction of a road; routes are lists of links.
type Link struct {
	ID       int
	Road     int
	From, To int
	Lanes    []int // innermost first
	Length   float64
	Speed    float64
	Next     []int
}

// Lane is a drivable path: either part of a link, or a connector that carries
// cars across a junction.
type Lane struct {
	ID    int
	Link  int // -1 for connectors
	Index int
	Path  geom.Path
	Speed float64

	Connectors []int // out of a link lane

	// Connectors only.
	From, To  int // lanes
	Node      int
	Phase     int // signal phase that lets it go
	Turn      Turn
	Conflicts []int // connectors whose path crosses or joins this one
	YieldTo   []int // the conflicts that have priority over it
}

// Spot is a curbside parking place next to a link's outer lane.
type Spot struct {
	Lane int
	S    float64 // where a parked car's front bumper sits
	Bus  bool    // a bus stop, in a bay cut into the sidewalk
}

type Network struct {
	Nodes []Node
	Roads []Road
	Links []Link
	Lanes []Lane
	Spots []Spot
}

// ConnectorsAt lists every path through a junction.
func (n *Network) ConnectorsAt(node int) []int { return n.Nodes[node].connectors }

func (n *Network) addNode(kind NodeKind, pos geom.Vec) int {
	n.Nodes = append(n.Nodes, Node{ID: len(n.Nodes), Kind: kind, Pos: pos})
	return len(n.Nodes) - 1
}

func (n *Network) addRoad(name string, class Class, a, b int, center geom.Path) *Road {
	spec := classes[class]
	n.Roads = append(n.Roads, Road{
		ID: len(n.Roads), Name: name, Class: class, A: a, B: b,
		Fwd: spec.lanes, Back: spec.lanes, Median: spec.median, Parking: spec.parking, Center: center,
	})
	return &n.Roads[len(n.Roads)-1]
}

// connect turns the drawn roads into links, lanes, connectors and spots.
func (n *Network) connect() {
	n.sizeNodes()
	for i := range n.Roads {
		r := &n.Roads[i]
		r.Center = r.Center.Trim(n.Nodes[r.A].Radius, n.Nodes[r.B].Radius)
		n.addLink(*r, r.A, r.B, r.Center, r.Fwd)
		if r.Back > 0 {
			n.addLink(*r, r.B, r.A, r.Center.Reverse(), r.Back)
		}
	}
	for i := range n.Nodes {
		if n.Nodes[i].Kind == Interchange {
			n.joinHighway(n.Nodes[i])
		} else {
			n.joinCrossing(&n.Nodes[i])
		}
	}
	n.findConflicts()
	n.outlineNodes()
}

// SpotPose is the curbside center and heading of a parking place.
func (n *Network) SpotPose(s Spot) (geom.Vec, float64) {
	path, center := n.Lanes[s.Lane].Path, s.S-2.6
	if s.Bus {
		center = s.S - BusLength/2
	}
	heading := path.Heading(center)
	return path.At(center).Add(geom.Right(heading).Scale(LaneWidth/2 + ParkingWidth/2)), heading
}

// outlineNodes joins the edges of the roads around each junction.
func (n *Network) outlineNodes() {
	type arm struct {
		angle       float64  // seen from the junction
		out         geom.Vec // direction away from the junction
		left, right geom.Vec // road edges, seen looking out
	}
	arms := make([][]arm, len(n.Nodes))
	for _, r := range n.Roads {
		for _, end := range []struct {
			node int
			path geom.Path
		}{{r.A, r.Center}, {r.B, r.Center.Reverse()}} {
			p, heading := end.path.At(0), end.path.Heading(0)
			side := geom.Right(heading).Scale(r.HalfWidth())
			out := p.Sub(n.Nodes[end.node].Pos)
			arms[end.node] = append(arms[end.node], arm{
				math.Atan2(out.Y, out.X), geom.Dir(heading), p.Sub(side), p.Add(side),
			})
		}
	}
	for i := range n.Nodes {
		around := arms[i]
		slices.SortFunc(around, func(a, b arm) int { return cmp.Compare(a.angle, b.angle) })
		for k, a := range around {
			b := around[(k+1)%len(around)]
			outline := append(n.Nodes[i].Outline, a.left, a.right)
			// Round the curb toward the next road, bending at the point where
			// the two edges would meet.
			corner := a.right.Lerp(b.left, 0.5)
			if cross := a.out.X*b.out.Y - a.out.Y*b.out.X; math.Abs(cross) > 0.3 {
				gap := b.left.Sub(a.right)
				corner = a.right.Add(a.out.Scale((gap.X*b.out.Y - gap.Y*b.out.X) / cross))
			}
			for step := 1; step < 6; step++ {
				t := float64(step) / 6
				outline = append(outline, a.right.Lerp(corner, t).Lerp(corner.Lerp(b.left, t), t))
			}
			n.Nodes[i].Outline = outline
		}
	}
}

func (n *Network) sizeNodes() {
	arms := make([]int, len(n.Nodes))
	for _, r := range n.Roads {
		for _, id := range []int{r.A, r.B} {
			arms[id]++
			n.Nodes[id].Radius = max(n.Nodes[id].Radius, r.HalfWidth()+6)
		}
	}
	for i := range n.Nodes {
		node := &n.Nodes[i]
		if node.Kind == Interchange {
			node.Radius = 3
		}
		node.Signal = node.Kind == Crossing && arms[i] >= 3
	}
}

func (n *Network) addLink(r Road, from, to int, center geom.Path, lanes int) {
	spec := classes[r.Class]
	link := Link{ID: len(n.Links), Road: r.ID, From: from, To: to, Length: center.Len(), Speed: spec.speed}
	for i := range lanes {
		offset := r.Median/2 + (float64(i)+0.5)*LaneWidth
		if r.Back == 0 {
			offset = (float64(i) - float64(lanes-1)/2) * LaneWidth
		}
		n.Lanes = append(n.Lanes, Lane{
			ID: len(n.Lanes), Link: link.ID, Index: i, Path: center.Offset(offset), Speed: spec.speed,
		})
		link.Lanes = append(link.Lanes, len(n.Lanes)-1)
	}
	if r.Parking {
		outer := n.Lanes[len(n.Lanes)-1]
		for s := 16.0; s < outer.Path.Len()-12; s += spotLength {
			n.Spots = append(n.Spots, Spot{Lane: outer.ID, S: s})
		}
	}
	n.Links = append(n.Links, link)
	n.Nodes[from].out = append(n.Nodes[from].out, link.ID)
	n.Nodes[to].in = append(n.Nodes[to].in, link.ID)
}

func (n *Network) arrival(link int) float64 {
	p := n.Lanes[n.Links[link].Lanes[0]].Path
	return p.Heading(p.Len())
}

func (n *Network) departure(link int) float64 {
	return n.Lanes[n.Links[link].Lanes[0]].Path.Heading(0)
}

func (n *Network) addConnector(node, from, to, phase int, turn Turn, speed float64) {
	a, b := n.Lanes[from].Path, n.Lanes[to].Path
	start, end := a.At(a.Len()), b.At(0)
	pull := start.Dist(end) * 0.4
	if turn != Straight {
		pull = start.Dist(end) * 0.52
	}
	path := geom.Bezier(start, start.Add(geom.Dir(a.Heading(a.Len())).Scale(pull)),
		end.Sub(geom.Dir(b.Heading(0)).Scale(pull)), end, 16)

	id := len(n.Lanes)
	n.Lanes = append(n.Lanes, Lane{
		ID: id, Link: -1, Path: path, Speed: speed,
		From: from, To: to, Node: node, Phase: phase, Turn: turn,
	})
	n.Lanes[from].Connectors = append(n.Lanes[from].Connectors, id)
	n.Nodes[node].connectors = append(n.Nodes[node].connectors, id)

	in, out := &n.Links[n.Lanes[from].Link], n.Lanes[to].Link
	for _, next := range in.Next {
		if next == out {
			return
		}
	}
	in.Next = append(in.Next, out)
}

// joinCrossing gives every lane its movements, like painted lane arrows.
func (n *Network) joinCrossing(node *Node) {
	if len(node.in) == 0 {
		return
	}
	axis := n.arrival(node.in[0])
	for _, inID := range node.in {
		in := n.Links[inID]
		heading := n.arrival(inID)
		phase := 0
		if math.Abs(math.Sin(geom.AngleDiff(axis, heading))) > math.Sqrt2/2 {
			phase = 1
		}

		exits := map[Turn]int{}
		for _, outID := range node.out {
			if n.Links[outID].Road == in.Road {
				continue // no U-turns
			}
			diff := geom.AngleDiff(heading, n.departure(outID))
			switch {
			case math.Abs(diff) < math.Pi/4:
				exits[Straight] = outID
			case diff < 0:
				exits[Left] = outID
			default:
				exits[Right] = outID
			}
		}

		for _, turn := range []Turn{Straight, Left, Right} {
			outID, ok := exits[turn]
			if !ok {
				continue
			}
			out := n.Links[outID]
			for i, lane := range in.Lanes {
				if !laneServes(turn, i, len(in.Lanes), exits) {
					continue
				}
				target := min(i, len(out.Lanes)-1)
				speed := min(in.Speed, out.Speed)
				switch turn {
				case Left:
					speed = 8
				case Right:
					target = max(0, len(out.Lanes)-len(in.Lanes)+i)
					speed = 6.5
				}
				n.addConnector(node.ID, lane, out.Lanes[target], phase, turn, speed)
			}
		}
	}
}

func laneServes(turn Turn, i, lanes int, exits map[Turn]int) bool {
	_, straight := exits[Straight]
	_, left := exits[Left]
	if len(exits) == 1 {
		return true
	}
	switch turn {
	case Left:
		return i == 0 || (!straight && i < lanes/2)
	case Right:
		return i == lanes-1 || (!straight && i >= max(1, lanes/2))
	default:
		return lanes < 3 || !left || i > 0 // wide roads keep a left-turn lane
	}
}

// joinHighway continues every highway lane straight on. The outer lane exists
// only between an entry and the next exit, so ramps never cut across traffic.
func (n *Network) joinHighway(node Node) {
	for _, inID := range node.in {
		in := n.Links[inID]
		for _, outID := range node.out {
			out := n.Links[outID]
			if out.Road == in.Road || math.Abs(geom.AngleDiff(n.arrival(inID), n.departure(outID))) > math.Pi/2 {
				continue
			}
			fromRamp := n.Roads[in.Road].Class == Ramp
			toRamp := n.Roads[out.Road].Class == Ramp
			switch {
			case fromRamp && toRamp:
			case fromRamp:
				n.addConnector(node.ID, in.Lanes[0], out.Lanes[len(out.Lanes)-1], 0, Straight, in.Speed)
			case toRamp:
				n.addConnector(node.ID, in.Lanes[len(in.Lanes)-1], out.Lanes[0], 0, Straight, out.Speed)
			default:
				for i := range min(len(in.Lanes), len(out.Lanes)) {
					n.addConnector(node.ID, in.Lanes[i], out.Lanes[i], 0, Straight, in.Speed)
				}
			}
		}
	}
}

func (n *Network) findConflicts() {
	for _, node := range n.Nodes {
		if node.Kind == Interchange {
			continue
		}
		connectors := node.connectors
		for _, a := range connectors {
			for _, b := range connectors {
				la, lb := &n.Lanes[a], n.Lanes[b]
				if la.From == lb.From || !(la.To == lb.To || pathsTouch(la.Path, lb.Path)) {
					continue
				}
				la.Conflicts = append(la.Conflicts, b)
				if la.Turn == Left && lb.Turn != Left && la.Phase == lb.Phase {
					la.YieldTo = append(la.YieldTo, b)
				}
			}
		}
	}
}

func pathsTouch(a, b geom.Path) bool {
	const carWidth = 2.5
	for s := 0.0; s <= a.Len(); s++ {
		p := a.At(s)
		for t := 0.0; t <= b.Len(); t++ {
			if p.Dist(b.At(t)) < carWidth {
				return true
			}
		}
	}
	return false
}
