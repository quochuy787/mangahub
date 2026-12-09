package tui

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

const hints = "F1 Help  F2 Browse  F3 Library  F4 Alerts  F5 Chat  Tab Next field  Ctrl+Q Quit"

var statuses = []string{"plan-to-read", "reading", "completed"}

type ui struct {
	app    *tview.Application
	api    *client
	pages  *tview.Pages
	status *tview.TextView

	tcpAddr    string
	udpAddr    string
	notifyView *tview.TextView
	notif      *notifier

	chat        *chatConn
	chatStarted bool
	chatRoom    string // UI goroutine only
	roomField   *tview.InputField
	msgField    *tview.InputField
	chatView    *tview.TextView
	session     string // TCP session ID, so the server skips our own events

	search  *tview.InputField
	results *tview.List
	details *tview.TextView
	found   []manga
	seq     int // ignores replies to older searches

	library *tview.List
	form    *tview.Form
	entries []entry
	titles  map[string]string
}

// async runs work off the UI goroutine and applies the result on it.
// Widgets must only be touched inside done.
func (u *ui) async(work func(token string) error, done func()) {
	token := u.api.token
	u.say("Loading...")
	go func() {
		err := work(token)
		u.app.QueueUpdateDraw(func() {
			if err != nil {
				u.say("[red]" + tview.Escape(err.Error()))
				return
			}
			u.say("Ready")
			if done != nil {
				done()
			}
		})
	}()
}

func (u *ui) say(msg string) { u.status.SetText(msg + "[-]  |  " + hints) }

// Run starts the terminal application.
func Run(baseURL, tcpAddr, udpAddr string) error {
	u := &ui{
		tcpAddr: tcpAddr,
		udpAddr: udpAddr,
		chat:    &chatConn{},
		app:     tview.NewApplication(),
		api:     newClient(baseURL),
		pages:   tview.NewPages(),
		status:  tview.NewTextView().SetDynamicColors(true),
		titles:  map[string]string{},
	}
	u.pages.AddPage("login", u.loginPage(), true, true)
	u.pages.AddPage("browse", u.browsePage(), true, false)
	u.pages.AddPage("library", u.libraryPage(), true, false)
	u.pages.AddPage("notify", u.notifyPage(), true, false)
	u.pages.AddPage("chat", u.chatPage(), true, false)
	u.pages.AddPage("help", u.helpPage(), true, false)
	u.say("Please log in")

	u.app.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyCtrlQ:
			u.app.Stop()
		case tcell.KeyF1:
			u.pages.SwitchToPage("help")
		case tcell.KeyF2:
			if u.api.token != "" {
				u.showBrowse()
			} else {
				u.pages.SwitchToPage("login")
			}
		case tcell.KeyF3:
			if u.api.token != "" {
				u.showLibrary()
			}
		case tcell.KeyF4:
			if u.api.token != "" {
				u.pages.SwitchToPage("notify")
				u.app.SetFocus(u.notifyView)
			}
		case tcell.KeyF5:
			if u.api.token != "" {
				u.showChat()
			}
		default:
			return ev
		}
		return nil
	})

	root := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(u.pages, 0, 1, true).
		AddItem(u.status, 1, 0, false)
	return u.app.SetRoot(root, true).Run()
}

func (u *ui) loginPage() tview.Primitive {
	form := tview.NewForm().
		AddInputField("Username", "", 32, nil, nil).
		AddPasswordField("Password", "", 32, '*', nil)
	credentials := func() map[string]string {
		return map[string]string{
			"username": form.GetFormItemByLabel("Username").(*tview.InputField).GetText(),
			"password": form.GetFormItemByLabel("Password").(*tview.InputField).GetText(),
		}
	}
	form.AddButton("Log in", func() {
		in := credentials()
		var out struct {
			Token string `json:"token"`
		}
		u.async(func(string) error {
			return u.api.do("POST", "/api/auth/login", "", in, &out)
		}, func() {
			if u.api.token != "" {
				return // already logged in; do not start a second sync loop
			}
			u.api.token = out.Token
			go u.syncLoop(out.Token)
			u.showBrowse()
		})
	})
	form.AddButton("Register", func() {
		in := credentials()
		u.async(func(string) error {
			return u.api.do("POST", "/api/auth/register", "", in, nil)
		}, func() { u.say("[green]Account created. Now press Log in.") })
	})
	form.SetBorder(true).SetTitle(" MangaHub - Login / Register ")
	return form
}

func (u *ui) browsePage() tview.Primitive {
	u.search = tview.NewInputField().SetLabel("Search title: ")
	u.results = tview.NewList().ShowSecondaryText(false)
	u.details = tview.NewTextView().SetDynamicColors(true).SetWordWrap(true)
	u.results.SetBorder(true).SetTitle(" Manga (Enter: add to library, Esc: search) ")
	u.details.SetBorder(true).SetTitle(" Details ")

	u.search.SetDoneFunc(func(key tcell.Key) {
		switch key {
		case tcell.KeyEnter:
			u.runSearch()
		case tcell.KeyTab:
			u.app.SetFocus(u.results)
		}
	})
	u.results.SetChangedFunc(func(i int, _, _ string, _ rune) { u.showDetails(i) })
	u.results.SetSelectedFunc(func(i int, _, _ string, _ rune) {
		if i < 0 || i >= len(u.found) {
			return
		}
		m := u.found[i]
		in := map[string]string{"manga_id": m.ID, "status": "plan-to-read"}
		u.async(func(token string) error {
			return u.api.do("POST", "/api/library", token, in, nil)
		}, func() { u.say("[green]Added " + tview.Escape(m.Title)) })
	})
	u.results.SetDoneFunc(func() { u.app.SetFocus(u.search) })

	body := tview.NewFlex().
		AddItem(u.results, 0, 1, false).
		AddItem(u.details, 0, 1, false)
	return tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(u.search, 1, 0, true).
		AddItem(body, 0, 1, false)
}

