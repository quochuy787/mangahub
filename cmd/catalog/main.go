// Command catalog runs the manga catalog gRPC service.
package main

import (
	"log"
	"net"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	"mangahub/internal/catalog"
	pb "mangahub/proto"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

func main() {
	store, err := catalog.Open(env("CATALOG_DB", "catalog.db"), env("SEED_FILE", "data/seed.json"))
	if err != nil {
		log.Fatalf("open catalog: %v", err)
	}
	defer store.Close()

	lis, err := net.Listen("tcp", env("CATALOG_ADDR", "127.0.0.1:9092"))
	if err != nil {
		log.Fatalf("listen: %v", err)
	}
	srv := grpc.NewServer()
	pb.RegisterCatalogServer(srv, catalog.NewServer(store))

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-stop
		srv.GracefulStop()
	}()

	log.Printf("catalog gRPC listening on %s", lis.Addr())
	if err := srv.Serve(lis); err != nil {
		log.Fatalf("serve: %v", err)
	}
}
