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
    JWT_SECRET=<16+ chars> go run ./cmd/backend   # terminal 2: HTTP 8080, TCP 9090, UDP 9091 (add ADMIN_TOKEN=<secret> for releases)
    go run ./cmd/tui       # terminal 3: terminal UI

Settings are read from environment variables (see .env.example; the file is not loaded automatically).

## Known limitations
- Chat history is not stored: only messages sent while connected are shown.
- UDP alerts are best-effort: a lost datagram is not retried. Subscriptions expire after 90 s without renewal (the TUI renews every 30 s).
- The admin release endpoint uses a shared ADMIN_TOKEN, not per-user roles.
- Seed chapter counts and statuses are approximate demo data.

## Demo: release a chapter (UDP alert)

    curl -X POST http://127.0.0.1:8080/api/admin/manga/one-piece/release -H "X-Admin-Token: <ADMIN_TOKEN>"

Subscribed TUIs (F4, then s) show the alert. Add `-d '{"chapter":1200}'` to choose the number.
