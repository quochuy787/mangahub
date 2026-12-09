package tui

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"time"

	"mangahub/internal/tcpsync"
)

// syncLoop receives progress events and reconnects after a disconnect.
func (u *ui) syncLoop(token string) {
	for {
		conn, err := net.DialTimeout("tcp", u.tcpAddr, 3*time.Second)
		if err == nil {
			json.NewEncoder(conn).Encode(tcpsync.Message{Type: "auth", Token: token})
			lines := bufio.NewScanner(conn)
			for lines.Scan() {
				var m tcpsync.Message
				if json.Unmarshal(lines.Bytes(), &m) != nil {
					continue
				}
				// Widgets are only touched on the UI goroutine.
				u.app.QueueUpdateDraw(func() { u.onSync(m) })
			}
			conn.Close()
		}
		u.app.QueueUpdateDraw(func() {
			u.session = ""
			u.say("[red]Live sync offline, retrying...")
		})
		time.Sleep(3 * time.Second)
	}
}

func (u *ui) onSync(m tcpsync.Message) {
	switch m.Type {
	case "auth_ok":
		u.session = m.Session
		u.say("[green]Live sync connected")
		// Events sent while offline are lost, so reload from the server.
		if name, _ := u.pages.GetFrontPage(); name == "library" && !u.form.HasFocus() {
			u.showLibrary()
		}
	case "progress_updated":
		for i := range u.entries {
			e := &u.entries[i]
			if e.MangaID != m.MangaID || m.Version <= int64(e.Version) {
				continue
			}
			e.CurrentChapter, e.Status, e.Version = int(m.Chapter), m.Status, int(m.Version)
			u.library.SetItemText(i, u.title(e.MangaID),
				fmt.Sprintf("chapter %d, %s", e.CurrentChapter, e.Status))
		}
		u.say(fmt.Sprintf("[green]Synced: %s is now at chapter %d", u.title(m.MangaID), m.Chapter))
	}
}
