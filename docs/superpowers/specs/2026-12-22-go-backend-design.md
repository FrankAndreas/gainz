# Go backend: design

Approved by Andreas on 2026-12-22.

## Why

The NAS has 1.75 GB RAM and swaps. The sibling apps' backends use a fraction of the memory since they moved from Python
to Go; the fitness tracker follows. Nothing changes for the family.

## Goals

- A drop-in backend in `backend-go/`: same API, same files in `data/`, same environment variables, same frontend.
- The way back to Python stays open: both backends read and write the same files, nothing is converted.
- `scripts/nas-update.sh` switches between the two images in both directions.

Not goals: new features, a database, changes to the frontend. Python stays in the repository, as the reference, until the
NAS has run Go; deleting it is a later PR.

## Constraints

- Invented test data only (the repository is public): never the NAS data, `backend/data` or `.env` files.
- Nothing is installed on the laptop: Go runs in Docker (`scripts/go-dev.sh`).
- The backend is frozen until the NAS has switched, Dependabot's pip PRs included.

## Approaches

1. **Go's standard library on the JSON files (chosen).** Smallest image and memory, no C code, no conversion.
2. SQLite as in the sibling apps: needs a data conversion and makes the way back harder, for no gain at this size.
3. Huma as in the blueprint (family-inventory): the frontend uses no generated API types, so it only adds weight.

## The backend

- `net/http`, `encoding/json`, `log/slog`; the hub's login through `github.com/frankandreas/family-hub/go` v0.3.0 (`hub`,
  and `hub/fakehub` in the tests). Built with `CGO_ENABLED=0`.
- All nine endpoints: `/`, `/health`, `/hub`, `/me`, `/exercises`, `POST /workouts`, `GET /workouts`, `/workouts/{date}`,
  `/records`. Same status codes, `detail` texts and codes, and headers (`WWW-Authenticate`, `X-Hub-Renew`).
- Login rules as in `backend/auth.py`: Bearer or the `hub_session` cookie, the CSRF header for changes made with the
  cookie, no login through the tunnel (`Cf-Connecting-Ip`).
- People as in `backend/hub_people.py`: refresh at most once a minute, 10 s back-off, linking by name only at the first
  sync, `hub<id>` for new people, hidden when the hub no longer lists them.
- `backend/link_user.py` becomes the command `link-user <user id> <hub id>`, with the same refusals and exit codes.
- Files: JSON with an indent of 2, written as Python writes them (key order, `\u` escapes, `20.0` for a whole weight,
  `"weight": null`). Unknown keys in existing files survive a rewrite. The same `.lock` files are locked with `flock`,
  so `link-user` and the server don't overwrite each other.
- Timestamps are local time without a zone, as `datetime.now().isoformat()`; the zone comes from `TZ`, with Go's zone
  data built in. The backend has no "today": the browser sends the date.

## Image and switch

- `ghcr.io/frankandreas/gainz/fitness-backend-go`, on Alpine, user 999:999, port 8000, data in `/app/backend/data`: the
  same mount as Python.
- One compose healthcheck that works for both images (`fitness healthcheck`, else `python`), and `GOMEMLIMIT`.
- `nas-update.sh` today compares the running container with the tag of the image it already runs, so a new image name in
  `compose.yaml` counts as up to date. It must compare with the image the compose file names. It must also go back to
  the previous image when the new backend doesn't get healthy. Both get a test.
- No `backup`/`restore` commands: the data is plain files, and the script's archive of `data/` covers them.
- The README gets "Trying the Go backend", with the way back.

## Proof

- Every Python test has a Go test with the same assertions.
- The same requests go to both backends; statuses, bodies, headers and written files are compared by value, and each
  backend also reads the files the other one wrote.
- The browser tests run against both.
- Memory is measured for both, at rest and after requests.

## Deliberate differences

- Workout files are written to a temporary file and renamed. Python writes them in place, so a power cut can destroy the
  day's file.
- Request bodies have a size limit.
- Number types are strict: Python also accepts `"5"` or `true` for a number. The frontend sends numbers.
- The text inside a 422 answer may differ from Pydantic's; the status is the same. The frontend doesn't read it.
- The login is checked before the body is read; FastAPI answers a body that isn't JSON with 422 even without a login.
- `HEAD` works where `GET` does (FastAPI: 405), and an address with an extra `/` at the end is 404 (FastAPI redirects).
- FastAPI's `/docs`, `/redoc` and `/openapi.json` are gone.
- `NaN` and `Infinity` are no numbers: Go refuses them in a request, and a file that holds one is unreadable (500). Python
  accepts both. The frontend can't send them.
- Half of a surrogate pair (`"\ud800"`), which only a hand edit makes, becomes U+FFFD when the file is written again.
- An unexpected error is a 500 with `{"detail": "Internal Server Error"}`; FastAPI sends the bare text.
- `link-user`'s usage text names the new command, and a broken `users.json` gives one line instead of a traceback.
- Spaces around the `HUB_*` settings are ignored.
- A hand-edited `users.json` with an `id` or `name` that isn't text gives a 500.
- Digits in a date must be ASCII, a whole number has at most 4300 digits (422; Python 400), and a request body must be
  UTF-8 (400).
- A day in a folder that can't be entered (wrong permissions) is a 500; Python 3.15 answers an empty day.
- What the HTTP server refuses itself (a control character in a header) gets Go's 400 text, not uvicorn's, and a longer
  answer comes chunked, without `Content-Length`.
- Go logs no line per request (nginx does); it logs its start, warnings and errors.
