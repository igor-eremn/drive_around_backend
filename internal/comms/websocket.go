package comms

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
)

const (
	wsText  = 0x1
	wsClose = 0x8
	wsPing  = 0x9
	wsPong  = 0xA
)

// ServeWS upgrades an HTTP request to WebSocket and wires it into the Hub.
func ServeWS(hub *Hub, sim *Simulation, tickController *TickController) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		conn, rw, err := upgradeToWebSocket(w, r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		client := &Client{send: make(chan []byte, 16)}
		hub.Register(client)

		go writeLoop(conn, rw.Writer, hub, client)
		readLoop(conn, rw.Reader, hub, client, sim, tickController)
	}
}

func readLoop(conn net.Conn, br *bufio.Reader, hub *Hub, client *Client, sim *Simulation, tickController *TickController) {
	defer func() {
		hub.Unregister(client)
		_ = conn.Close()
	}()

	for {
		opcode, payload, err := readFrame(br)
		if err != nil {
			return
		}

		switch opcode {
		case wsText:
			msgType, data, ok := parseMessage(payload)
			if !ok {
				continue
			}

			// Frontend asks for initial map after socket is open.
			if msgType == "grid.request" {
				grid := TestGrid()
				agents := InitialAgents()
				coordMap := BuildCoordMap(grid, agents)
				if sim != nil {
					grid, agents, coordMap = sim.Snapshot()
				}

				_ = enqueueJSON(client, "simulation.init", buildSimulationState(sim, tickController))
				_ = enqueueJSON(client, "grid.init", grid)
				_ = enqueueJSON(client, "agents.init", agents)
				_ = enqueueJSON(client, "coordmap.init", coordMap)
				if sim != nil {
					_ = enqueueJSON(client, "lights.init", sim.LightsSnapshot())
					_ = enqueueJSON(client, "buildings.init", sim.Buildings())
					_ = enqueueJSON(client, "agent.route.init", sim.RoutesSnapshot())
				}
				continue
			}

			if msgType == "simulation.set_tick_rate" {
				if tickController == nil {
					continue
				}

				nextRate, ok := parseTickRatePayload(data)
				if !ok {
					_ = enqueueJSON(client, "simulation.error", map[string]string{
						"message": "invalid tick rate payload",
					})
					continue
				}

				if !tickController.SetRateHz(nextRate) {
					_ = enqueueJSON(client, "simulation.error", map[string]string{
						"message": "tick rate out of range (1..50)",
					})
					continue
				}

				_ = hub.BroadcastJSON("simulation.init", buildSimulationState(sim, tickController))
				continue
			}

			if msgType == "simulation.pause" {
				if sim != nil {
					sim.Pause()
				}
				_ = hub.BroadcastJSON("simulation.init", buildSimulationState(sim, tickController))
				continue
			}

			if msgType == "simulation.resume" {
				if sim != nil {
					sim.Resume()
				}
				_ = hub.BroadcastJSON("simulation.init", buildSimulationState(sim, tickController))
				continue
			}

			if msgType == "simulation.restart" {
				if sim != nil {
					_, agents, coordMap := sim.Restart()
					_ = hub.BroadcastJSON("agents.update", agents)
					_ = hub.BroadcastJSON("coordmap.update", coordMap)
				}
				_ = hub.BroadcastJSON("simulation.init", buildSimulationState(sim, tickController))
				continue
			}

			if msgType == "ping" {
				_ = enqueueJSON(client, "server.pong", map[string]string{"message": "pong"})
			}
		case wsClose:
			return
		}
	}
}

func buildSimulationState(sim *Simulation, tickController *TickController) map[string]interface{} {
	state := map[string]interface{}{
		"tickRateHz": 1,
		"paused":     false,
	}
	if tickController != nil {
		state["tickRateHz"] = tickController.CurrentRateHz()
	}
	if sim != nil {
		state["paused"] = sim.IsPaused()
	}
	return state
}

func writeLoop(conn net.Conn, bw *bufio.Writer, hub *Hub, client *Client) {
	defer func() {
		hub.Unregister(client)
		_ = conn.Close()
	}()

	for payload := range client.send {
		if err := writeFrame(bw, wsText, payload); err != nil {
			return
		}
	}
}

