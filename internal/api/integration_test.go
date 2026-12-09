package api

import (
	"bufio"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"mangahub/internal/catalog"
	"mangahub/internal/tcpsync"
	pb "mangahub/proto"
)

// env is a full backend (HTTP + TCP hub) wired to a real gRPC catalog process-in-test.
type env struct {
	h     http.Handler
	srv   *Server
	close func()
}

func newEnv(t *testing.T, dir string) *env {
	t.Helper()
	store, err := catalog.Open(filepath.Join(dir, "c.db"), "../../data/seed.json")
	if err != nil {
		t.Fatal(err)
	}
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	pb.RegisterCatalogServer(g, catalog.NewServer(store))
	go g.Serve(lis)
	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	var db *sql.DB
	if db, err = OpenDB(filepath.Join(dir, "b.db")); err != nil {
		t.Fatal(err)
	}
	srv := &Server{DB: db, Catalog: pb.NewCatalogClient(conn), Secret: []byte("test-secret"), Timeout: time.Second}
	srv.Sync = tcpsync.New(srv.VerifyToken)
	var once sync.Once
	e := &env{h: srv.Router(), srv: srv, close: func() {
		once.Do(func() { conn.Close(); g.Stop(); store.Close(); db.Close() })
	}}
	t.Cleanup(e.close)
	return e
}

func (e *env) do(t *testing.T, method, path, token, session, body string) (int, map[string]any) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if session != "" {
		req.Header.Set("X-Session-ID", session)
	}
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, req)
	var out map[string]any
	json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

func (e *env) login(t *testing.T, name string) string {
	t.Helper()
	body := `{"username":"` + name + `","password":"password123"}`
	if code, _ := e.do(t, "POST", "/api/auth/register", "", "", body); code != 201 {
		t.Fatalf("register %s: %d", name, code)
	}
	code, out := e.do(t, "POST", "/api/auth/login", "", "", body)
	if code != 200 {
		t.Fatalf("login %s: %d", name, code)
	}
	return out["token"].(string)
}

// Restart test: stop everything, start again on the same files, data must remain.
func TestPersistenceAcrossRestart(t *testing.T) {
	dir := t.TempDir()
	e := newEnv(t, dir)
	token := e.login(t, "alice")
	e.do(t, "POST", "/api/library", token, "", `{"manga_id":"one-piece","status":"reading"}`)
	if code, _ := e.do(t, "PUT", "/api/library/one-piece/progress", token, "", `{"current_chapter":25}`); code != 200 {
		t.Fatal("progress not saved")
	}
	e.close()

	e = newEnv(t, dir)
	code, out := e.do(t, "GET", "/api/library", token, "", "") // JWT is stateless, still valid
	items, _ := out["items"].([]any)
	if code != 200 || len(items) != 1 {
		t.Fatalf("library lost after restart: %d %v", code, out)
	}
	item := items[0].(map[string]any)
	if item["current_chapter"] != float64(25) || item["version"] != float64(2) {
		t.Fatalf("progress lost after restart: %v", item)
	}
	if code, _ := e.do(t, "POST", "/api/auth/login", "", "", `{"username":"alice","password":"password123"}`); code != 200 {
		t.Fatal("user lost after restart")
	}
}

// End to end: HTTP update -> SQLite -> TCP push to the same user's other session only.
func TestProgressEventReachesOnlyOtherSessionOfSameUser(t *testing.T) {
	e := newEnv(t, t.TempDir())
	alice, bob := e.login(t, "alice"), e.login(t, "bob")
	e.do(t, "POST", "/api/library", alice, "", `{"manga_id":"one-piece","status":"reading"}`)

	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer lis.Close()
	go e.srv.Sync.Serve(lis)

	type peer struct {
		conn    net.Conn
		r       *bufio.Reader
		session string
	}
	read := func(p *peer) (m tcpsync.Message, err error) {
		p.conn.SetReadDeadline(time.Now().Add(300 * time.Millisecond))
		line, err := p.r.ReadBytes('\n')
		if err != nil {
			return m, err
		}
		return m, json.Unmarshal(line, &m)
	}
	connect := func(token string) *peer {
		c, err := net.Dial("tcp", lis.Addr().String())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		p := &peer{conn: c, r: bufio.NewReader(c)}
		json.NewEncoder(c).Encode(tcpsync.Message{Type: "auth", Token: token})
		m, err := read(p)
		if err != nil || m.Type != "auth_ok" {
			t.Fatalf("auth: %+v %v", m, err)
		}
		p.session = m.Session
		return p
	}
	a, b, c := connect(alice), connect(alice), connect(bob)

	// Rejected updates must not publish anything.
	if code, _ := e.do(t, "PUT", "/api/library/one-piece/progress", alice, a.session, `{"current_chapter":999999}`); code != 400 {
		t.Fatalf("invalid chapter: %d", code)
	}
	if m, err := read(b); err == nil {
		t.Fatalf("event published for a rejected update: %+v", m)
	}

	if code, _ := e.do(t, "PUT", "/api/library/one-piece/progress", alice, a.session, `{"current_chapter":12}`); code != 200 {
		t.Fatal("update failed")
	}
	m, err := read(b)
	if err != nil || m.Type != "progress_updated" || m.MangaID != "one-piece" || m.Chapter != 12 || m.Version != 2 {
		t.Fatalf("B did not get the event: %+v %v", m, err)
	}
	if m, err := read(a); err == nil {
		t.Fatalf("origin session got its own event: %+v", m)
	}
	if m, err := read(c); err == nil {
		t.Fatalf("another user received a private event: %+v", m)
	}
}

// Concurrency: simultaneous updates must all succeed and versions must not collide.
func TestConcurrentProgressUpdates(t *testing.T) {
	e := newEnv(t, t.TempDir())
	token := e.login(t, "alice")
	e.do(t, "POST", "/api/library", token, "", `{"manga_id":"one-piece","status":"reading"}`)

	const n = 20
	versions := make(chan float64, n)
	var wg sync.WaitGroup
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func(chapter int) {
			defer wg.Done()
			body, _ := json.Marshal(map[string]int{"current_chapter": chapter})
			code, out := e.do(t, "PUT", "/api/library/one-piece/progress", token, "", string(body))
			if code != 200 {
				t.Errorf("chapter %d: status %d", chapter, code)
				return
			}
			versions <- out["version"].(float64)
		}(i)
	}
	wg.Wait()
	close(versions)
	seen := map[float64]bool{}
	for v := range versions {
		if seen[v] {
			t.Fatalf("duplicate version %v", v)
		}
		seen[v] = true
	}
	if len(seen) != n {
		t.Fatalf("got %d distinct versions, want %d", len(seen), n)
	}
}
