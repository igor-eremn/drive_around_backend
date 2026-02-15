package comms

import (
	"log"
	"time"
)

type TickPayload struct {
	Tick       uint64 `json:"tick"`
	ServerTime string `json:"serverTime"`
	TickRateHz int    `json:"tickRateHz"`
}

// StartTicker broadcasts a server tick at a fixed rate.
// This is the first step for simulation/game-loop style updates.
func StartTicker(hub *Hub, tickRateHz int) {
	if tickRateHz <= 0 {
		log.Printf("invalid tick rate %d, falling back to 1 Hz", tickRateHz)
		tickRateHz = 1
	}

	interval := time.Second / time.Duration(tickRateHz)
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	var tick uint64
	for t := range ticker.C {
		tick++
		if err := hub.BroadcastJSON("server.tick", TickPayload{
			Tick:       tick,
			ServerTime: t.UTC().Format(time.RFC3339Nano),
			TickRateHz: tickRateHz,
		}); err != nil {
			log.Printf("failed to broadcast tick: %v", err)
		}
	}
}
