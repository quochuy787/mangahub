package api

import (
	"encoding/json"
	"net"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"mangahub/internal/catalog"
	pb "mangahub/proto"
)

func TestAPI(t *testing.T) {
	dir := t.TempDir()
	store, err := catalog.Open(filepath.Join(dir, "c.db"), "../../data/seed.json")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	lis, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	g := grpc.NewServer()
	pb.RegisterCatalogServer(g, catalog.NewServer(store))
	go g.Serve(lis)
	defer g.Stop()

	conn, err := grpc.NewClient(lis.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	db, err := OpenDB(filepath.Join(dir, "b.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	h := (&Server{DB: db, Catalog: pb.NewCatalogClient(conn), Secret: []byte("test-secret"), Timeout: time.Second}).Router()

	call := func(method, path, token, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, want, w.Body)
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	login := func(name string) string {
		body := `{"username":"` + name + `","password":"password123"}`
		call("POST", "/api/auth/register", "", body, 201)
		call("POST", "/api/auth/register", "", body, 409)
		return call("POST", "/api/auth/login", "", body, 200)["token"].(string)
	}
	alice, bob := login("alice"), login("bob")
	call("POST", "/api/auth/login", "", `{"username":"alice","password":"wrongpass"}`, 401)
	call("GET", "/api/library", "", "", 401)
	call("GET", "/api/manga?q=piece", "", "", 200)
	call("GET", "/api/manga/nope", "", "", 404)

	add := `{"manga_id":"one-piece","status":"reading"}`
	call("POST", "/api/library", alice, add, 201)
	call("POST", "/api/library", alice, add, 409)
	path := "/api/library/one-piece/progress"
	if v := call("PUT", path, alice, `{"current_chapter":25}`, 200)["version"]; v != float64(2) {
		t.Fatalf("version = %v", v)
	}
	call("PUT", path, alice, `{"current_chapter":999999}`, 400)
	call("PUT", path, alice, `{"current_chapter":-1}`, 400)
	call("PUT", path, alice, `{}`, 400)
	call("PUT", path, bob, `{"current_chapter":1}`, 404)
	if items := call("GET", "/api/library", bob, "", 200)["items"].([]any); len(items) != 0 {
		t.Fatal("bob can see alice's library")
	}

	g.Stop() // catalog down: bounded 503, not a hang
	call("GET", "/api/manga", "", "", 503)
}
