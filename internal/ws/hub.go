// Package ws implements room-based chat over WebSocket.
//
// Design: the Hub owns the room membership. Every client has exactly one
// writer goroutine (gorilla/websocket allows one concurrent writer) and the
// server, not the client, decides who may speak in which room.
package ws

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

const (
	maxRooms      = 5
	maxTextBytes  = 1000
	writeWait     = 5 * time.Second
	pongWait      = 60 * time.Second
	pingEvery     = 25 * time.Second
	sendQueueSize = 32
)

var roomPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// Message is every JSON frame exchanged.
// Client -> server: join, leave, chat. Server -> client: joined, left, chat, system, error.
type Message struct {
	Type string `json:"type"`
	Room string `json:"room,omitempty"`
	User string `json:"user,omitempty"`
	Text string `json:"text,omitempty"`
	Time int64  `json:"time,omitempty"`
}

type client struct {
	hub   *Hub
	conn  *websocket.Conn
	user  string
	send  chan Message
	done  chan struct{}
	once  sync.Once
	rooms map[string]bool // guarded by hub.mu
}

// Hub tracks rooms and their members.
type Hub struct {
	mu    sync.Mutex
	rooms map[string]map[*client]bool
}

// New creates an empty Hub.
func New() *Hub { return &Hub{rooms: map[string]map[*client]bool{}} }

// Members returns how many clients are in a room.
func (h *Hub) Members(room string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.rooms[room])
}

// ServeConn runs one client until it disconnects, then removes it from every room.
func (h *Hub) ServeConn(conn *websocket.Conn, user string) {
	c := &client{hub: h, conn: conn, user: user, send: make(chan Message, sendQueueSize),
		done: make(chan struct{}), rooms: map[string]bool{}}
	go c.writeLoop()
	c.readLoop()
	h.remove(c)
}

func (c *client) close() {
	c.once.Do(func() {
		close(c.done)
		c.conn.Close()
	})
}

// enqueue never blocks: a client that cannot keep up is disconnected.
func (c *client) enqueue(m Message) {
	select {
	case c.send <- m:
	default:
		c.close()
	}
}

func (c *client) writeLoop() {
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	defer c.close()
	for {
		select {
		case m := <-c.send:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if c.conn.WriteJSON(m) != nil {
				return
			}
		case <-tick.C:
			c.conn.SetWriteDeadline(time.Now().Add(writeWait))
			if c.conn.WriteMessage(websocket.PingMessage, nil) != nil {
				return
			}
		case <-c.done:
			return
		}
	}
}

func (c *client) readLoop() {
	defer c.close()
	c.conn.SetReadLimit(4096)
	c.conn.SetReadDeadline(time.Now().Add(pongWait))
	c.conn.SetPongHandler(func(string) error {
		return c.conn.SetReadDeadline(time.Now().Add(pongWait))
	})
	for {
		var m Message
		if err := c.conn.ReadJSON(&m); err != nil {
			var syn *json.SyntaxError
			var typ *json.UnmarshalTypeError
			if errors.As(err, &syn) || errors.As(err, &typ) {
				c.enqueue(Message{Type: "error", Text: "invalid message"}) // client mistake, keep going
				continue
			}
			return // network error, close, timeout or oversized frame
		}
		c.conn.SetReadDeadline(time.Now().Add(pongWait))
		c.hub.handle(c, m)
	}
}

func (h *Hub) handle(c *client, m Message) {
	switch m.Type {
	case "join":
		h.join(c, m.Room)
	case "leave":
		h.leave(c, m.Room)
	case "chat":
		h.chat(c, m.Room, m.Text)
	default:
		c.enqueue(Message{Type: "error", Text: "unknown message type"})
	}
}

func (h *Hub) join(c *client, room string) {
	if !roomPattern.MatchString(room) {
		c.enqueue(Message{Type: "error", Text: "room must be 1-32 characters: a-z, 0-9, -"})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.rooms[room] {
		return
	}
	if len(c.rooms) >= maxRooms {
		c.enqueue(Message{Type: "error", Text: "too many rooms"})
		return
	}
	if h.rooms[room] == nil {
		h.rooms[room] = map[*client]bool{}
	}
	h.rooms[room][c] = true
	c.rooms[room] = true
	c.enqueue(Message{Type: "joined", Room: room})
	h.broadcastLocked(room, Message{Type: "system", Room: room, Text: c.user + " joined"})
}

func (h *Hub) leave(c *client, room string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !c.rooms[room] {
		return
	}
	h.dropLocked(c, room)
	c.enqueue(Message{Type: "left", Room: room})
}

func (h *Hub) chat(c *client, room, text string) {
	text = strings.TrimSpace(text)
	if text == "" || len(text) > maxTextBytes {
		c.enqueue(Message{Type: "error", Text: "message must be 1-1000 bytes"})
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !c.rooms[room] { // membership is enforced here, not trusted from the client
		c.enqueue(Message{Type: "error", Room: room, Text: "join the room first"})
		return
	}
	h.broadcastLocked(room, Message{Type: "chat", Room: room, User: c.user, Text: text, Time: time.Now().Unix()})
}

// remove cleans up after a disconnect.
func (h *Hub) remove(c *client) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for room := range c.rooms {
		h.dropLocked(c, room)
	}
}

func (h *Hub) dropLocked(c *client, room string) {
	delete(h.rooms[room], c)
	delete(c.rooms, room)
	if len(h.rooms[room]) == 0 {
		delete(h.rooms, room)
		return
	}
	h.broadcastLocked(room, Message{Type: "system", Room: room, Text: c.user + " left"})
}

func (h *Hub) broadcastLocked(room string, m Message) {
	for member := range h.rooms[room] {
		member.enqueue(m)
	}
}