func upgradeToWebSocket(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.ReadWriter, error) {
	if !headerContainsToken(r.Header, "Connection", "Upgrade") {
		return nil, nil, errors.New("missing Connection: Upgrade")
	}
	if !headerContainsToken(r.Header, "Upgrade", "websocket") {
		return nil, nil, errors.New("missing Upgrade: websocket")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		return nil, nil, errors.New("unsupported websocket version")
	}

	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		return nil, nil, errors.New("missing Sec-WebSocket-Key")
	}

	hj, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("server does not support connection hijacking")
	}

	conn, rw, err := hj.Hijack()
	if err != nil {
		return nil, nil, fmt.Errorf("failed to hijack connection: %w", err)
	}

	accept := computeAcceptKey(key)
	response := fmt.Sprintf(
		"HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n",
		accept,
	)
	if _, err := rw.WriteString(response); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	if err := rw.Flush(); err != nil {
		_ = conn.Close()
		return nil, nil, err
	}

	return conn, rw, nil
}

func computeAcceptKey(clientKey string) string {
	const magic = "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"
	sum := sha1.Sum([]byte(clientKey + magic))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func readFrame(br *bufio.Reader) (byte, []byte, error) {
	b1, err := br.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	b2, err := br.ReadByte()
	if err != nil {
		return 0, nil, err
	}

	opcode := b1 & 0x0F
	masked := (b2 & 0x80) != 0
	// Browser clients must mask frames by WebSocket spec.
	if !masked {
		return 0, nil, errors.New("client frame is not masked")
	}

	payloadLen, err := readPayloadLength(br, b2&0x7F)
	if err != nil {
		return 0, nil, err
	}

	maskKey := make([]byte, 4)
	if _, err := io.ReadFull(br, maskKey); err != nil {
		return 0, nil, err
	}

	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(br, payload); err != nil {
		return 0, nil, err
	}

	for i := 0; i < len(payload); i++ {
		payload[i] ^= maskKey[i%4]
	}

	return opcode, payload, nil
}

func readPayloadLength(br *bufio.Reader, sizeCode byte) (int, error) {
	switch sizeCode {
	case 126:
		var n uint16
		if err := binary.Read(br, binary.BigEndian, &n); err != nil {
			return 0, err
		}
		return int(n), nil
	case 127:
		var n uint64
		if err := binary.Read(br, binary.BigEndian, &n); err != nil {
			return 0, err
		}
		if n > 1<<31-1 {
			return 0, errors.New("payload too large")
		}
		return int(n), nil
	default:
		return int(sizeCode), nil
	}
}

func writeFrame(bw *bufio.Writer, opcode byte, payload []byte) error {
	first := byte(0x80) | opcode // FIN + opcode
	if err := bw.WriteByte(first); err != nil {
		return err
	}

	size := len(payload)
	switch {
	case size <= 125:
		if err := bw.WriteByte(byte(size)); err != nil {
			return err
		}
	case size <= 65535:
		if err := bw.WriteByte(126); err != nil {
			return err
		}
		if err := binary.Write(bw, binary.BigEndian, uint16(size)); err != nil {
			return err
		}
	default:
		if err := bw.WriteByte(127); err != nil {
			return err
		}
		if err := binary.Write(bw, binary.BigEndian, uint64(size)); err != nil {
			return err
		}
	}

	if _, err := bw.Write(payload); err != nil {
		return err
	}
	return bw.Flush()
}

func headerContainsToken(h http.Header, key string, token string) bool {
	values := h.Values(key)
	for _, v := range values {
		parts := strings.Split(v, ",")
		for _, p := range parts {
			if strings.EqualFold(strings.TrimSpace(p), token) {
				return true
			}
		}
	}
	return false
}

func parseMessage(payload []byte) (string, json.RawMessage, bool) {
	trimmed := strings.TrimSpace(string(payload))
	if trimmed == "" {
		return "", nil, false
	}

	// Allow both raw text and JSON envelopes while iterating quickly.
	if trimmed[0] != '{' {
		return trimmed, nil, true
	}

	var env struct {
		Type string          `json:"type"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(payload, &env); err != nil {
		return "", nil, false
	}
	msgType := strings.TrimSpace(env.Type)
	return msgType, env.Data, msgType != ""
}

func parseTickRatePayload(raw json.RawMessage) (int, bool) {
	if len(raw) == 0 {
		return 0, false
	}

	var payload struct {
		TickRateHz int `json:"tickRateHz"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return 0, false
	}
	return payload.TickRateHz, true
}

func enqueueJSON(client *Client, msgType string, data interface{}) error {
	raw, err := json.Marshal(Envelope{
		Type: msgType,
		Data: data,
	})
	if err != nil {
		return err
	}

	select {
	case client.send <- raw:
		return nil
	default:
		return errors.New("client send queue is full")
	}
}