func (u *ui) showBrowse() {
	u.pages.SwitchToPage("browse")
	u.app.SetFocus(u.search)
	u.runSearch()
}

func (u *ui) runSearch() {
	u.seq++
	seq := u.seq
	path := "/api/manga?q=" + url.QueryEscape(u.search.GetText())
	var out struct {
		Items []manga `json:"items"`
	}
	// Drop stale data first, so an error never leaves old results on screen.
	u.found = nil
	u.results.Clear()
	u.details.SetText("")
	u.async(func(token string) error {
		return u.api.do("GET", path, token, nil, &out)
	}, func() {
		if seq != u.seq {
			return
		}
		u.found = out.Items
		u.results.Clear()
		for _, m := range out.Items {
			u.titles[m.ID] = m.Title
			u.results.AddItem(tview.Escape(m.Title), "", 0, nil)
		}
		if len(out.Items) == 0 {
			u.details.SetText("No manga found.")
			return
		}
		u.showDetails(0)
	})
}

func (u *ui) showDetails(i int) {
	if i < 0 || i >= len(u.found) {
		return
	}
	m := u.found[i]
	u.details.SetText(fmt.Sprintf("[yellow]%s[-]\n\nAuthor: %s\nGenres: %s\nStatus: %s\nChapters: %d\n\n%s",
		tview.Escape(m.Title), tview.Escape(m.Author), tview.Escape(strings.Join(m.Genres, ", ")),
		tview.Escape(m.Status), m.TotalChapters, tview.Escape(m.Description)))
}

func (u *ui) libraryPage() tview.Primitive {
	u.library = tview.NewList()
	u.library.SetBorder(true).SetTitle(" My Library (Enter: update) ")
	u.form = tview.NewForm()
	u.form.SetBorder(true).SetTitle(" Update progress (Esc: back) ")
	u.form.SetCancelFunc(func() { u.app.SetFocus(u.library) })
	u.library.SetSelectedFunc(func(i int, _, _ string, _ rune) { u.editEntry(i) })
	return tview.NewFlex().
		AddItem(u.library, 0, 1, true).
		AddItem(u.form, 0, 1, false)
}

func (u *ui) showLibrary() {
	u.pages.SwitchToPage("library")
	u.form.Clear(true)
	u.app.SetFocus(u.library)
	var out struct {
		Items []entry `json:"items"`
	}
	u.async(func(token string) error {
		return u.api.do("GET", "/api/library", token, nil, &out)
	}, func() {
		u.entries = out.Items
		u.library.Clear()
		for _, e := range u.entries {
			u.library.AddItem(u.title(e.MangaID),
				fmt.Sprintf("chapter %d, %s", e.CurrentChapter, e.Status), 0, nil)
		}
		if len(u.entries) == 0 {
			u.say("Your library is empty. Press F2 to add manga.")
		}
	})
}

// title falls back to the ID if the manga has not been seen in a search yet.
func (u *ui) title(id string) string {
	if t, ok := u.titles[id]; ok {
		return tview.Escape(t)
	}
	return tview.Escape(id)
}

func (u *ui) editEntry(i int) {
	if i < 0 || i >= len(u.entries) {
		return
	}
	e := u.entries[i]
	current := 0
	for n, s := range statuses {
		if s == e.Status {
			current = n
		}
	}
	u.form.Clear(true)
	u.form.AddInputField("Chapter", strconv.Itoa(e.CurrentChapter), 8, tview.InputFieldInteger, nil)
	u.form.AddDropDown("Status", statuses, current, nil)
	u.form.AddButton("Save", func() {
		chapter, err := strconv.Atoi(u.form.GetFormItemByLabel("Chapter").(*tview.InputField).GetText())
		if err != nil {
			u.say("[red]Chapter must be a number")
			return
		}
		_, status := u.form.GetFormItemByLabel("Status").(*tview.DropDown).GetCurrentOption()
		in := map[string]any{"current_chapter": chapter, "status": status}
		session := u.session
		u.async(func(token string) error {
			return u.api.do("PUT", "/api/library/"+url.PathEscape(e.MangaID)+"/progress", token, in, nil, session)
		}, u.showLibrary)
	})
	u.app.SetFocus(u.form)
}

func (u *ui) helpPage() tview.Primitive {
	help := tview.NewTextView().SetText(`F2  Browse and search. Type a title, press Enter. Tab moves to the list.
    Enter on a manga adds it to your library.
F3  My Library. Enter on a manga updates chapter and status.
F4  Alerts. Press s to subscribe to new-chapter alerts, u to unsubscribe.
F5  Discussion. Enter a room name and press Enter, Tab to the message box, Enter sends.
Ctrl+Q  Quit.

Server: ` + u.api.base)
	help.SetBorder(true).SetTitle(" Help ")
	return help
}
