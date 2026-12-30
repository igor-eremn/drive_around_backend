// Package server runs the simulation clock and talks to browsers.
package server

import (
	"bufio"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"backend/internal/city"
	"backend/internal/learn"
	"backend/internal/sim"
)

// Speeds the simulation can run at, as multiples of real time.
var speeds = []int{1, 2, 4, 8}

const minFrame = 50 * time.Millisecond

type Server struct {
	mu     sync.Mutex // guards the futures, and keeps both on the same step
	sim    *sim.Sim
	other  *sim.Sim // the changed future, or nil
	change change

	city  message // the same for every client, encoded once
	hub   hub
	speed atomic.Int32
}

// change is what sets the other future apart.
type change struct {
	Kind  string `json:"kind"`  // "close" or "lights"
	Value int    `json:"value"` // a link of the closed street, or 1 for learned lights and 0 for the timer
	Step  int    `json:"step"`  // when the futures split
	Trips int    `json:"trips"` // finished until then

	Waited float64 `json:"waited"` // seconds, on those trips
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
		srv.mu.Lock()
		futures := srv.futures()
		for i, s := range futures {
			s.Advance(int(wait * speed / step))
			srv.hub.broadcast(encodeFrame(i, s.Frame()))
		}
		srv.mu.Unlock()

		if time.Since(lastStats) >= time.Second {
			lastStats = time.Now()
			for i, s := range futures {
				srv.hub.broadcast(jsonMessage("stats", inFuture[sim.Stats]{i, s.Stats()}))
			}
			for _, c := range srv.hub.all() {
				sendWatched(c, futures)
			}
		}

		next = next.Add(wait)
		if late := time.Since(next); late > time.Second {
			next = time.Now() // e.g. the laptop slept: don't race to catch up
		}
		time.Sleep(time.Until(next))
	}
}

// futures lists the simulations now running: the city as it is, then the
// changed one if there is one. Callers hold the lock.
func (srv *Server) futures() []*sim.Sim {
	if srv.other == nil {
		return []*sim.Sim{srv.sim}
	}
	return []*sim.Sim{srv.sim, srv.other}
}

// inFuture says which future something is about.
type inFuture[T any] struct {
	Future int `json:"future"`
	About  T   `json:"about"`
}

type state struct {
	Speed      int     `json:"speed"`
	Paused     bool    `json:"paused"`
	Navigation int     `json:"navigation"` // percent of drivers
	Learned    bool    `json:"learned"`    // a trained network runs the lights, not the timer
	Cars       int     `json:"cars"`
	MaxCars    int     `json:"maxCars"`
	Split      *change `json:"split"` // null while there is one future
}

func (srv *Server) state() message {
	var split *change
	if srv.other != nil {
		split = &srv.change
	}
	return jsonMessage("state", state{
		Speed: int(srv.speed.Load()), Paused: srv.sim.Paused(), Navigation: srv.sim.Navigation(), Learned: srv.sim.LearnedLights(),
		Cars: srv.sim.CarCount(), MaxCars: sim.MaxCars, Split: split,
	})
}

func sendWatched(c *client, futures []*sim.Sim) {
	for i, s := range futures {
		if detail, ok := s.Detail(int(c.watch.Load())); ok {
			c.push(jsonMessage("car", inFuture[sim.Detail]{i, detail}))
		}
		if junction, ok := s.Junction(int(c.light.Load())); ok {
			c.push(jsonMessage("junction", inFuture[sim.Junction]{i, junction}))
		}
	}
}

// split starts a second future with one thing changed.
func (srv *Server) split(kind string, value int) error {
	other := srv.sim.Clone()
	switch kind {
	case "close":
		if err := other.ScheduleClosure(value, false, 0, 0); err != nil {
			return err
		}
	case "lights":
		if err := setLights(other, value); err != nil {
			return err
		}
	}
	stats := srv.sim.Stats()
	srv.other, srv.change = other, change{kind, value, srv.sim.Frame().Step, stats.Trips, stats.Waited}
	return nil
}

// setLights hands the lights to the timer (0) or to the trained network (1).
func setLights(s *sim.Sim, value int) error {
	switch value {
	case 0:
		s.SetController(sim.DefaultTimer)
	case 1:
		s.SetController(sim.Learned{Net: learn.Trained()})
	default:
		return fmt.Errorf("no lights number %d", value)
	}
	return nil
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
	srv.mu.Lock()
	c.push(srv.state())
	srv.mu.Unlock()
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

	// Only for "close".
	Whole   bool `json:"whole"`
	After   int  `json:"after"`   // seconds until it starts
	Lasting int  `json:"lasting"` // seconds, or 0 until it is reopened
}

func clampSeconds(n int) int { return max(0, min(n, 24*60*60)) }

func (srv *Server) handle(c *client, raw []byte) {
	var cmd command
	if err := json.Unmarshal(raw, &cmd); err != nil {
		log.Printf("ignored malformed command: %v", err)
		return
	}
	srv.mu.Lock()
	defer srv.mu.Unlock()
	switch cmd.Type {
	case "watch":
		c.watch.Store(int64(cmd.Value))
		sendWatched(c, srv.futures())
		return
	case "watchLight":
		c.light.Store(int64(cmd.Value))
		sendWatched(c, srv.futures())
		return
	case "splitClose":
		if err := srv.split("close", cmd.Value); err != nil {
			c.push(jsonMessage("notice", err.Error()))
			return
		}
	case "splitLights":
		if err := srv.split("lights", cmd.Value); err != nil {
			log.Printf("ignored: %v", err)
			return
		}
	case "lights":
		if err := setLights(srv.sim, cmd.Value); err != nil {
			log.Printf("ignored: %v", err)
			return
		}
		srv.other = nil
	case "keep": // go on with one future: 0 as it was, 1 changed
		if cmd.Value == 1 && srv.other != nil {
			srv.sim = srv.other
		}
		srv.other = nil
	case "close", "reopen":
		srv.other = nil
		var err error
		if cmd.Type == "close" {
			err = srv.sim.ScheduleClosure(cmd.Value, cmd.Whole, clampSeconds(cmd.After), clampSeconds(cmd.Lasting))
		} else {
			err = srv.sim.Reopen(cmd.Value)
		}
		if err != nil {
			c.push(jsonMessage("notice", err.Error()))
			return
		}
		srv.hub.broadcast(jsonMessage("stats", inFuture[sim.Stats]{0, srv.sim.Stats()}))
	case "speed":
		if slices.Contains(speeds, cmd.Value) {
			srv.speed.Store(int32(cmd.Value))
		}
	case "paused":
		for _, s := range srv.futures() {
			s.SetPaused(cmd.Value != 0)
		}
	case "navigation":
		srv.other = nil
		srv.sim.SetNavigation(cmd.Value)
	case "cars":
		srv.other = nil
		srv.sim.Restart(cmd.Value)
	case "restart":
		srv.other = nil
		srv.sim.Restart(srv.sim.CarCount())
	default:
		log.Printf("ignored unknown command %q", cmd.Type)
		return
	}
	srv.hub.broadcast(srv.state())
}
