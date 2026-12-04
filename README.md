# MangaHub

Prerequisites: Go 1.25+, protoc.

## First-time setup (run in this folder)

    go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
    protoc --go_out=. --go_opt=module=mangahub --go-grpc_out=. --go-grpc_opt=module=mangahub proto/catalog.proto
    go mod tidy

## Run

    go test ./...
    go run ./cmd/catalog     # terminal 1: gRPC on 127.0.0.1:9092
    JWT_SECRET=<16+ chars> go run ./cmd/backend   # terminal 2: HTTP on 127.0.0.1:8080
    go run ./cmd/tui       # terminal 3: terminal UI

Settings are read from environment variables (see .env.example; the file is not loaded automatically).

## Known limitations
- TCP, UDP and WebSocket are not implemented yet.
- Seed chapter counts and statuses are approximate demo data.
