# MangaHub demo script and verification record

Run everything on your own machine and fill the "Observed" column yourself with what you really saw.
Do not copy the "Expected" column into it. If something fails, write that down and why.

## Start (4+ terminals, repo root)

    go run ./cmd/catalog                                                      # gRPC 9092
    JWT_SECRET=<16+ chars> ADMIN_TOKEN=<secret> go run ./cmd/backend          # HTTP 8080, TCP 9090, UDP 9091
    go run ./cmd/tui                                                          # TUI A
    go run ./cmd/tui                                                          # TUI B (second session)

Keys: F2 browse, F3 library, F4 alerts (s subscribe, u unsubscribe), F5 chat, F1 help, Ctrl+Q quit.

## Demo route (order from the specification, section 8)

| # | Feature | Steps | Expected | Observed |
|---|---------|-------|----------|----------|
| 1 | Three processes | Start catalog, backend, TUI A, TUI B | All start; TUI shows login | |
| 2 | F01 login | Register alice; log in | Browser opens | |
| 2 | F01 wrong password | Log in with a wrong password | `401: wrong username or password` | |
| 2 | F02 search | F2, type `piece`, Enter | One Piece listed, details panel filled | |
| 2 | F02 no result | Search `zzzz` | "No manga found." | |
| 2 | F03 library | Select One Piece, Enter; F3 | Listed as plan-to-read | |
| 2 | F03 invalid chapter | F3, Enter, chapter 999999, Save | `400: current_chapter must be between 0 and total_chapters` | |
| 3 | TCP sync | Both TUIs on F3 as alice; in A set chapter 12, Save | B shows chapter 12 and a "Synced" message without refresh | |
| 3 | TCP isolation | Log in as bob in a third TUI; alice updates | bob sees nothing | |
| 4 | UDP | TUI A and B: F4, press s. Third TUI does not subscribe. Run the curl below | A and B show the alert; third shows nothing | |
| 4 | UDP unsubscribe | B presses u, release again | Only A is alerted | |
| 5 | WebSocket | alice and bob join `general` (F5), charlie joins `spoilers`; alice sends a message | alice and bob see it; charlie does not | |
| 5 | Disconnect | Close bob's TUI; alice sends again | alice sees "bob left"; chat keeps working | |
| 6 | gRPC error | Stop the catalog (Ctrl+C), press F2 | `503: catalog service unavailable` within about 2 s, no hang | |
| 6 | gRPC restart | Start the catalog again, search | Results return without restarting the backend | |
| 7 | Persistence | Stop the backend, start it, log in, F3 | Library and chapter still there | |
| 7 | Unauthorized | `curl http://127.0.0.1:8080/api/library` | `401` | |

Release a chapter (separate terminal):

    curl -X POST http://127.0.0.1:8080/api/admin/manga/one-piece/release -H "X-Admin-Token: <ADMIN_TOKEN>"

## Automated tests

    go test ./...
    go test -race ./...

Record the real output (and your OS / Go version) in the report. Covered:

| Area | Test |
|------|------|
| gRPC catalog | search, missing ID (NotFound), invalid update (InvalidArgument), restart keeps data |
| HTTP | register/login, 409 duplicate, 401 wrong password / no token, library isolation between users, 400 invalid chapter, 503 when catalog is down |
| TCP | auth, same-user delivery, no delivery to origin session or other users, disconnect handling, end to end HTTP -> TCP |
| UDP | subscribe, unsubscribe, bad token, unavailable receiver, expiry, admin release -> alert |
| WebSocket | room isolation, non-member rejected, bad room, bad JSON, disconnect cleanup |
| Concurrency | 20 simultaneous progress updates, unique versions |
| Restart | backend and catalog restarted on the same files |

Not covered by automated tests: the TUI screens (checked by hand only).

## Checklist audit (specification, final student checklist)

| Item | Status | Note |
|------|--------|------|
| Go + Gin, tview TUI, separate catalog process | Done | three `cmd/` programs |
| HTTP auth, search, library, persistence | Done | |
| TCP same-user sync, no polling | Done | newline-delimited JSON, JWT on first line |
| UDP alerts shown in the TUI | Done | best-effort, no retry |
| WebSocket rooms, isolation, cleanup | Done | |
| gRPC with deadlines and errors | Done | 2 s deadline, mapped to 404/400/503 |
| SQLite restart keeps data | Done | tested automatically |
| Technical report PDF | **Yours to write** | see `docs/REPORT_OUTLINE.md` |
| Both students explain the code | **Yours** | be ready for an AI-off explanation |
| Redis | Not done | optional |

## Known limitations (put these in the report)

- Admin release uses one shared `ADMIN_TOKEN`, not per-user roles.
- UDP alerts can be lost; subscriptions expire after 90 s without renewal.
- Chat history is not stored.
- TCP events missed while offline are not replayed; the TUI reloads the library on reconnect.
- No TLS; passwords and tokens travel in clear text on localhost.
- TUI has no automated tests.

## Be ready for these live challenges

- Reject progress above total_chapters: `internal/api/library.go`, `updateProgress`.
- Missing TCP newline delimiter: the hub waits for `\n`, so the auth line is never read and the connection times out after 5 s.
- Unregistered UDP receiver gets nothing: alerts go only to addresses recorded from a `subscribe` datagram.
- Disconnected WebSocket client removed: `Hub.remove` in `internal/ws/hub.go`.
- Bounded gRPC timeout: `Server.Timeout` in `internal/api/server.go`.
