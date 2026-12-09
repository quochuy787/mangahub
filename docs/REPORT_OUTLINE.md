# REPORT.pdf outline (English, about 4-5 pages of main content)

Everything below is a starting point built from the real code. Replace the "TODO" items with your own
measurements and words. The report is judged as evidence that you understand the system.

## 1. System architecture (~1 page)

Draw one labeled diagram: TUI (A, B) -> Gin backend (HTTP 8080, WebSocket /ws on the same port,
TCP 9090, UDP 9091) -> gRPC 9092 -> Catalog service. SQLite: backend.db (users, user_library),
catalog.db (manga). Redis: not used.

Independent processes: `cmd/catalog`, `cmd/backend`, `cmd/tui`.
Data ownership: the backend owns users and libraries; the catalog owns manga records; the backend
never reads the catalog database, only calls the RPCs.

## 2. Why these technologies (~1 page)

For each protocol write: Feature -> Data flow -> Why this technology -> What can fail.

| Protocol | Feature | Why | What can fail / limitation |
|----------|---------|-----|----------------------------|
| HTTP | register, login, search, library, progress | request/response, status codes, JWT per request | backend down: TUI shows "cannot reach the backend" |
| TCP | push progress to other sessions of the same user | long-lived ordered stream per session; server pushes without polling | stream has no message boundaries, so one JSON per line; missed events while offline are not replayed |
| UDP | new-chapter alerts | cheap one-to-many datagrams, loss is acceptable for an alert | lost or unreachable receiver gets nothing; subscriptions expire after 90 s |
| WebSocket | room chat | full-duplex over an HTTP upgrade, both sides send at any time | client that cannot keep up is disconnected; no history |
| gRPC | Gin to catalog | typed contract (`catalog.proto`), deadlines, status codes | catalog down gives 503 after at most 2 s |

TODO: one concrete sentence per row explaining *why not the alternative* (for example why chat is not
TCP, why alerts are not WebSocket).

## 3. Implementation and verification (~1-2 pages)

Flow 1, progress update: TUI A `PUT /api/library/:id/progress` (JWT, `X-Session-ID`) -> backend validates
against `total_chapters` through gRPC `GetManga` -> SQLite update, `version + 1` -> hub publishes
`progress_updated` to the user's other TCP sessions -> TUI B updates the list on the UI goroutine.

Flow 2, chapter release: `POST /api/admin/manga/:id/release` (`X-Admin-Token`) -> gRPC `UpdateChapters`
-> UDP `new_chapter` to every live subscriber -> TUI shows it on the Alerts screen.

Test table: copy rows from `docs/DEMO.md`, fill the "Observed" column from your own runs, and include
`go test -race ./...` output. Include at least: normal, edge (chapter above the total), failure
(catalog stopped), and multiple clients (two sessions, other user, other room).

## 4. Challenges, reflection and contributions (~1 page)

One real defect (symptom -> cause -> fix -> retest). A true one from this project:

- Symptom: `TestChatRooms` failed with "non-member chat accepted" although the server code was correct.
- Cause: gorilla/websocket treats a read timeout as a permanent error, so the test's "expect no message"
  check broke the connection used by the next step.
- Fix: read each connection in one goroutine into a channel and let the timeout happen on the channel.
- Retest: `go test -race -count=3 ./internal/ws` passed.

TODO: replace or add your own if you found others while running the demo.

Known limitations: copy from `docs/DEMO.md`.

Contributions: TODO, written by you (one person if you work alone: say so).

AI-assisted interactions (the specification asks for three, with at least one verification or review
decision). Write what really happened. Candidates from this project, adjust to your own experience:

1. Generating the first version of the backend, then running `go test` and the TUI yourself.
2. The chat test defect above: the AI's test was wrong, found by running it, fixed and retested.
3. TODO: one suggestion you checked, changed or rejected (for example the shared `ADMIN_TOKEN` design,
   or a protocol detail you verified by reading the code).
