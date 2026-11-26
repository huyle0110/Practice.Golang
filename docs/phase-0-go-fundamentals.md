# Phase 0 — Go Fundamentals

> **Goal:** be fluent enough in the language that Phase 1's problems are *architecture* problems, not
> syntax problems. You should never be fighting `for`, slices, or `err != nil` while also trying to
> understand a transaction boundary.
>
> No services, no Docker, no database yet. Just Go, the toolchain, and small programs you can hold in
> your head. Budget **2–3 weeks** at a few hours a day. Don't rush it: every later phase is built on
> top of this.

## Where the code goes

Create a `playground/` directory at the repo root as its **own module** (`go mod init playground`),
one package per exercise under `playground/<topic>/`. It is not part of `go.work` — it's a scratchpad,
and it never gets imported by a service.

```
playground/
├── go.mod
├── basics/        # week 1
├── wordfreq/      # week 1 milestone
├── shapes/        # week 2 — interfaces
├── bank/          # week 2 — errors + methods
├── crawler/       # week 3 — concurrency
└── notesapi/      # week 3 milestone — stdlib-only HTTP API
```

## Toolchain checklist (day 1)

Install Go (see CLAUDE.md prerequisites), open a new terminal, then make every one of these work:

| Command | What it teaches you |
|---|---|
| `go version`, `go env GOPATH GOROOT GOMODCACHE` | where Go lives and where dependencies are cached |
| `go mod init`, `go mod tidy` | modules, `go.mod`, `go.sum` and why `go.sum` is committed |
| `go run .`, `go build`, `go install` | the difference between running, building, and installing a binary |
| `go test ./...`, `go test -run Name -v`, `go test -cover` | tests are a first-class part of the toolchain |
| `go vet ./...` | the compiler-adjacent bug finder — run it constantly |
| `gofmt -l .` / editor format-on-save | there is exactly one Go style, and arguing about it is over |
| `go doc fmt.Errorf` | read docs from the terminal |
| [staticcheck](https://staticcheck.dev/) | the linter you will actually keep using |
| Delve (`go install github.com/go-delve/delve/cmd/dlv@latest`) or your editor's debugger | stepping through code instead of print-debugging |

Editor: VS Code + the official Go extension (uses `gopls`), or GoLand. Turn on format-on-save and
organize-imports-on-save on day 1.

---

## Week 1 — The language itself

Work through [A Tour of Go](https://go.dev/tour/) end to end, **typing every example**, then read
[Effective Go](https://go.dev/doc/effective_go) once. Then do the exercises below in `playground/basics/`.

| Topic | What to understand, not just use |
|---|---|
| Variables, zero values, `:=` vs `var` | Every type has a usable zero value. Why that removes a whole class of "uninitialised" bugs |
| Basic types, conversions, constants, `iota` | No implicit numeric conversion; untyped constants |
| `if`/`for`/`switch` | `for` is the only loop; `switch` doesn't fall through; `if` with an init statement |
| Functions, multiple returns, named results | `(value, error)` is the shape of half of all Go code |
| Arrays vs. **slices** | A slice is a 3-word header (pointer, len, cap) over an array. Most slice bugs come from forgetting this |
| `append` and capacity growth | When `append` reuses the backing array and when it doesn't |
| Maps | Unordered iteration (on purpose), the comma-ok idiom, nil map read vs. write |
| Strings, bytes, runes | `len("héllo")` is 6. `for i, r := range s` yields runes, `s[i]` yields bytes |
| Pointers | No pointer arithmetic; `&` and `*`; when Go copies and when it doesn't |
| Structs & embedding | Embedding is composition with promoted methods, not inheritance |
| `defer` | Runs at function exit, LIFO, arguments evaluated immediately |
| Closures | Functions capture variables, not values |

### Exercises
1. **Slice aliasing.** Make `a := make([]int, 3, 10)`, `b := append(a, 4)`, `c := append(a, 5)`. Print
   `b` and `c`. Explain the result in terms of the slice header. Then fix it with a full slice
   expression `a[:3:3]` and explain why that works.
2. **Range copies.** Loop over a `[]struct{ n int }` with `for _, v := range xs { v.n++ }`. Why
   didn't anything change? Fix it two different ways.
3. **Map of structs.** Try `m["k"].field = 1`. Read the compile error and explain it.
4. **Unicode.** Write `Reverse(s string) string` that works for `"héllo, 世界"`. Table-test it.
5. **Defer order.** Predict the output of a function with three `defer fmt.Println(i)` in a loop, then
   run it. Then predict what `defer` inside a loop that opens files would do to file handles.

### Milestone — `wordfreq`
A CLI: `wordfreq -n 10 file.txt` prints the 10 most frequent words. Uses `flag`, `os`, `bufio.Scanner`,
`strings`, a `map[string]int`, and `sort.Slice` (or `slices.SortFunc`). Reads from stdin when no file
is given. Table-driven tests for the tokenizer. Exit code 1 with a message on stderr for a missing
file.

---

## Week 2 — Types, interfaces, errors

| Topic | What to understand |
|---|---|
| Methods; **pointer vs. value receivers** | A value receiver gets a copy. Mutating it changes nothing. Pick one receiver kind per type |
| Interfaces, implicit satisfaction | No `implements` keyword. The *consumer* declares the interface it needs |
| Small interfaces | `io.Reader`, `io.Writer`, `fmt.Stringer`, `error` — one method each, and they compose |
| Type assertions & type switches | `v, ok := x.(T)` — the comma-ok form never panics |
| **nil interface vs. interface holding a nil pointer** | The most surprising thing in the language. Learn it now |
| Errors as values | `errors.New`, `fmt.Errorf("...: %w", err)`, `errors.Is`, `errors.As` |
| Sentinel vs. typed errors | `var ErrNotFound = errors.New(...)` vs. `type ValidationError struct{...}` — when each fits |
| `panic`/`recover` | For programmer bugs and truly unrecoverable states, **not** for control flow |
| Packages & visibility | Capitalised = exported. `internal/` = importable only by the parent tree |
| Generics (basics) | Type parameters and constraints; `slices` and `maps` packages. Use sparingly |

### Exercises
1. **Shapes.** `Shape` interface with `Area()` and `Perimeter()`; `Rect`, `Circle`. A function that
   takes `[]Shape`. Then add `fmt.Stringer` to one type and watch `fmt.Println` change.
2. **The nil-interface trap.** Write `func find() error { var e *MyErr = nil; return e }` and check
   `find() != nil`. Explain the output using the interface's (type, value) pair. This exact bug will
   appear in a handler one day.
3. **Accept interfaces, return structs.** Write `CountLines(r io.Reader) (int, error)`. Test it with
   `strings.NewReader` — no files needed. That's the seam you'll use in every Phase 1 test.
4. **Bank.** An `Account` type with `Deposit` / `Withdraw`. `Withdraw` returns `ErrInsufficientFunds`
   (sentinel) or a `*LimitError{Limit, Requested}` (typed). Caller code uses `errors.Is` and
   `errors.As`. Wrap the error through two layers and confirm both still match.
5. **Generic helper.** Write `Map[T, U any](xs []T, f func(T) U) []U` and `Filter`. Then find the
   equivalents in the stdlib `slices` package and notice which ones *don't* exist and why.

---

## Week 3 — Concurrency and `net/http`

Read [Go Concurrency Patterns: Pipelines](https://go.dev/blog/pipelines) and
[Share Memory By Communicating](https://go.dev/blog/codelab-share).

| Topic | What to understand |
|---|---|
| Goroutines | Cheap, but **every goroutine you start needs a way to stop** |
| Channels (buffered/unbuffered), `close`, `range` | Who closes a channel? The sender, never the receiver |
| `select`, timeouts with `time.After` | Waiting on several things at once |
| `sync.WaitGroup`, `sync.Mutex` | When a mutex is simpler than a channel (often) |
| `context.Context` | Cancellation and deadlines propagating down a call tree |
| The race detector | `go run -race`, `go test -race` |
| `net/http` basics | `http.Handler`, `http.HandlerFunc`, `http.ServeMux` (with Go 1.22+ method/path patterns) |
| `encoding/json` | Struct tags, `omitempty`, unexported fields don't marshal, `json.Decoder` with `DisallowUnknownFields` |
| `httptest` | Testing handlers with `httptest.NewRecorder` without opening a port |

### Exercises
1. **Concurrent fetcher.** Given a list of URLs, fetch them concurrently with a limit of 3 at a time,
   collect status codes, and stop everything when a `context` deadline of 2 s expires. Then rewrite it
   with `golang.org/x/sync/errgroup` and `SetLimit`. Compare.
2. **Make a race on purpose.** Two goroutines incrementing a shared counter 1000 times each. Run with
   `-race`. Fix it with a `Mutex`, then with `atomic.Int64`, then with a channel. Which is clearest?
3. **Goroutine leak.** Write a function that starts a goroutine sending on an unbuffered channel, and
   returns early on error without reading. Show the leak with `runtime.NumGoroutine()`. Fix it with
   `context` or a buffered channel, and explain which fix is right.
4. **Middleware by hand.** Write `Logging(next http.Handler) http.Handler` and
   `Recover(next http.Handler) http.Handler`, and chain them. Notice: it's just function composition.

### Milestone — `notesapi`
A stdlib-only JSON API (no Gin, no chi yet):

- `POST /notes`, `GET /notes`, `GET /notes/{id}`, `DELETE /notes/{id}` using `http.ServeMux` patterns.
- Storage behind a `NoteStore` interface that **the handler package declares**; one in-memory
  implementation guarded by a `sync.RWMutex`.
- Correct status codes (201, 400, 404, 405), JSON error bodies, request size limit with
  `http.MaxBytesReader`.
- `log/slog` JSON logging with a per-request ID added by middleware and carried in `context`.
- `http.Server` with `ReadHeaderTimeout`, `ReadTimeout`, `WriteTimeout`, `IdleTimeout` set.
- Graceful shutdown with `signal.NotifyContext` + `srv.Shutdown`.
- Handler tests with `httptest` and a table of cases. `go test -race ./...` green.

This milestone is deliberately a miniature of a Phase 1 service. If it's comfortable, Phase 1 will be
about the system. If it isn't, Phase 1 will be about Go — and you'll learn less of both.

---

## Traps this phase sets for you

1. **Reaching for a framework first.** Gin, Echo, and auth libraries hide `http.Handler`. Learn the
   stdlib model first; chi (Phase 1) is chosen precisely because it *is* `http.Handler`.
2. **Ignoring errors with `_`.** Every `_ = f()` is a bug report you've thrown away.
3. **Slices shared by accident.** Two slices over one backing array, one `append` overwriting the other.
4. **Value receivers on types with a mutex.** Copying a `sync.Mutex` copies the lock. `go vet` catches it.
5. **Goroutines without an exit.** Fire-and-forget is a leak with a delay.
6. **Big interfaces declared by the implementer.** Java habits. Let the caller define a 1–3 method interface.
7. **`panic` for expected errors.** If the caller could reasonably handle it, return an `error`.

## Phase milestone

- `wordfreq` and `notesapi` both work, are tested, and pass `go vet` and `staticcheck` clean.
- `go test -race ./...` is green across `playground/`.
- You can answer, without looking up: what is a slice header; why `err != nil` can be true for a nil
  pointer; who should close a channel; what `srv.Shutdown` waits for; why the consumer defines the
  interface.

Then [Phase 1](phase-1-foundation.md) — real services, a real database, real boundaries.
