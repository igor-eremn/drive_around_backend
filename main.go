package main

import (
	"log"
	"net/http"
	"os"
	"strconv"

	"backend/internal/city"
	"backend/internal/server"
	"backend/internal/sim"
)

const defaultCars = 1000

func carCount() int {
	raw := os.Getenv("CARS")
	if raw == "" {
		return defaultCars
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 1 || n > sim.MaxCars {
		log.Printf("invalid CARS=%q (1 to %d), using %d", raw, sim.MaxCars, defaultCars)
		return defaultCars
	}
	return n
}

func main() {
	world := city.Build()
	srv := server.New(world, sim.New(world, carCount()))
	go srv.Run()

	http.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	http.HandleFunc("/ws", srv.ServeWS)

	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", nil))
}
