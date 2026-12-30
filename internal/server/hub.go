package server

import (
	"encoding/json"
	"log"
	"net"
	"sync"
	"sync/atomic"
)

// client is one open browser tab.
type client struct {
	conn  net.Conn
	send  chan message
	watch atomic.Int64 // car this tab follows, or -1
	light atomic.Int64 // junction this tab looks at, or -1
}

func newClient(conn net.Conn) *client {
	c := &client{conn: conn, send: make(chan message, 64)}
	c.watch.Store(-1)
	c.light.Store(-1)
	return c
}

// push queues a message. A tab too slow to keep up is disconnected; it
// reconnects by itself and starts from the current state.
func (c *client) push(m message) {
	select {
	case c.send <- m:
	default:
		_ = c.conn.Close()
	}
}

type hub struct {
	mu      sync.Mutex
	clients map[*client]bool
}

func (h *hub) add(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.clients[c] = true
}

func (h *hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.clients, c)
}

func (h *hub) all() []*client {
	h.mu.Lock()
	defer h.mu.Unlock()
	list := make([]*client, 0, len(h.clients))
	for c := range h.clients {
		list = append(list, c)
	}
	return list
}

func (h *hub) broadcast(m message) {
	for _, c := range h.all() {
		c.push(m)
	}
}

func jsonMessage(kind string, data any) message {
	raw, err := json.Marshal(struct {
		Type string `json:"type"`
		Data any    `json:"data"`
	}{kind, data})
	if err != nil {
		log.Panicf("encode %s: %v", kind, err) // our own types always encode
	}
	return message{op: opText, payload: raw}
}
