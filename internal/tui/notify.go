package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"mangahub/internal/udpnotify"
)

// notifier is one UDP subscription: a connected socket plus a stop signal.
type notifier struct {
	conn *net.UDPConn
	stop chan struct{}
}

func (n *notifier) send(m udpnotify.Message) {
	raw, _ := json.Marshal(m)
	n.conn.Write(raw) // best effort: UDP gives no delivery guarantee
}

func (u *ui) notifyPage() tview.Primitive {
	u.notifyView = tview.NewTextView().SetDynamicColors(true).SetScrollable(true)
	u.notifyView.SetBorder(true).SetTitle(" Notifications (s: subscribe, u: unsubscribe) ")
	fmt.Fprintln(u.notifyView, "Not subscribed. Press s to receive new-chapter alerts.")
	u.notifyView.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Rune() {
		case 's':
			u.subscribe()
		case 'u':
			u.unsubscribe()
		}
		return ev
	})
	return u.notifyView
}

func (u *ui) subscribe() {
	if u.notif != nil {
		return
	}
	raddr, err := net.ResolveUDPAddr("udp", u.udpAddr)
	var conn *net.UDPConn
	if err == nil {
		// A connected socket sends and receives on the same local port, which is
		// the return address the server records.
		conn, err = net.DialUDP("udp", nil, raddr)
	}
	if err != nil {
		u.say("[red]" + tview.Escape(err.Error()))
		return
	}
	n := &notifier{conn: conn, stop: make(chan struct{})}
	u.notif = n
	token := u.api.token
	subscribe := udpnotify.Message{Type: "subscribe", Token: token}
	n.send(subscribe)
	fmt.Fprintln(u.notifyView, "Subscribing...")

	go func() { // the server forgets silent subscribers, so renew
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-tick.C:
				n.send(subscribe)
			case <-n.stop:
				return
			}
		}
	}()
	go func() {
		buf := make([]byte, 2048)
		for {
			size, err := conn.Read(buf)
			if err != nil {
				select {
				case <-n.stop:
					return
				default:
				}
				if errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(200 * time.Millisecond) // e.g. ICMP refused: server not up yet
				continue
			}
			var m udpnotify.Message
			if json.Unmarshal(buf[:size], &m) != nil {
				continue
			}
			u.app.QueueUpdateDraw(func() {
				if u.notif == n {
					u.onNotify(m)
				}
			})
		}
	}()
}

func (u *ui) unsubscribe() {
	n := u.notif
	if n == nil {
		return
	}
	u.notif = nil
	n.send(udpnotify.Message{Type: "unsubscribe", Token: u.api.token})
	close(n.stop)
	n.conn.Close()
	fmt.Fprintln(u.notifyView, "Unsubscribed.")
}

func (u *ui) onNotify(m udpnotify.Message) {
	switch m.Type {
	case "subscribed":
		fmt.Fprintln(u.notifyView, "[green]Subscribed. New-chapter alerts will appear here.")
	case "error":
		fmt.Fprintln(u.notifyView, "[red]Subscription rejected (invalid token).")
	case "new_chapter":
		line := fmt.Sprintf("%s  New chapter: %s, chapter %d",
			time.Now().Format("15:04:05"), u.title(m.MangaID), m.Chapter)
		fmt.Fprintln(u.notifyView, "[yellow]"+line)
		u.say("[yellow]" + line)
	}
}
