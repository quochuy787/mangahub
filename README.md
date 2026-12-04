# MangaHub

Prerequisites: Go 1.25+, protoc.

## First-time setup (run in this folder)

    go install google.golang.org/protobuf/cmd/protoc-gen-go@latest
    go install google.golang.org/grpc/cmd/protoc-gen-go-grpc@latest
    protoc --go_out=. --go_opt=module=mangahub --go-grpc_out=. --go-grpc_opt=module=mangahub proto/catalog.proto
    go mod tidy

## Run

    go test ./...
    go run ./cmd/catalog     # gRPC on 127.0.0.1:9092

Settings are read from environment variables (see .env.example; the file is not loaded automatically).

## Known limitations
- Only the catalog service is implemented so far.
- Seed chapter counts and statuses are approximate demo data.
