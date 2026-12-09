package tui

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/gorilla/websocket"
	"github.com/rivo/tview"

	"mangahub/internal/ws"
)

var roomPattern = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

// chatConn guards the socket: gorilla allows one concurrent writer, and both
// the UI goroutine (sending) and the reconnect loop (re-joining) write.
type chatConn struct {
	mu   sync.Mutex
	conn *websocket.Conn
	room string
}

func (c *chatConn) send(m ws.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil {
		return fmt.Errorf("chat is offline, retrying")
	}
	c.conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	return c.conn.WriteJSON(m)
}

func (c *chatConn) setConn(conn *websocket.Conn) {
	c.mu.Lock()
	c.conn = conn
	c.mu.Unlock()
}

func (c *chatConn) setRoom(room string) {
	c.mu.Lock()
	c.room = room
	c.mu.Unlock()
}

func (c *chatConn) currentRoom() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.room
}

func (u *ui) chatPage() tview.Primitive {
	u.roomField = tview.NewInputField().SetLabel("Room: ").SetText("general").SetFieldWidth(32)
	u.msgField = tview.NewInputField().SetLabel("Message: ")
	u.chatView = tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWordWrap(true)
	u.chatView.SetBorder(true).SetTitle(" Discussion (Enter in Room joins, Tab switches field) ")
	fmt.Fprintln(u.chatView, "Choose a room and press Enter to join.")

	u.roomField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			u.joinRoom()
		case tcell.KeyTab:
			u.app.SetFocus(u.msgField)
		}
	})
	u.msgField.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			u.sendChat()
		case tcell.KeyTab, tcell.KeyEscape:
			u.app.SetFocus(u.roomField)
		}
	})
	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(u.roomField, 1, 0, true).
		AddItem(u.chatView, 0, 1, false).
		AddItem(u.msgField, 1, 0, false)
}

func (u *ui) showChat() {
	u.pages.SwitchToPage("chat")
	if !u.chatStarted {
		u.chatStarted = true
		go u.chatLoop(u.api.token)
	}
	if u.chatRoom == "" {
		u.app.SetFocus(u.roomField)
	} else {
		u.app.SetFocus(u.msgField)
	}
}

func (u *ui) wsURL() string {
	if rest, ok := strings.CutPrefix(u.api.base, "https"); ok {
		return "wss" + rest + "/ws"
	}
	return "ws" + strings.TrimPrefix(u.api.base, "http") + "/ws"
}

// chatLoop connects, re-joins the current room, reads frames, and reconnects.
func (u *ui) chatLoop(token string) {
	header := http.Header{"Authorization": {"Bearer " + token}}
	for {
		conn, _, err := websocket.DefaultDialer.Dial(u.wsURL(), header)
		if err == nil {
			u.chat.setConn(conn)
			if room := u.chat.currentRoom(); room != "" {
				u.chat.send(ws.Message{Type: "join", Room: room})
			}
			u.app.QueueUpdateDraw(func() { u.say("[green]Chat connected") })
			for {
				var m ws.Message
				if conn.ReadJSON(&m) != nil {
					break
				}
				u.app.QueueUpdateDraw(func() { u.onChat(m) })
			}
			u.chat.setConn(nil)
			conn.Close()
		}
		u.app.QueueUpdateDraw(func() { u.say("[red]Chat offline, retrying...") })
		time.Sleep(3 * time.Second)
	}
}

func (u *ui) joinRoom() {
	room := strings.ToLower(strings.TrimSpace(u.roomField.GetText()))
	if !roomPattern.MatchString(room) {
		u.say("[red]Room: 1-32 characters, a-z 0-9 -")
		return
	}
	if room == u.chatRoom {
		u.app.SetFocus(u.msgField)
		return
	}
	if u.chatRoom != "" {
		u.chat.send(ws.Message{Type: "leave", Room: u.chatRoom})
	}
	u.chatRoom = room
	u.chat.setRoom(room)
	u.chatView.Clear()
	u.chatView.SetTitle(" Discussion #" + room + " ")
	if err := u.chat.send(ws.Message{Type: "join", Room: room}); err != nil {
		u.say("[red]" + tview.Escape(err.Error())) // joins automatically once reconnected
	}
	u.app.SetFocus(u.msgField)
}

func (u *ui) sendChat() {
	text := strings.TrimSpace(u.msgField.GetText())
	if text == "" {
		return
	}
	if u.chatRoom == "" {
		u.say("[red]Join a room first")
		return
	}
	if err := u.chat.send(ws.Message{Type: "chat", Room: u.chatRoom, Text: text}); err != nil {
		u.say("[red]" + tview.Escape(err.Error()))
		return
	}
	u.msgField.SetText("")
}

func (u *ui) onChat(m ws.Message) {
	if m.Type == "error" {
		u.say("[red]" + tview.Escape(m.Text))
		return
	}
	if m.Room != u.chatRoom { // late frame from a room we left
		return
	}
	switch m.Type {
	case "chat":
		at := time.Now()
		if m.Time > 0 {
			at = time.Unix(m.Time, 0)
		}
		fmt.Fprintf(u.chatView, "[gray]%s[-] [yellow]%s[-]: %s\n",
			at.Format("15:04:05"), tview.Escape(m.User), tview.Escape(m.Text))
	case "system":
		fmt.Fprintf(u.chatView, "[gray]* %s[-]\n", tview.Escape(m.Text))
	}
	u.chatView.ScrollToEnd()
}
