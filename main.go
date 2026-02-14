package main

import (
	"log"
	"net/http"

	"backend/internal/comms"
)

func main() {
	hub := comms.NewHub()
	go hub.Run()

	mux := http.NewServeMux()

	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})

	// WebSocket endpoint for frontend comms context.
	mux.HandleFunc("/ws", comms.ServeWS(hub))

	log.Println("listening on :8080")
	log.Fatal(http.ListenAndServe(":8080", mux))
}
