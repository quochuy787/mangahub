package udpnotify

import (
	"encoding/json"
	"errors"
	"net"
	"testing"
	"time"
)

func TestHub(t *testing.T) {
	hub := New(func(tok string) (int64, error) {
		if tok == "ok" {
			return 1, nil
		}
		return 0, errors.New("bad")
	}, time.Hour)
	srv, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	go hub.Serve(srv)
	defer srv.Close()

	client := func() *net.UDPConn {
		c, err := net.DialUDP("udp", nil, srv.LocalAddr().(*net.UDPAddr))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		return c
	}
	send := func(c *net.UDPConn, m Message) {
		raw, _ := json.Marshal(m)
		c.Write(raw)
	}
	recv := func(c *net.UDPConn) (m Message, err error) {
		buf := make([]byte, 2048)
		c.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		n, err := c.Read(buf)
		if err != nil {
			return m, err
		}
		return m, json.Unmarshal(buf[:n], &m)
	}

	a, b, c, bad := client(), client(), client(), client()
	send(bad, Message{Type: "subscribe", Token: "nope"})
	if m, _ := recv(bad); m.Type != "error" {
		t.Fatalf("bad token: %+v", m)
	}
	for _, x := range []*net.UDPConn{a, b, c} {
		send(x, Message{Type: "subscribe", Token: "ok"})
		if m, err := recv(x); err != nil || m.Type != "subscribed" {
			t.Fatalf("subscribe: %+v %v", m, err)
		}
	}
	send(c, Message{Type: "unsubscribe", Token: "ok"})
	recv(c)

	if n := hub.Broadcast(Message{Type: "new_chapter", MangaID: "one-piece", Chapter: 26}); n != 2 {
		t.Fatalf("sent to %d, want 2", n)
	}
	for _, x := range []*net.UDPConn{a, b} {
		if m, err := recv(x); err != nil || m.Chapter != 26 {
			t.Fatalf("subscriber missed alert: %+v %v", m, err)
		}
	}
	if _, err := recv(c); err == nil {
		t.Fatal("unsubscribed client received an alert")
	}
	if _, err := recv(bad); err == nil {
		t.Fatal("unauthenticated client received an alert")
	}

	// An unavailable receiver must not break broadcasting.
	a.Close()
	hub.Broadcast(Message{Type: "new_chapter", Chapter: 27})
	hub.Broadcast(Message{Type: "new_chapter", Chapter: 28})
	if m, err := recv(b); err != nil || m.Chapter != 27 {
		t.Fatalf("B after A closed: %+v %v", m, err)
	}

	// Expired subscriptions are dropped.
	hub.ttl = time.Nanosecond
	time.Sleep(time.Millisecond)
	if n := hub.Broadcast(Message{Type: "new_chapter"}); n != 0 {
		t.Fatalf("expired subscribers still served: %d", n)
	}
}
