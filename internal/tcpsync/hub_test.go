package tcpsync

import (
	"bufio"
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

func TestHub(t *testing.T) {
	users := map[string]int64{"alice": 1, "carol": 2}
	hub := New(func(token string) (int64, error) {
		if id, ok := users[token]; ok {
			return id, nil
		}
		return 0, errors.New("bad token")
	})
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	go hub.Serve(lis)

	type peer struct {
		conn    net.Conn
		r       *bufio.Reader
		session string
	}
	read := func(p *peer) (m Message, err error) {
		p.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		line, err := p.r.ReadBytes('\n')
		if err != nil {
			return m, err
		}
		return m, json.Unmarshal(line, &m)
	}
	connect := func(token, wantType string) *peer {
		conn, err := net.Dial("tcp", lis.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		p := &peer{conn: conn, r: bufio.NewReader(conn)}
		json.NewEncoder(conn).Encode(Message{Type: "auth", Token: token})
		m, err := read(p)
		if err != nil || m.Type != wantType {
			t.Fatalf("auth %s: %+v %v", token, m, err)
		}
		p.session = m.Session
		return p
	}

	connect("wrong", "error")
	a := connect("alice", "auth_ok")
	b := connect("alice", "auth_ok")
	c := connect("carol", "auth_ok")
	hub.Publish(1, a.session, Message{Type: "progress_updated", MangaID: "one-piece", Chapter: 25, Version: 2})

	if m, err := read(b); err != nil || m.Chapter != 25 {
		t.Fatalf("B did not get the event: %+v %v", m, err)
	}
	if _, err := read(a); err == nil {
		t.Fatal("origin session must not get its own event")
	}
	if _, err := read(c); err == nil {
		t.Fatal("another user received a private event")
	}

	// A disconnected client must not break later publishing.
	b.conn.Close()
	time.Sleep(100 * time.Millisecond)
	hub.Publish(1, "", Message{Type: "progress_updated", Chapter: 26})
}
