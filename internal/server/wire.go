package server

import (
	"encoding/binary"
	"math"

	"backend/internal/city"
	"backend/internal/geom"
	"backend/internal/sim"
)

// The static city is sent once as JSON. Points are flat [x, y, z, ...] lists.

type wireCity struct {
	River     wireRiver      `json:"river"`
	Junctions []wireJunction `json:"junctions"`
	Roads     []wireRoad     `json:"roads"`
	Links     []wireLink     `json:"links"`
	Areas     []wireArea     `json:"areas"`
	Buildings [][7]float64   `json:"buildings"` // x, y, w, d, angle, floors, style
	Landmarks []wireLandmark `json:"landmarks"`
	Stops     [][3]float64   `json:"stops"` // bus stops: x, y, heading
	Spots     [][3]float64   `json:"spots"` // x, y, heading
	Kinds     []int          `json:"kinds"` // vehicle kind by car id, up to MaxCars
}

type wireRiver struct {
	Path  []float64 `json:"path"`
	Width float64   `json:"width"`
}

type wireJunction struct {
	ID      int       `json:"id"`
	Outline []float64 `json:"outline"`
	Signal  bool      `json:"signal"`
}

type wireRoad struct {
	Name      string    `json:"name"`
	Class     string    `json:"class"`
	Path      []float64 `json:"path"`
	HalfWidth float64   `json:"halfWidth"`
	Median    float64   `json:"median"`
	Fwd       int       `json:"fwd"`
	Back      int       `json:"back"`
	Parking   bool      `json:"parking"`
}

// wireLink is one direction of travel, for stop lines, signals and the
// traffic overlay.
type wireLink struct {
	Road  int       `json:"road"`
	Node  int       `json:"node"` // junction it leads to
	Phase int       `json:"phase"`
	Path  []float64 `json:"path"` // middle of its lanes
	Width float64   `json:"width"`
	// Turns each lane allows, innermost first: 1 left, 2 straight, 4 right.
	Turns []int `json:"turns"`
}

type wireLandmark struct {
	Kind   city.LandmarkKind `json:"kind"`
	X      float64           `json:"x"`
	Y      float64           `json:"y"`
	Angle  float64           `json:"angle"`
	Radius float64           `json:"radius"`
}

type wireArea struct {
	Kind    city.AreaKind `json:"kind"`
	Outline []float64     `json:"outline"`
}

func round(v float64) float64 { return math.Round(v*100) / 100 }

func flat(pts []geom.Vec) []float64 {
	out := make([]float64, 0, len(pts)*3)
	for _, p := range pts {
		out = append(out, round(p.X), round(p.Y), round(p.Z))
	}
	return out
}

func encodeCity(c *city.City, kinds []sim.Kind) wireCity {
	w := wireCity{River: wireRiver{flat(c.River.Pts), c.RiverWidth}}
	for _, k := range kinds { // a []uint8 would be encoded as base64
		w.Kinds = append(w.Kinds, int(k))
	}
	for _, n := range c.Nodes {
		w.Junctions = append(w.Junctions, wireJunction{n.ID, flat(n.Outline), n.Signal})
	}
	for _, r := range c.Roads {
		w.Roads = append(w.Roads, wireRoad{
			Name: r.Name, Class: r.Class.String(), Path: flat(r.Center.Pts), HalfWidth: round(r.HalfWidth()),
			Median: r.Median, Fwd: r.Fwd, Back: r.Back, Parking: r.Parking,
		})
	}
	for _, l := range c.Links {
		first, last := c.Lanes[l.Lanes[0]], c.Lanes[l.Lanes[len(l.Lanes)-1]]
		middle := make([]geom.Vec, 0, len(first.Path.Pts))
		for i := range first.Path.Pts {
			middle = append(middle, first.Path.Pts[i].Lerp(last.Path.Pts[i], 0.5))
		}
		phase := 0
		if len(first.Connectors) > 0 {
			phase = c.Lanes[first.Connectors[0]].Phase
		}
		w.Links = append(w.Links, wireLink{l.Road, l.To, phase, flat(middle), float64(len(l.Lanes)) * city.LaneWidth, turns(c, l)})
	}
	for _, a := range c.Areas {
		w.Areas = append(w.Areas, wireArea{a.Kind, flat(a.Outline)})
	}
	for _, b := range c.Buildings {
		w.Buildings = append(w.Buildings, [7]float64{
			round(b.Pos.X), round(b.Pos.Y), round(b.W), round(b.D), round(b.Angle), float64(b.Floors), float64(b.Style),
		})
	}
	for _, s := range c.Spots {
		pos, heading := c.SpotPose(s)
		place := [3]float64{round(pos.X), round(pos.Y), round(heading)}
		if s.Bus {
			w.Stops = append(w.Stops, place)
		} else {
			w.Spots = append(w.Spots, place)
		}
	}
	for _, l := range c.Landmarks {
		w.Landmarks = append(w.Landmarks, wireLandmark{l.Kind, round(l.Pos.X), round(l.Pos.Y), round(l.Angle), l.Radius})
	}
	return w
}

func turns(c *city.City, l city.Link) []int {
	bit := map[city.Turn]int{city.Left: 1, city.Straight: 2, city.Right: 4}
	out := make([]int, len(l.Lanes))
	for i, lane := range l.Lanes {
		for _, id := range c.Lanes[lane].Connectors {
			out[i] |= bit[c.Lanes[id].Turn]
		}
	}
	return out
}

// Everything that moves is sent as one small binary frame, little-endian:
//
//	u32 step
//	u16 junctions, u16 cars
//	u8  future: 0 as it is, 1 changed
//	u8  per junction: phase<<2 | light
//	8 bytes per car: i16 x, i16 y (4 cm), u8 z (5 cm), u16 heading, u8 flags
const (
	carBytes    = 13
	heightScale = 1000.0
)

func encodeFrame(future int, f sim.Frame) message {
	b := make([]byte, 0, 9+len(f.Lights)+carBytes*len(f.Cars))
	b = binary.LittleEndian.AppendUint32(b, uint32(f.Step))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(f.Lights)))
	b = binary.LittleEndian.AppendUint16(b, uint16(len(f.Cars)))
	b = append(b, byte(future))
	for _, l := range f.Lights {
		b = append(b, byte(l.Phase)<<2|byte(l.Light))
	}
	for _, c := range f.Cars {
		turn := c.Heading / (2 * math.Pi)
		turn -= math.Floor(turn)
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(c.Pos.X)))
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(float32(c.Pos.Y)))
		b = binary.LittleEndian.AppendUint16(b, uint16(math.Round(max(0, c.Pos.Z)*heightScale)))
		b = binary.LittleEndian.AppendUint16(b, uint16(int(turn*65536)))
		b = append(b, byte(c.Flags))
	}
	return message{op: opBinary, payload: b}
}
