package comms

import "encoding/json"

// TileType mirrors the frontend enum, so payloads map 1:1.
type TileType string

const (
	TileRoad  TileType = "road"
	TileHouse TileType = "house"
	TileEmpty TileType = "empty"
)

type Tile struct {
	Type TileType `json:"type"`
}

type Direction string

const (
	DirUp    Direction = "up"
	DirRight Direction = "right"
	DirDown  Direction = "down"
	DirLeft  Direction = "left"
)

type Grid struct {
	Width  int      `json:"width"`
	Height int      `json:"height"`
	Tiles  [][]Tile `json:"tiles"`
}

type Agent struct {
	ID  string    `json:"id"`
	X   int       `json:"x"`
	Y   int       `json:"y"`
	Dir Direction `json:"dir"`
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
	raw1 := [][]TileType{
		{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
		{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "empty", "empty", "empty", "road", "empty", "empty", "empty", "road", "empty"},
		{"empty", "road", "road", "road", "road", "road", "road", "road", "road", "road", "empty"},
		{"empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty", "empty"},
	}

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

	grid := [][]TileType(raw1)

	tiles := make([][]Tile, len(grid))
	for y := range grid {
		tiles[y] = make([]Tile, len(grid[y]))
		for x := range grid[y] {
			tiles[y][x] = Tile{Type: grid[y][x]}
		}
	}

	return Grid{
		Width:  len(grid[0]),
		Height: len(grid),
		Tiles:  tiles,
	}
}

// InitialAgents keeps the current backend-owned agent list.
// For now we run a single agent at coordinate (1,1).
func InitialAgents() []Agent {
	return []Agent{
		{ID: "agent-1", X: 1, Y: 1, Dir: DirRight},
	}
}
