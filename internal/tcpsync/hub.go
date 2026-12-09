// Package tcpsync pushes reading-progress events to a user's other sessions.
//
// Framing: TCP is a byte stream, so each message is one JSON object ending in '\n'.
package tcpsync

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"sync"
	"time"
)

// Message is every line exchanged on the connection.
type Message struct {
	Type    string `json:"type"`              // auth, auth_ok, error, progress_updated
	Token   string `json:"token,omitempty"`   // auth
	Session string `json:"session,omitempty"` // auth_ok
	MangaID string `json:"manga_id,omitempty"`
	Chapter int32  `json:"chapter"`
	Status  string `json:"status,omitempty"`
	Version int64  `json:"version,omitempty"`
}

type session struct {
	userID int64
	conn   net.Conn
	out    chan Message // only the writer goroutine writes to conn after auth
}

// Hub tracks authenticated sessions.
type Hub struct {
	verify   func(token string) (int64, error)
	mu       sync.Mutex
	sessions map[string]*session
}

// New creates a Hub that authenticates clients with verify.
func New(verify func(string) (int64, error)) *Hub {
	return &Hub{verify: verify, sessions: map[string]*session{}}
}

// Serve accepts connections until the listener is closed.
func (h *Hub) Serve(lis net.Listener) error {
	for {
		conn, err := lis.Accept()
		if errors.Is(err, net.ErrClosed) {
			return nil
		}
		if err != nil {
			return err
		}
		go h.handle(conn)
	}
}

// Publish sends m to every session of userID except the one that made the change.
func (h *Hub) Publish(userID int64, origin string, m Message) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, s := range h.sessions {
		if s.userID != userID || id == origin {
			continue
		}
		select {
		case s.out <- m:
		default: // never block the HTTP request on a slow client
			log.Printf("tcp: dropping slow session %s", id)
			s.conn.Close()
		}
	}
}

func (h *Hub) handle(conn net.Conn) {
	defer conn.Close()
	// The first line must authenticate, within a time and size limit.
	conn.SetDeadline(time.Now().Add(5 * time.Second))
	line, err := bufio.NewReader(io.LimitReader(conn, 4096)).ReadBytes('\n')
	if err != nil {
		return
	}
	var auth Message
	var userID int64
	if json.Unmarshal(line, &auth) != nil || auth.Type != "auth" {
		err = errors.New("auth required")
	} else {
		userID, err = h.verify(auth.Token)
	}
	if err != nil {
		json.NewEncoder(conn).Encode(Message{Type: "error", Status: "unauthorized"})
		return
	}
	conn.SetDeadline(time.Time{})

	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return
	}
	id := hex.EncodeToString(raw)
	s := &session{userID: userID, conn: conn, out: make(chan Message, 16)}
	s.out <- Message{Type: "auth_ok", Session: id}
	h.mu.Lock()
	h.sessions[id] = s
	h.mu.Unlock()

	done := make(chan struct{})
	go func() {
		enc := json.NewEncoder(conn) // Encode appends the '\n' delimiter
		for {
			select {
			case m := <-s.out:
				conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
				if enc.Encode(m) != nil {
					conn.Close()
					return
				}
			case <-done:
				return
			}
		}
	}()

	// Clients send nothing more. Reading detects the disconnect.
	io.Copy(io.Discard, conn)
	h.mu.Lock()
	delete(h.sessions, id)
	h.mu.Unlock()
	close(done)
}
