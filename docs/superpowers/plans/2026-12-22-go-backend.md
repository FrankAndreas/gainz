# Go Backend Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A Go backend in `backend-go/` that replaces the Python one without any change for the browser, the data or `.env`.

**Architecture:** One static binary (`fitness`) on `net/http`. Handlers call a small file store that locks and atomically
replaces JSON files; people and logins go through the family hub's shared Go client. Stored JSON is handled as raw text,
so what Go doesn't know survives.

**Tech Stack:** Go 1.27.5 (standard library), `github.com/frankandreas/family-hub/go` v0.3.0, Alpine image, Docker, bash.

**Spec:** `docs/superpowers/specs/2026-12-22-go-backend-design.md`

**Execution:** one `go-porter` per task; `migration-verifier` for Task 4; `migration-reviewer` after Task 2 and on the
whole branch after Task 5. Then push and open the PR `feat: Go backend next to the Python one`. Andreas merges.

## Global Constraints

- Python (`backend/`) is the reference and isn't changed. Differences only as in the spec's "Deliberate differences"; any
  other goes into the report.
- Invented test data only. Never read `backend/data`, `.env`, `.deploy.env` or NAS data.
- Nothing installed on the laptop: `GO_DIR=backend-go scripts/go-dev.sh <cmd>`. `df -h /home` before building an image;
  under 3 GB don't build. Never prune; touch only containers and images you created (`chat-*` and `chorespec-*` run here).
- `CGO_ENABLED=0` for the image (the race detector in the dev container may use cgo). No dependency but the hub module.
- Never log a cookie or token.
- `.gitignore` ignores every folder named `data/` and every `*.lock`: no Go package may be called `data`.
- Stage by path, never `git add -A`. Commits: Conventional Commits with the dispatch's trailers.
- Python test `test_foo_bar` becomes `TestFooBar` with the same assertions. Names used twice in Python
  (`test_no_workouts_returns_empty`, `test_io_error_returns_500`) get the class in front in Go
  (`TestListWorkoutDatesNoWorkoutsReturnsEmpty`, `TestGetRecordsNoWorkoutsReturnsEmpty`, …) and a line each in
  `backend-go/parity-exceptions.txt`.

## Review Focus

1. A hand-edited `exercises.json` (the README invites it: new category, extra keys, umlauts) is served with its order and
   keys intact. → Task 3
