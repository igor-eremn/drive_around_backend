package main

import (
	"log"
	"net/http"
	"os"
	"strconv"

	"backend/internal/comms"
)

const defaultTickRateHz = 2 // 1 tick per second

func loadTickRateHz() int {
	raw := os.Getenv("TICK_RATE_HZ")
	if raw == "" {
		return defaultTickRateHz
	}

	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		log.Printf("invalid TICK_RATE_HZ=%q, using default %d", raw, defaultTickRateHz)
		return defaultTickRateHz
	}

	return value
}

func main() {
	hub := comms.NewHub()
	go hub.Run()
	grid, intersections, agents, buildings, parkingSpots := comms.CityMap()
	sim := comms.NewSimulation(grid, agents, intersections, buildings, parkingSpots)
	tickRateHz := loadTickRateHz()
	tickController := comms.NewTickController(tickRateHz)
	go comms.StartTicker(hub, sim, tickController)
	log.Printf("tick system started at %d Hz", tickRateHz)

	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	// WebSocket endpoint for frontend comms context.
	mux.HandleFunc("/ws", comms.ServeWS(hub, sim, tickController))

	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
