// Package udpnotify sends best-effort new-chapter alerts to subscribed clients.
//
// Framing: one JSON object per datagram. UDP gives no delivery guarantee, so a
// lost alert is simply lost. Subscriptions expire unless the client renews them.
package udpnotify

import (
	"encoding/json"
	"errors"
	"log"
	"net"
	"sync"
	"time"
)

// Message is every datagram exchanged.
type Message struct {
	Type    string `json:"type"` // subscribe, unsubscribe, subscribed, unsubscribed, error, new_chapter
	Token   string `json:"token,omitempty"`
	MangaID string `json:"manga_id,omitempty"`
	Chapter int32  `json:"chapter,omitempty"`
}

type subscriber struct {
	addr *net.UDPAddr
	seen time.Time
}

// Hub records subscriber return addresses and broadcasts alerts.
type Hub struct {
	verify func(token string) (int64, error)
	ttl    time.Duration
	mu     sync.Mutex
	conn   *net.UDPConn
	subs   map[string]subscriber // key: return address
}

// New creates a Hub. Subscriptions older than ttl are dropped.
func New(verify func(string) (int64, error), ttl time.Duration) *Hub {
	return &Hub{verify: verify, ttl: ttl, subs: map[string]subscriber{}}
}

// Serve reads datagrams until conn is closed.
func (h *Hub) Serve(conn *net.UDPConn) error {
	h.mu.Lock()
	h.conn = conn
	h.mu.Unlock()
	buf := make([]byte, 2048)
	for {
		n, addr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if errors.Is(err, net.ErrClosed) {
				return nil
			}
			continue // e.g. a stray ICMP error from an earlier send
		}
		h.handle(buf[:n], addr)
	}
}

func (h *Hub) reply(addr *net.UDPAddr, m Message) {
	raw, _ := json.Marshal(m)
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn != nil {
		conn.WriteToUDP(raw, addr)
	}
}

func (h *Hub) handle(data []byte, addr *net.UDPAddr) {
	var m Message
	if json.Unmarshal(data, &m) != nil || (m.Type != "subscribe" && m.Type != "unsubscribe") {
		return
	}
	if _, err := h.verify(m.Token); err != nil {
		h.reply(addr, Message{Type: "error"})
		return
	}
	h.mu.Lock()
	if m.Type == "subscribe" {
		h.subs[addr.String()] = subscriber{addr: addr, seen: time.Now()}
	} else {
		delete(h.subs, addr.String())
	}
	h.mu.Unlock()
	h.reply(addr, Message{Type: m.Type + "d"})
}

// Broadcast sends m to every live subscriber and returns how many sends succeeded.
// A failing receiver never stops the others or the server.
func (h *Hub) Broadcast(m Message) int {
	raw, _ := json.Marshal(m)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.conn == nil {
		return 0
	}
	sent := 0
	for key, s := range h.subs {
		if time.Since(s.seen) > h.ttl {
			delete(h.subs, key)
			continue
		}
		if _, err := h.conn.WriteToUDP(raw, s.addr); err != nil {
			log.Printf("udp: send to %s failed: %v", key, err)
			continue
		}
		sent++
	}
	return sent
}
