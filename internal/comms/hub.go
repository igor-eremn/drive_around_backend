package comms

import "encoding/json"

// TileType mirrors the frontend enum, so payloads map 1:1.
type TileType string

const (
	TileRoad         TileType = "road"
	TileHouse        TileType = "house"
	TileEmpty        TileType = "empty"
	TileIntersection TileType = "intersection"
	TileWater        TileType = "water"
	TileParking      TileType = "parking"
	TilePark         TileType = "park" // grass + trees, purely decorative
)

type Tile struct {
	Type TileType `json:"type"`
	Dir  RoadDir  `json:"dir,omitempty"`
	// Bridge marks a road tile that crosses water (rendered with railings).
	Bridge bool `json:"bridge,omitempty"`
	// Ramp is an optional fork: cars on this tile sometimes leave their lane
	// toward this direction (highway exits / entries).
	Ramp RoadDir `json:"ramp,omitempty"`
	// Highway marks tiles where fast cars may take two steps per tick.
	Highway bool `json:"highway,omitempty"`
}

type RoadDir string

const (
	RoadNone RoadDir = ""
	RoadN    RoadDir = "N"
	RoadS    RoadDir = "S"
	RoadE    RoadDir = "E"
	RoadW    RoadDir = "W"
	RoadNE   RoadDir = "NE"
	RoadNW   RoadDir = "NW"
	RoadSE   RoadDir = "SE"
	RoadSW   RoadDir = "SW"
)

type Grid struct {
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Tiles  [][]Tile `json:"tiles"`
}

// AgentState is a car's place in the drive/park trip cycle.
type AgentState string

const (
	AgentDriving AgentState = "driving"
	AgentParking AgentState = "parking"
)

type Agent struct {
	ID string `json:"id"`
	X  int    `json:"x"`
	Y  int    `json:"y"`
	// Tiles per tick on highway tiles (1 = normal, 2 = fast).
	Speed int `json:"speed,omitempty"`

	State AgentState `json:"state,omitempty"`
	// 0..1 while State == AgentParking; omitted while driving.
	ParkProgress float64 `json:"parkProgress,omitempty"`

	PrevX int `json:"-"`
	PrevY int `json:"-"`

	// Remaining fine-grained cell path to the current destination
	// (a parking spot). Computed once per trip by A*.
	Path []cell `json:"-"`
	// Trip destination (the reserved parking spot) while driving.
	Dest cell `json:"-"`
	// Consecutive ticks a driving agent failed to move (replan trigger).
	BlockedTicks int `json:"-"`

	ParkTicksLeft  int `json:"-"`
	ParkTotalTicks int `json:"-"`
}

type Envelope struct {
	Type string      `json:"type"`
	Data interface{} `json:"data"`
}

type Client struct {
	send chan []byte
}

type Hub struct {
	register   chan *Client
	unregister chan *Client
	broadcast  chan []byte
	clients    map[*Client]struct{}
}

func NewHub() *Hub {
	return &Hub{
		register:   make(chan *Client),
		unregister: make(chan *Client),
		broadcast:  make(chan []byte, 32),
		clients:    make(map[*Client]struct{}),
	}
}

func (h *Hub) Run() {
	for {
		select {
		case c := <-h.register:
			h.clients[c] = struct{}{}
		case c := <-h.unregister:
			if _, ok := h.clients[c]; ok {
				delete(h.clients, c)
				close(c.send)
			}
		case payload := <-h.broadcast:
			for c := range h.clients {
				select {
				case c.send <- payload:
				default:
					// Drop slow clients to keep the hub healthy.
					delete(h.clients, c)
					close(c.send)
				}
			}
		}
	}
}

func (h *Hub) Register(c *Client) {
	h.register <- c
}

func (h *Hub) Unregister(c *Client) {
	h.unregister <- c
}

func (h *Hub) BroadcastJSON(msgType string, data interface{}) error {
	raw, err := json.Marshal(Envelope{
		Type: msgType,
		Data: data,
	})
	if err != nil {
		return err
	}
	h.broadcast <- raw
	return nil
}