2. Two workouts saved for one day at the same moment (two devices) are both kept. → Task 3
3. A day file with keys Go doesn't know keeps them when a workout is added. → Task 3
4. A cut-off or empty day file (Python's in-place write and a power cut) gives 500 and is never overwritten. → Task 3
5. A new person's first requests, sent together, all succeed. → Task 2

## Files

| File | What it does |
|---|---|
| `scripts/go-dev.sh`, `backend-go/dev.Dockerfile` | Go in Docker |
| `backend-go/cmd/fitness/main.go` | Commands `serve [--port 8000]`, `healthcheck`, `link-user` |
| `backend-go/internal/store/` | Data folder: locks, atomic writes, first-run files |
| `backend-go/internal/pyjson/` | Python's way of writing JSON strings, floats and indents |
| `backend-go/internal/people/` | `hub_people.py` and `link_user.py` |
| `backend-go/internal/api/` | Routes, login, errors, workouts, records |
| `backend-go/Dockerfile` | Runtime image |
| `scripts/test-parity.sh`, `contract-check.sh`, `contract_session.py`, `measure-memory.sh` | Proof |
| `scripts/nas-update.sh`, `scripts/test-nas-update.sh` | The switch |

---

### Task 1: Skeleton, store and image

**Files:** Create `scripts/go-dev.sh`, `backend-go/{go.mod,go.sum,dev.Dockerfile,Dockerfile,parity-exceptions.txt}`,
`cmd/fitness/main.go`, `internal/store/store.go`, `internal/pyjson/pyjson.go`, `internal/api/{api,errors}.go`, each with
tests. Modify `.github/workflows/ci.yml`, `.github/dependabot.yml`, `.githooks/pre-commit`.

**Interfaces, produces:**
- `pyjson.Quote(s string) string` (`json.dumps` of a string), `pyjson.Float(f float64) string` (`repr`),
  `pyjson.Indent(raw []byte) ([]byte, error)` (`json.dump(…, indent=2)` layout, no newline at the end)
- `store.New(dir string) *Store`; `(*Store).Dir() string`; `(*Store).UsersPath() string`; `(*Store).Init() error`
- `(*Store).Read(path string) ([]byte, error)`: under the lock; an error for text that isn't JSON
- `(*Store).Update(path string, fallback []byte, change func([]byte) ([]byte, error)) error`: read, change and replace under
  one lock; an error from `change` writes nothing
- `api.Deps{Store *store.Store; Hub *hub.Client; People *people.People; Now func() time.Time}` (`People` comes in Task 2),
  `api.New(Deps) http.Handler`
- `api.writeJSON(w, status int, v any)`, `api.writeError(w, status int, detail any)` → `{"detail": …}`

- [ ] **Step 1: Dev container.** Copy `~/work/brightville/scripts/go-dev.sh`: image `fitness-go-dev`, volume
  `fitness-go-cache`, default folder `backend-go`, Dockerfile `backend-go/dev.Dockerfile` (`golang:1.27.5-trixie`, no sqlc).
  Module `github.com/frankandreas/gainz/backend-go`. Check: `scripts/go-dev.sh go version` prints `go1.27.5`.
- [ ] **Step 2: Failing tests for `pyjson`:** `Quote("Müller \"x\" 😀")` = `"M\u00fcller \"x\" \ud83d\ude00"`;
  `Float`: 20 → `20.0`, 2.5 → `2.5`, 0.1 → `0.1`, 1e16 → `1e+16`, 0.0001 → `0.0001`, 0.00001 → `1e-05`;
  `Indent({"a":[],"b":{"c":1}})` equals Python's text byte for byte.
- [ ] **Step 3: Implement `pyjson`** (`Quote` as in `~/work/brightville/backend/internal/pyjson`, but DEL is `\u007f`, as in Python).
- [ ] **Step 4: Failing tests for `store`:** `Init` in an empty folder writes `users.json` and `exercises.json` byte-equal to
  what `backend/main.py` writes (keep Python's output as `internal/store/testdata/*.json`) and leaves existing files alone;
  `Init` fails with the folder's path in the message when it can't write; 20 concurrent `Update`s all count; a failing `change`
  leaves the file and no `.tmp` behind; `TestDataDirFromTheEnvironment`: `DATA_DIR`, else `/app/backend/data`.
- [ ] **Step 5: Implement `store`.** Lock: `flock(LOCK_EX)` on `<path>.lock`, a new open file per call, so it also holds
  between goroutines, `link-user` and Python's `filelock`. Write `<path>.tmp`, fsync, rename. New files 0644.
- [ ] **Step 6: Failing API tests, then the code:** `TestRoot` (`{"message": "Fitness Tracker API", "version": "0.1.0"}`),
  `TestHealth` (`{"status": "ok"}`), an unknown path (404 `{"detail": "Not Found"}`), a wrong method (405
  `{"detail": "Method Not Allowed"}`).
- [ ] **Step 7: `main.go`.** `serve`: `Init`, listen on `0.0.0.0:<port>`, stop on SIGTERM/SIGINT and wait for `Shutdown` to finish;
  read-header timeout 10 s; `import _ "time/tzdata"`. `healthcheck`: GET `http://127.0.0.1:8000/health`, exit 0 or 1.
  Unknown command: usage, exit 2.
- [ ] **Step 8: `backend-go/Dockerfile`**, built from the repository's root: `golang:1.27.5-alpine` → `alpine` (pin the current
  release) with `ca-certificates`; user and group 999:999; `/app/backend/data` owned by it; `ENTRYPOINT ["fitness"]`, `CMD ["serve"]`.
  Check with a temporary folder: `/health` answers, `docker exec … fitness healthcheck` exits 0, `docker stop` takes under 2 s.
- [ ] **Step 9: CI and tools.** Job `test-backend-go` (gofmt, `go vet`, `go test -race ./...` through `scripts/go-dev.sh`);
  `build-and-push` needs it and also pushes `ghcr.io/frankandreas/gainz/fitness-backend-go` with `latest` and the commit's sha;
  add the job to `dependabot-automerge`'s `needs`. Dependabot: `gomod` in `/backend-go`, `docker` in `/backend-go`. Pre-commit: gofmt
  and vet for `^backend-go/`.
- [ ] **Step 10: Commit** `feat: Go backend skeleton with the JSON store`.

### Task 2: Login, people and link-user

**Files:** Create `internal/people/{people,link}.go`, `internal/api/auth.go`, tests, `internal/api/helpers_test.go`. Modify
`internal/api/api.go`, `cmd/fitness/main.go`. Reference: `backend/{auth,hub,hub_people,link_user}.py`, `backend/test_hub_login.py`.

**Interfaces**
- Consumes: Task 1's `store`, `pyjson`, `api.Deps`; `hub.Client`, `fakehub.New(client, onChange...)`
- Produces: `people.New(s *store.Store, c *hub.Client) *People` with a replaceable clock for tests;
  `(*People).Refresh(login hub.Login, force bool) error`; `(*People).WaitForRunning(timeout time.Duration)`;
  `(*People).Entry(hubID int) (*Entry, error)` (nil: none), `Entry{ID, Name string}`; `(*People).Forget()`;
  `people.Link(s *store.Store, userID string, hubID int) error`, `people.Refused` (error type)
- Produces: `api.Person{ID, Name, Theme string}`; `(*server).withPerson(func(http.ResponseWriter, *http.Request, Person)) http.HandlerFunc`
- Produces for tests: `newTestApp(t) *testApp` with `.fake`, `.dir`, `.login(name string, opts ...fakehub.Option) http.Header`,
  `.do(method, path string, body any, h http.Header) *httptest.ResponseRecorder`

- [ ] **Step 1: Port the tests** of `test_hub_login.py` (all but `test_workouts_are_the_logins_own`, `test_user_id_in_body_ignored`,
  `test_linked_person_sees_old_workouts`, which need Task 3). Add:
  - `TestFirstRequestsTogether`: 10 concurrent `GET /me` of a new person, the fake hub answering after 50 ms: all 200.
  - `TestUnknownKeysInUsersSurviveARefresh`: an entry with `"note": "x"` keeps it, and the key order stays.
  - `TestUsersFileAsPythonWritesIt`: after the first sync of `Zoë`, `users.json` is byte-equal to Python's for a fixed clock (key
    order `id, created, name, hub_id, is_active`).
  - `TestLinkUserWhileServing`: `Link` and `Refresh` at the same time lose neither change.
