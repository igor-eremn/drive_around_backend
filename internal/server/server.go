// Package server runs the simulation clock and talks to browsers.
package server

import (
	"bufio"
	"encoding/json"
	"log"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	"backend/internal/city"
	"backend/internal/sim"
)

// Speeds the simulation can run at, as multiples of real time.
var speeds = []int{1, 2, 4, 8}

const minFrame = 50 * time.Millisecond

type Server struct {
	sim   *sim.Sim
	city  message // the same for every client, encoded once
	hub   hub
	speed atomic.Int32
}

func New(c *city.City, s *sim.Sim) *Server {
	srv := &Server{sim: s, hub: hub{clients: map[*client]bool{}}}
	srv.city = jsonMessage("city", encodeCity(c, sim.Kinds()))
	srv.speed.Store(1)
	return srv
}

// Run advances the simulation and broadcasts it. It never returns.
func (srv *Server) Run() {
	step := time.Duration(sim.Step * float64(time.Second))
	next := time.Now()
	lastStats := time.Time{}
	for {
		speed := time.Duration(srv.speed.Load())
		wait := max(step/speed, minFrame)
		srv.sim.Advance(int(wait * speed / step))
		srv.hub.broadcast(encodeFrame(srv.sim.Frame()))

		if time.Since(lastStats) >= time.Second {
			lastStats = time.Now()
			srv.hub.broadcast(jsonMessage("stats", srv.sim.Stats()))
			for _, c := range srv.hub.all() {
				srv.sendWatched(c)
			}
		}

		next = next.Add(wait)
		if late := time.Since(next); late > time.Second {
			next = time.Now() // e.g. the laptop slept: don't race to catch up
		}
		time.Sleep(time.Until(next))
	}
}

type state struct {
	Speed        int  `json:"speed"`
	Paused       bool `json:"paused"`
	TrafficAware bool `json:"trafficAware"`
	Cars         int  `json:"cars"`
	MaxCars      int  `json:"maxCars"`
}

func (srv *Server) state() message {
	return jsonMessage("state", state{
		Speed: int(srv.speed.Load()), Paused: srv.sim.Paused(), TrafficAware: srv.sim.TrafficAware(),
		Cars: srv.sim.CarCount(), MaxCars: sim.MaxCars,
	})
}

func (srv *Server) sendWatched(c *client) {
	if detail, ok := srv.sim.Detail(int(c.watch.Load())); ok {
		c.push(jsonMessage("car", detail))
	}
}

// ServeWS handles one browser connection.
func (srv *Server) ServeWS(w http.ResponseWriter, r *http.Request) {
	conn, rw, err := upgrade(w, r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	c := newClient(conn)
	c.push(srv.city)
	c.push(srv.state())
	srv.hub.add(c)
	done := make(chan struct{})
	defer func() {
		srv.hub.remove(c)
		close(done)
		_ = conn.Close()
	}()

	go func() {
		for {
			select {
			case m := <-c.send:
				if writeMessage(conn, m) != nil {
					_ = conn.Close() // unblocks the reader below
					return
				}
			case <-done:
				return
			}
		}
	}()
	srv.read(c, rw.Reader)
}

func (srv *Server) read(c *client, br *bufio.Reader) {
	for {
		m, err := readMessage(br)
		if err != nil {
			return
		}
		switch m.op {
		case opText:
			srv.handle(c, m.payload)
		case opPing:
			c.push(message{op: opPong, payload: m.payload})
		case opClose:
			return
		}
	}
}

// command is any message a browser can send. Value's meaning depends on Type.
type command struct {
	Type  string `json:"type"`
	Value int    `json:"value"`
}

func (srv *Server) handle(c *client, raw []byte) {
	var cmd command
	if err := json.Unmarshal(raw, &cmd); err != nil {
		log.Printf("ignored malformed command: %v", err)
		return
	}
	switch cmd.Type {
	case "watch":
		c.watch.Store(int64(cmd.Value))
		srv.sendWatched(c)
		return
	case "speed":
		if slices.Contains(speeds, cmd.Value) {
			srv.speed.Store(int32(cmd.Value))
		}
	case "paused":
		srv.sim.SetPaused(cmd.Value != 0)
	case "trafficAware":
		srv.sim.SetTrafficAware(cmd.Value != 0)
	case "cars":
		srv.sim.Restart(cmd.Value)
	case "restart":
		srv.sim.Restart(srv.sim.CarCount())
	default:
		log.Printf("ignored unknown command %q", cmd.Type)
		return
	}
	srv.hub.broadcast(srv.state())
}