// TestGrid mirrors frontend/src/store/test_road.ts for local testing.
func TestGrid() Grid {
	// raw1 := [][]TileType{
	// 	{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
	// 	{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
	// 	{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
	// }

	// raw2 := [][]TileType{
	// 	{"road", "road", "road", "road", "road", "road", "road", "road", "road", "road", "road"},
	// 	{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road"},
	// 	{"road", "road", "road", "road", "road", "road", "road", "road", "road", "empty", "road"},
	// 	{"road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "road", "road", "road", "road", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "empty", "empty", "empty", "road", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "empty", "road", "empty", "road", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "empty", "road", "road", "road", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "empty", "empty", "empty", "empty", "empty", "road", "empty", "road"},
	// 	{"road", "empty", "road", "road", "road", "road", "road", "road", "road", "empty", "road"},
	// 	{"road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road"},
	// }

	// raw3 := [][]TileType{
	// 	{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
	// 	{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "road", "empty"},
	// 	{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
	// 	{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
	// }

	// Code map:
	// 0 = empty, 1 = N, 2 = NE, 3 = E, 4 = SE, 5 = S, 6 = SW, 7 = W, 8 = NW
	// 20x20 grid:
	// - outer lane clockwise
	// - inner lane counter-clockwise
	// - one-tile empty border

	width := 20
	height := 20

	grid20x20 := make([][]int, height)
	for y := 0; y < height; y++ {
		grid20x20[y] = make([]int, width)
	}

	// Code map:
	// 0 = empty, 1 = N, 2 = NE, 3 = E, 4 = SE, 5 = S, 6 = SW, 7 = W, 8 = NW

	// === Outer lane (clockwise), rectangle on [1..18] ===
	// Top edge: (1,2..17) = E, corners at (1,1)=NE and (1,18)=SE
	grid20x20[1][1] = 6 // SW (W -> S)
	for x := 2; x <= 17; x++ {
		grid20x20[1][x] = 7 // W
	}
	grid20x20[1][18] = 8 // NW (N -> W)

	// y=2 eastbound, corners at (2,2)=NE and (2,17)=SE
	grid20x20[2][2] = 2 // NE (N -> E)
	for x := 3; x <= 16; x++ {
		grid20x20[2][x] = 3 // E
	}
	grid20x20[2][17] = 4 // SE (E -> S)

	// --- Right edge ---
	// x=18 northbound (outer), from y=2..17
	for y := 2; y <= 17; y++ {
		grid20x20[y][18] = 1 // N
	}
	// x=17 southbound (inner), from y=3..16 (corners handled separately)
	for y := 3; y <= 16; y++ {
		grid20x20[y][17] = 5 // S
	}

	// --- Bottom edge ---
	// y=18 eastbound, corners at (18,1)=SE and (18,18)=NE
	grid20x20[18][1] = 4 // SE (S -> E)
	for x := 2; x <= 17; x++ {
		grid20x20[18][x] = 3 // E
	}
	grid20x20[18][18] = 2 // NE (E -> N)

	// y=17 westbound, corners at (17,2)=NW and (17,17)=SW
	grid20x20[17][2] = 8 // NW (W -> N)
	for x := 3; x <= 16; x++ {
		grid20x20[17][x] = 7 // W
	}
	grid20x20[17][17] = 6 // SW (S -> W)

	// --- Left edge ---
	// x=1 southbound (outer), from y=2..17
	for y := 2; y <= 17; y++ {
		grid20x20[y][1] = 5 // S
	}
	// x=2 northbound (inner), from y=3..16 (corners handled separately)
	for y := 3; y <= 16; y++ {
		grid20x20[y][2] = 1 // N
	}

	// Convert codes -> Tiles
	tiles := make([][]Tile, height)
	for y := 0; y < height; y++ {
		tiles[y] = make([]Tile, width)
		for x := 0; x < width; x++ {
			tiles[y][x] = tileFromCode(grid20x20[y][x])
		}
	}

	return Grid{Width: width, Height: height, Tiles: tiles}
}

func tileFromCode(code int) Tile {
	switch code {
	case 0:
		return Tile{Type: TileEmpty}
	case 1:
		return Tile{Type: TileRoad, Dir: RoadN}
	case 2:
		return Tile{Type: TileRoad, Dir: RoadNE}
	case 3:
		return Tile{Type: TileRoad, Dir: RoadE}
	case 4:
		return Tile{Type: TileRoad, Dir: RoadSE}
	case 5:
		return Tile{Type: TileRoad, Dir: RoadS}
	case 6:
		return Tile{Type: TileRoad, Dir: RoadSW}
	case 7:
		return Tile{Type: TileRoad, Dir: RoadW}
	case 8:
		return Tile{Type: TileRoad, Dir: RoadNW}
	default:
		return Tile{Type: TileEmpty}
	}
}

func roadDirPtr(dir RoadDir) *RoadDir {
	d := dir
	return &d
}

// InitialAgents keeps the current backend-owned agent list.
// For now we run a single agent at coordinate (1,1).
func InitialAgents() []Agent {
	return []Agent{
		// Outer lane (counter-clockwise): top row, going West
		{ID: "agent-1", X: 7, Y: 1},
		{ID: "agent-2", X: 11, Y: 1},
		{ID: "agent-3", X: 15, Y: 1},
		// Inner lane (clockwise): top row, going East
		{ID: "agent-4", X: 5, Y: 2},
		{ID: "agent-5", X: 9, Y: 2},
		{ID: "agent-6", X: 13, Y: 2},
	}
}
