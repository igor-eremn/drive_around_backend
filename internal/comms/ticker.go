package comms

import (
	"log"
	"sync"
	"time"
)

type TickPayload struct {
	Tick       uint64 `json:"tick"`
	ServerTime string `json:"serverTime"`
	TickRateHz int    `json:"tickRateHz"`
}

type TickController struct {
	mu      sync.RWMutex
	rateHz  int
	updates chan int
}

func NewTickController(initialRateHz int) *TickController {
	if initialRateHz < 1 {
		initialRateHz = 1
	}
	if initialRateHz > 50 {
		initialRateHz = 50
	}
	return &TickController{
		rateHz:  initialRateHz,
		updates: make(chan int, 1),
	}
}

func (c *TickController) CurrentRateHz() int {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.rateHz
}

func (c *TickController) SetRateHz(rate int) bool {
	if rate < 1 || rate > 50 {
		return false
	}

	c.mu.Lock()
	c.rateHz = rate
	c.mu.Unlock()

	select {
	case c.updates <- rate:
	default:
		select {
		case <-c.updates:
		default:
		}
		c.updates <- rate
	}

	return true
}

// StartTicker runs the simulation tick loop and supports live tick-rate updates.
func StartTicker(hub *Hub, sim *Simulation, controller *TickController) {
	if controller == nil {
		controller = NewTickController(1)
	}

	rateHz := controller.CurrentRateHz()
	ticker := time.NewTicker(time.Second / time.Duration(rateHz))
	defer ticker.Stop()

	for {
		select {
		case nextRate := <-controller.updates:
			ticker.Stop()
			ticker = time.NewTicker(time.Second / time.Duration(nextRate))
			rateHz = nextRate
			log.Printf("tick rate updated to %d Hz", rateHz)
		case t := <-ticker.C:
			var tick uint64
			var agents []Agent
			var lights []LightState
			var routes []RouteUpdate
			if sim != nil {
				tick, agents, lights, routes = sim.Step()
			}
			if err := hub.BroadcastJSON("server.tick", TickPayload{
				Tick:       tick,
				ServerTime: t.UTC().Format(time.RFC3339Nano),
				TickRateHz: rateHz,
			}); err != nil {
				log.Printf("failed to broadcast tick: %v", err)
			}
			if sim != nil {
				if err := hub.BroadcastJSON("agents.update", agents); err != nil {
					log.Printf("failed to broadcast agents.update: %v", err)
				}
				// coordmap.update is intentionally not broadcast per tick: at
				// 200x200 it dwarfs every other payload and the frontend does
				// not consume it (coordmap.init is still served on request).
				if err := hub.BroadcastJSON("lights.update", lights); err != nil {
					log.Printf("failed to broadcast lights.update: %v", err)
				}
				// Sparse: only non-empty when an agent started a new trip
				// this tick, so this is cheap even at high tick rates.
				if len(routes) > 0 {
					if err := hub.BroadcastJSON("agent.route.update", routes); err != nil {
						log.Printf("failed to broadcast agent.route.update: %v", err)
					}
				}
			}
		}
	}
}
