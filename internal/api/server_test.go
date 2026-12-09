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
	"mangahub/internal/udpnotify"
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
	srv := &Server{DB: db, Catalog: pb.NewCatalogClient(conn), Secret: []byte("test-secret"),
		Timeout: time.Second, AdminToken: "admin-secret"}
	srv.UDP = udpnotify.New(srv.VerifyToken, time.Hour)
	uconn, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer uconn.Close()
	go srv.UDP.Serve(uconn)
	h := srv.Router()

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
	call("GET", "/ws", "", "", 401)
	call("GET", "/ws", "", "", 401)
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

	// Admin release: protected, validated, and it alerts UDP subscribers.
	rel := "/api/admin/manga/one-piece/release"
	adminCall := func(token, body string, want int) map[string]any {
		t.Helper()
		req := httptest.NewRequest("POST", rel, strings.NewReader(body))
		if token != "" {
			req.Header.Set("X-Admin-Token", token)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("release: got %d want %d: %s", w.Code, want, w.Body)
		}
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return out
	}
	adminCall("", "", 403)
	adminCall("wrong", "", 403)
	adminCall("admin-secret", `{"chapter":5}`, 400)

	sub, err := net.DialUDP("udp", nil, uconn.LocalAddr().(*net.UDPAddr))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	sub.Write([]byte(`{"type":"subscribe","token":"` + alice + `"}`))
	buf := make([]byte, 2048)
	sub.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := sub.Read(buf); err != nil {
		t.Fatal("no subscribe ack:", err)
	}
	if out := adminCall("admin-secret", "", 200); out["notified"] != float64(1) {
		t.Fatalf("notified = %v", out["notified"])
	}
	sub.SetReadDeadline(time.Now().Add(time.Second))
	n, err := sub.Read(buf)
	if err != nil || !strings.Contains(string(buf[:n]), `"new_chapter"`) {
		t.Fatalf("no alert: %q %v", buf[:n], err)
	}

	g.Stop() // catalog down: bounded 503, not a hang
	call("GET", "/api/manga", "", "", 503)
}