- [ ] **Step 2: Run** `scripts/go-dev.sh go test ./...`: FAIL, `people` undefined.
- [ ] **Step 3: Implement `people`.** Constants 60 s and 10 s. Compare names trimmed and case-folded as Python's `casefold`
  (`ß` = `ss`); list any gap. `created` as `datetime.now().isoformat()`: local, microseconds left out when 0. `is_active`
  missing means true. No lock of `people` is held while the hub is asked.
- [ ] **Step 4: Implement `auth.go`** in `auth.py`'s order: tunnel header → 401; no login → 401; cookie and an unsafe method
  without `X-Requested-With: fitness` → 403 `csrf`; no person → 401; no access → 403 `no_access`; hub down → 503
  `hub_unavailable`. Each 401 carries `WWW-Authenticate: Bearer`. An empty Bearer falls back to the cookie.
- [ ] **Step 5: `GET /hub`** (`login_url`, `logout_url`) **and `GET /me`** (`id`, `name`, `theme`; `X-Hub-Renew: 1` when due).
- [ ] **Step 6: `fitness link-user <user id> <hub id>`**: Python's messages; exit 0, 1 refused (stderr), 2 usage.
- [ ] **Step 7: Run** `go vet ./...` and `go test -race ./...`: PASS. **Commit** `feat: hub login, people and link-user in Go`.
- [ ] **Step 8: Review** by `migration-reviewer`; fix what it finds before Task 3.

### Task 3: Exercises, workouts and records

**Files:** Create `internal/api/{workouts,records}.go` and tests. Modify `internal/api/api.go`. Reference: `backend/main.py`,
`backend/test_main.py`.

**Interfaces**
- Consumes: `withPerson`, `store.Read`, `store.Update`, `pyjson`, `testApp`
- Produces: `GET /exercises`, `POST /workouts`, `GET /workouts`, `GET /workouts/{date}`, `GET /records`

- [ ] **Step 1: Port the tests** of `test_main.py` and the three left from Task 2. Read failures: make the path a folder
  instead of patching. Add:
  - `TestHandEditedExercisesKeepOrderAndKeys`: categories `zuhause`, `bodyweight` and an extra key `"hinweis": "Rücken gerade"`
    come back in that order.
  - `TestTwoWorkoutsAtOnceAreBothKept`: 20 concurrent posts for one day → 20 exercises.
  - `TestUnknownKeysInADaySurvive`: a day with `"note": "x"` keeps it after a post.
  - `TestBrokenDayIsNotOverwritten`: for an empty and a cut-off file, POST and GET give 500 and the bytes stay the same.
  - `TestDayFileAsPythonWritesIt`: byte-equal for sets `{"reps": 10}` and `{"reps": 8, "weight": 20}` with a fixed clock
    (`"weight": null`, `"weight": 20.0`).
  - `TestDateRules`: `2026-02-31`, `0000-01-01`, `2026-1-5` are refused: 422 in the body, 400 in the path and the query.
  - `TestBodyTooLarge`: over 1 MiB → 413. `TestWrongTypes`: `"reps": "5"`, `"reps": 1.5`, no `sets`, `sets: null` → 422.
    `TestEmptySetsAccepted` → 200, as in Python.
