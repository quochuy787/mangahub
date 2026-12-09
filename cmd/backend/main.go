// Command backend runs the MangaHub HTTP API.
package main

import (
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"mangahub/internal/api"
	"mangahub/internal/tcpsync"
	"mangahub/internal/udpnotify"
	"mangahub/internal/ws"
	pb "mangahub/proto"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	secret := os.Getenv("JWT_SECRET")
	if len(secret) < 16 {
		log.Fatal("set JWT_SECRET to at least 16 characters")
	}
	db, err := api.OpenDB(env("BACKEND_DB", "backend.db"))
	if err != nil {
		log.Fatalf("open database: %v", err)
	}
	defer db.Close()

	// NewClient does not block: the backend can start while the catalog is down.
	conn, err := grpc.NewClient(env("CATALOG_ADDR", "127.0.0.1:9092"),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		log.Fatalf("catalog client: %v", err)
	}
	defer conn.Close()

	s := &api.Server{DB: db, Catalog: pb.NewCatalogClient(conn), Secret: []byte(secret), Timeout: 2 * time.Second}
	s.Sync = tcpsync.New(s.VerifyToken)
	lis, err := net.Listen("tcp", env("TCP_ADDR", "127.0.0.1:9090"))
	if err != nil {
		log.Fatalf("tcp listen: %v", err)
	}
	go func() { log.Fatalf("tcp: %v", s.Sync.Serve(lis)) }()
	log.Printf("backend TCP sync listening on %s", lis.Addr())

	s.Chat = ws.New()
	s.AdminToken = os.Getenv("ADMIN_TOKEN")
	if s.AdminToken == "" {
		log.Print("ADMIN_TOKEN not set: chapter release endpoint is disabled")
	}
	s.UDP = udpnotify.New(s.VerifyToken, 90*time.Second)
	uaddr, err := net.ResolveUDPAddr("udp", env("UDP_ADDR", "127.0.0.1:9091"))
	if err != nil {
		log.Fatalf("udp address: %v", err)
	}
	uconn, err := net.ListenUDP("udp", uaddr)
	if err != nil {
		log.Fatalf("udp listen: %v", err)
	}
	go func() { log.Fatalf("udp: %v", s.UDP.Serve(uconn)) }()
	log.Printf("backend UDP alerts listening on %s", uconn.LocalAddr())

	srv := &http.Server{
		Addr:              env("HTTP_ADDR", "127.0.0.1:8080"),
		Handler:           s.Router(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	log.Printf("backend HTTP listening on %s", srv.Addr)
	log.Fatal(srv.ListenAndServe())
}
