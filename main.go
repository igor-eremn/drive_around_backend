package main

import (
	"log"
	"math"
	"net/http"
	"os"
	"strconv"

	"backend/internal/city"
	"backend/internal/server"
	"backend/internal/sim"
)

const defaultCars = 2000

// setting reads a whole number from 1 to most, or returns the usual one.
func setting(name string, usual, most int) int {
	raw := os.Getenv(name)
	if raw == "" {
		return usual
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > most {
		log.Printf("invalid %s=%q (1 to %d), using %d", name, raw, most, usual)
		return usual
	}
	return n
}

func main() {
	world := city.Build()
	srv := server.New(world, sim.New(world, setting("CARS", defaultCars, sim.MaxCars), uint64(setting("SEED", 1, math.MaxInt32))))
	go srv.Run()

	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	http.HandleFunc("/ws", srv.ServeWS)

	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