- [ ] **Step 2: Run**: FAIL with 404s.
- [ ] **Step 3: Implement.** Details as in Python: `date must be YYYY-MM-DD`, `date must be a valid calendar date`,
  `Exercise not found` (404), `Could not read exercise data`, `Could not save workout`, `Could not read workout dates`,
  `Could not read workout records`, `Could not read workout data` (500). Missing `date_from` or `date_to` → 422. A 422's detail is
  `[{"loc": […], "msg": "…", "type": "value_error"}]`. Unknown body keys are ignored, and keys in another letter case count as unknown
  (`encoding/json` alone accepts them). Records: in the order an exercise is first met going through the days ascending;
  `max_weight` null when no set had a weight. `.lock` and `.tmp` files are never days.
- [ ] **Step 4: Run** `go test -race ./...`: PASS. **Commit** `feat: exercises, workouts and records in Go`.

### Task 4: Proof against Python

**Files:** Create the four proof scripts. Modify `e2e/playwright.config.ts`, `.github/workflows/ci.yml`,
`backend-go/parity-exceptions.txt`, the spec's "Deliberate differences".

**Interfaces**
- Consumes: both backends; `git -C ~/work/family-hub show 1d411b4:scripts/<file>` as the starting point
- Produces: `E2E_BACKEND=python|go` for the browser tests (default `python`; `go` runs `GO_IMAGE` with host network)

- [ ] **Step 1: Parity.** Adapt `test-parity.sh` to `backend/test_*.py`, where tests are also methods in classes; an exception's
  id is `backend/<file>.py::<Class>::<test>`. Expected: `parity ok`.
- [ ] **Step 2: Contract.** Both images against one stand-in hub, `TZ=Europe/Zurich`. The session meets every route and every refusal
  (401, 403 `csrf`, 403 `no_access`, 503, 400, 404, 422, 500), then compares statuses, bodies, `WWW-Authenticate`, `X-Hub-Renew` and
  every JSON file by value, timestamps by format. Then swap the data folders and run again.
- [ ] **Step 3: Deliberate fault.** Change one status in Go: the check must fail. Undo it.
- [ ] **Step 4: Browser tests** against both; in CI a matrix over `E2E_BACKEND`. Expected: the same tests pass for both.
- [ ] **Step 5: Memory** at rest, and 30 s after 200 saved workouts and 200 reads of `/records`, both images.
- [ ] **Step 6: CI** runs parity and contract. **Commit** `test: the Go backend against the Python one`.

### Task 5: The switch

**Files:** Modify `scripts/nas-update.sh`, `docker-compose.prod.yml`, `README.md`, `ci.yml`. Create `scripts/test-nas-update.sh`.

**Interfaces**
- Consumes: both images, `fitness healthcheck`
- Produces in `nas-update.sh`: `wanted_image <service>` (from `compose config`, which docker-compose 1.29 also has);
  `needs_update` compares the running image's id with the wanted image's; `HEALTH_TIMEOUT` can come from the environment

- [ ] **Step 1: Failing test.** `test-nas-update.sh` with real containers, invented data, its own project, names and port
  (pattern: brightville `7d6810a`; `docker` stand-in that doesn't pull or prune). Cases: nothing new → `Up to date`, exit 0;
  image name changed Python → Go without `--force` → Go runs, a workout saved before is still there; Go → Python the same;
  a Go image that never gets healthy → the Python image runs again and is healthy, exit 1, data unchanged; the same with a
  broken image under the same name.
- [ ] **Step 2: Run** against today's script: the switch cases (stays on the old image) and the rollback cases fail.
- [ ] **Step 3: Implement.** Rollback: tag the image ids from before the update back to the names compose wants, `compose up -d`,
  restart the frontend, wait until healthy, exit 1 with what happened in the log. The data isn't put back automatically: both
  backends read the same files, and a workout logged meanwhile would be lost; the log names the backup.
- [ ] **Step 4: Run**: all cases pass. Add the job to CI.
- [ ] **Step 5: Compose.** The healthcheck for both backends, and `GOMEMLIMIT=64MiB`; the image line stays Python:
  ```yaml
  test: ["CMD-SHELL", "fitness healthcheck 2>/dev/null || python -c 'import urllib.request; urllib.request.urlopen(\"http://localhost:8000/health\")' 2>/dev/null || exit 1"]
  ```
- [ ] **Step 6: README**, "Trying the Go backend": make the package public; copy the new `nas-update.sh` to the NAS first; then the
  healthcheck and `GOMEMLIMIT`, run with `--force`; then the image line, run again (always the script, never `docker compose up`);
  the checklist (login, save a workout, history, records, memory, next morning's log); the way back; `link-user` for Go.
- [ ] **Step 7: Commit** `feat: nas-update.sh switches between the Python and the Go backend`.
- [ ] **Step 8: Whole-branch review** by `migration-reviewer`; fix, run all checks again, push, open the PR.
