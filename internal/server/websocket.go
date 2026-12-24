package server

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

// A minimal WebSocket (RFC 6455) server side: single-frame messages only,
// which is all browsers send for payloads this small.

const (
	opText   = 0x1
	opBinary = 0x2
	opClose  = 0x8
	opPing   = 0x9
	opPong   = 0xA

	maxClientFrame = 4096
	writeTimeout   = 10 * time.Second
)

type message struct {
	op      byte
	payload []byte
}

func upgrade(w http.ResponseWriter, r *http.Request) (net.Conn, *bufio.ReadWriter, error) {
	if !headerHas(r.Header, "Connection", "Upgrade") || !headerHas(r.Header, "Upgrade", "websocket") {
		return nil, nil, errors.New("not a websocket request")
	}
	if r.Header.Get("Sec-WebSocket-Version") != "13" {
		return nil, nil, errors.New("unsupported websocket version")
	}
	key := strings.TrimSpace(r.Header.Get("Sec-WebSocket-Key"))
	if key == "" {
		return nil, nil, errors.New("missing Sec-WebSocket-Key")
	}
	hijacker, ok := w.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("connection can't be upgraded")
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return nil, nil, err
	}
	_, err = fmt.Fprintf(rw, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: %s\r\n\r\n", acceptKey(key))
	if err == nil {
		err = rw.Flush()
	}
	if err != nil {
		_ = conn.Close()
		return nil, nil, err
	}
	return conn, rw, nil
}

func acceptKey(key string) string {
	sum := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func readMessage(br *bufio.Reader) (message, error) {
	var head [2]byte
	if _, err := io.ReadFull(br, head[:]); err != nil {
		return message{}, err
	}
	if head[1]&0x80 == 0 {
		return message{}, errors.New("client frame is not masked")
	}
	size := int(head[1] & 0x7F)
	switch size {
	case 126:
		var n uint16
		if err := binary.Read(br, binary.BigEndian, &n); err != nil {
			return message{}, err
		}
		size = int(n)
	case 127:
		return message{}, errors.New("client frame is too large")
	}
	if size > maxClientFrame {
		return message{}, errors.New("client frame is too large")
	}
	body := make([]byte, 4+size)
	if _, err := io.ReadFull(br, body); err != nil {
		return message{}, err
	}
	mask, payload := body[:4], body[4:]
	for i := range payload {
		payload[i] ^= mask[i%4]
	}
	return message{op: head[0] & 0x0F, payload: payload}, nil
}

func writeMessage(conn net.Conn, m message) error {
	head := []byte{0x80 | m.op}
	switch size := len(m.payload); {
	case size <= 125:
		head = append(head, byte(size))
	case size <= 65535:
		head = binary.BigEndian.AppendUint16(append(head, 126), uint16(size))
	default:
		head = binary.BigEndian.AppendUint64(append(head, 127), uint64(size))
	}
	_ = conn.SetWriteDeadline(time.Now().Add(writeTimeout))
	buffers := net.Buffers{head, m.payload}
	_, err := buffers.WriteTo(conn)
	return err
}

func headerHas(h http.Header, key, token string) bool {
	for _, value := range h.Values(key) {
		for part := range strings.SplitSeq(value, ",") {
			if strings.EqualFold(strings.TrimSpace(part), token) {
				return true
			}
		}
	}
	return false
}
