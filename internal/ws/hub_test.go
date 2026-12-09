package ws

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

func TestChatRooms(t *testing.T) {
	hub := New()
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err == nil {
			hub.ServeConn(conn, r.URL.Query().Get("u"))
		}
	}))
	defer srv.Close()

	// A read timeout is a permanent error in gorilla, so each connection is read by
	// one goroutine into a channel and "expect nothing" checks time out on the channel.
	type peer struct {
		conn *websocket.Conn
		ch   chan Message
	}
	dial := func(user string) *peer {
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/?u="+user, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		p := &peer{conn: c, ch: make(chan Message, 64)}
		go func() {
			for {
				var m Message
				if c.ReadJSON(&m) != nil {
					return
				}
				p.ch <- m
			}
		}()
		return p
	}
	read := func(p *peer) (Message, error) {
		select {
		case m := <-p.ch:
			return m, nil
		case <-time.After(300 * time.Millisecond):
			return Message{}, errors.New("timeout")
		}
	}
	// next skips system frames.
	next := func(p *peer) (Message, error) {
		for {
			m, err := read(p)
			if err != nil || m.Type != "system" {
				return m, err
			}
		}
	}
	join := func(p *peer, room string) {
		p.conn.WriteJSON(Message{Type: "join", Room: room})
		if m, err := read(p); err != nil || m.Type != "joined" {
			t.Fatalf("join %s: %+v %v", room, m, err)
		}
	}

	alice, bob, charlie := dial("alice"), dial("bob"), dial("charlie")
	join(alice, "general")
	join(bob, "general")
	join(charlie, "spoilers")

	alice.conn.WriteJSON(Message{Type: "chat", Room: "general", Text: "Chapter 26 is out!"})
	for _, c := range []*peer{alice, bob} {
		if m, err := next(c); err != nil || m.Text != "Chapter 26 is out!" || m.User != "alice" {
			t.Fatalf("member did not get the message: %+v %v", m, err)
		}
	}
	if m, err := next(charlie); err == nil {
		t.Fatalf("room isolation broken: charlie got %+v", m)
	}

	// Negative cases: speaking in a room you have not joined, bad input, bad JSON.
	charlie.conn.WriteJSON(Message{Type: "chat", Room: "general", Text: "let me in"})
	if m, _ := next(charlie); m.Type != "error" {
		t.Fatalf("non-member chat accepted: %+v", m)
	}
	if m, err := next(alice); err == nil {
		t.Fatalf("non-member message leaked: %+v", m)
	}
	charlie.conn.WriteJSON(Message{Type: "join", Room: "Bad Room!"})
	if m, _ := next(charlie); m.Type != "error" {
		t.Fatalf("bad room accepted: %+v", m)
	}
	charlie.conn.WriteMessage(websocket.TextMessage, []byte("not json"))
	if m, _ := next(charlie); m.Type != "error" {
		t.Fatalf("bad json not reported: %+v", m)
	}

	// Disconnect: the client is removed and the service keeps working.
	bob.conn.Close()
	deadline := time.Now().Add(time.Second)
	for hub.Members("general") != 1 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := hub.Members("general"); n != 1 {
		t.Fatalf("members after disconnect = %d, want 1", n)
	}
	alice.conn.WriteJSON(Message{Type: "chat", Room: "general", Text: "still here"})
	if m, err := next(alice); err != nil || m.Text != "still here" {
		t.Fatalf("hub broken after disconnect: %+v %v", m, err)
	}
	alice.conn.WriteJSON(Message{Type: "leave", Room: "general"})
	if m, _ := next(alice); m.Type != "left" {
		t.Fatalf("leave: %+v", m)
	}
	if hub.Members("general") != 0 {
		t.Fatal("empty room not removed")
	}
}
