# gainz

Personal home workout tracker — log sets & reps, browse week history, and track personal records. FastAPI backend (or the same one in Go, see [Trying the Go backend](#trying-the-go-backend)) · React/TypeScript frontend · Docker-ready for self-hosting on a NAS.

## Features

- **One login for the family** through the [family hub](https://github.com/FrankAndreas/family-hub): everyone sees only their own workouts
- **Multi-set logging** — add as many sets as you need before submitting
- **Week history browser** — navigate by week, see which days have workouts
- **File-based storage** using JSON files (no database required)
- **Dev container setup** to avoid touching your host system

## Quick Start

### Prerequisites

- [Docker](https://www.docker.com/get-started)
- [VS Code](https://code.visualstudio.com/) with the [Dev Containers extension](https://marketplace.visualstudio.com/items?itemName=ms-vscode-remote.remote-containers)

### Running the Application

1. **Clone or download this repository**

2. **Open in VS Code**
   ```bash
   code .
   ```

3. **Reopen in Dev Container**
   - When prompted click "Reopen in Container", or
   - Command Palette → `Dev Containers: Reopen in Container`

4. **Start the servers** (inside the container terminal)
   ```bash
   # Backend
   uvicorn backend.main:app --reload --host 0.0.0.0 --port 8000

   # Frontend (separate terminal)
   cd frontend && npm start
   ```
   - Backend API: http://localhost:8000
   - Frontend:    http://localhost:3000
   - Logging in needs a family hub: run family-hub's `scripts/dev-backend.sh` next to it (`HUB_URL` defaults to
     `http://localhost:8086`), or call the API with `Authorization: Bearer <hub token>`.

## Usage

### Logging a workout

1. Open the tracker from the family hub (or `https://fitness.local.<domain>`); you are logged in as yourself
2. Choose an exercise
3. Enter reps (and optional weight), click **Add Set** — repeat for each set
4. Click **Log Workout** to save

### Browsing history

- The week strip below the form shows Mon–Sun of the current week
- A blue dot marks days that have logged workouts
- Click any day pill to see its exercises and sets
- Use **←** / **→** to step between weeks

### Available exercises

**Bodyweight:** Push-ups · Squats · Planks

**Dumbbell:** Bicep Curls · Shoulder Press

To add more exercises edit `data/exercises.json` (created on first run):

```json
{
  "bodyweight": [
    {
      "id": "pullups",
      "name": "Pull-ups",
      "category": "bodyweight",
      "muscle_groups": ["back", "biceps"]
    }
  ]
}
```

Extra keys of your own belong on an exercise, as a further key next to `name`. Don't add one at the top level, next to
the categories: a text there makes saving every workout fail, in both backends.

## Project Structure

```
gainz/
├── .devcontainer/          # Dev container configuration
├── .github/workflows/      # CI pipeline (test + build + push to ghcr.io)
├── backend/
│   ├── main.py             # FastAPI application
│   ├── requirements.txt    # Python dependencies
│   └── test_main.py        # pytest test suite (97 % coverage)
├── backend-go/             # The same backend in Go (cmd/, internal/, its own Dockerfile)
├── frontend/
│   ├── src/
│   │   ├── App.tsx         # Main React component
│   │   ├── App.test.tsx    # React Testing Library tests
│   │   └── index.css       # Styles
│   └── package.json
├── scripts/
│   ├── nas-update.sh       # Nightly auto-update on the NAS
│   ├── deploy-nas.sh       # Deploy from this machine over SSH
│   ├── test-nas-update.sh  # Tests nas-update.sh: the switch and the rollback
│   ├── go-dev.sh           # Go in Docker
│   ├── test-parity.sh      # Every Python test has a Go test
│   ├── contract-check.sh   # Both backends answer and write the same (contract_session.py)
│   └── measure-memory.sh   # Memory of both backends
├── Dockerfile.backend
├── Dockerfile.frontend
├── docker-compose.prod.yml # NAS deployment (compose.yaml on the NAS)
├── .env.example            # Settings for the NAS deployment
├── nginx.conf
└── README.md
```

## Data Storage

All data lives in `data/` (created automatically, excluded from git):

| File | Contents |
|---|---|
| `users.json` | The people from the family hub (`hub_id`, `is_active`; see below) |
| `exercises.json` | Exercise catalogue |
| `workouts/{user id}/{date}.json` | One file per person per day |

## API Reference

All endpoints return JSON. Validation errors return HTTP 400 or 422; server errors return 500.

Every endpoint except `/`, `/health` and `/hub` needs the family hub's login: the cookie `hub_session`, or
`Authorization: Bearer <hub token>` for scripts. A change made with the cookie needs `X-Requested-With: fitness`. Login
errors carry a code: 401 `not_logged_in`, 403 `csrf`, 403 `no_access`, 503 `hub_unavailable`
(`{"detail": {"code": "no_access"}}`). The workouts are always the logged-in person's.

### `GET /me`
Who is logged in: `{ "id": "user1", "name": "Andreas" }`. In the hub login's last week the answer carries
`X-Hub-Renew: 1`.

### `GET /hub`
Where the family hub is: `{ "login_url": "https://home.local.<domain>", "logout_url": "https://home.local.<domain>/logout" }`.

### `GET /exercises`
Returns exercises grouped by category.
```json
{ "bodyweight": [{ "id": "pushups", "name": "Push-ups", … }], "dumbbell": […] }
```

### `POST /workouts`
Log a workout. All fields are required.
```json
{
  "date": "2026-05-16",
  "exercise_id": "pushups",
  "sets": [{ "reps": 10 }, { "reps": 8, "weight": 5.0 }]
}
```
`date` must be `YYYY-MM-DD`.

### `GET /workouts/{date}`
Returns all logged exercises on a given date.
```json
{
  "date": "2026-05-16",
  "exercises": [
    { "exercise_id": "pushups", "sets": [{ "reps": 10 }], "timestamp": "…" }
  ]
}
```

### `GET /workouts?date_from=&date_to=`
Returns dates within the range that have at least one logged workout.
```json
{ "dates": ["2026-05-13", "2026-05-16"] }
```

## Deployment (Synology NAS)

The app runs as two containers from images on GitHub Container Registry, built by GitHub Actions on
every push to `main`:

- **backend** (`ghcr.io/frankandreas/gainz/fitness-backend`): the API; all data lives in `./data`. The same API in Go is
  `ghcr.io/frankandreas/gainz/fitness-backend-go` (see [Trying the Go backend](#trying-the-go-backend))
- **frontend** (`ghcr.io/frankandreas/gainz/fitness-frontend`): nginx serving the app on port 8080
  inside the container, forwarding `/api` to the backend

It is set up like the other family apps (family-chore on 8080, family-budget on 8081, family-jobs on
8082, spielzeugkiste on 8084), so this one uses **8083**.

### Installation

1. **Choose the user the app runs as.** Reuse the DSM user of the other family apps (e.g.
   `familyapps`), or create one in **Control Panel → User & Group** with no application permissions.
   Look up its IDs over SSH:
   ```bash
   id familyapps    # e.g. uid=1031(familyapps) gid=100(users)
   ```
2. **Prepare the folder.** Create `/volume1/docker/fitness-tracker` and upload `docker-compose.prod.yml`
   into it **renamed to `compose.yaml`**. Then create the data folder, owned by the app's user:
   ```bash
   cd /volume1/docker/fitness-tracker
   sudo mkdir -p data
   sudo chown -R 1031:100 data    # the IDs from step 1
   ```
3. **Create `.env`** (all settings are explained in `.env.example`):
   ```bash
   printf 'PUID=1031\nPGID=100\nPORT=8083\nTZ=Europe/Zurich\nHUB_URL=http://<NAS_IP>:8086\nHUB_PUBLIC_URL=https://home.local.<domain>\nHUB_APP_KEY=fitness\n' \
     | sudo tee .env
   sudo chmod 600 .env
   ```
4. **Start** it:
   ```bash
   sudo docker-compose pull
   sudo docker-compose up -d
   ```
5. **Set up the login** as in [Login through the family hub](#login-through-the-family-hub), then open
   `https://fitness.local.<domain>`.

### Login through the family hub

The tracker has no passwords of its own: the [family hub](https://github.com/FrankAndreas/family-hub) logs everyone in
(its README, "For apps"), as in the other family apps. It works at home only: requests through the Cloudflare tunnel
are not logged in.

1. **Address.** The hub's login cookie is set for `local.<domain>`, so the tracker needs an address there. In
   **Control Panel → Login Portal → Advanced → Reverse Proxy → Create**: source HTTPS, `fitness.local.<domain>`, port
   443, **Enable HSTS**; destination HTTP, `localhost`, port 8083. Under **Security → Certificate → Settings** pick the
   `*.local.<domain>` certificate for it.
2. **Settings.** `HUB_URL`, `HUB_PUBLIC_URL` and `HUB_APP_KEY` in `.env` (step 3 above).
3. **The tile.** In the hub, **Einstellungen → Apps**: home address `https://fitness.local.<domain>`, no outside
   address, App-Schlüssel `fitness` (the same as `HUB_APP_KEY`), and tick the people who may use the tracker.
4. **Existing workouts.** On the first login, the people in `data/users.json` from before the hub are linked to the hub
   person with the same name (case and surrounding spaces ignored), once. So before that, give the hub people the
   names in `users.json` (e.g. `Andreas`). Someone whose name doesn't match (e.g. `Family Member`) gets a new, empty
   account; link the old one by hand with their id in the hub:
   ```bash
   sudo docker exec fitness-backend python backend/link_user.py user2 <hub id>
   # with the Go backend:
   sudo docker exec fitness-backend fitness link-user user2 <hub id>
   ```
5. **Clean up.** Remove `JWT_SECRET`, `JWT_EXPIRE_DAYS` and `INITIAL_PASSWORD_*` from `.env`, and delete
   `data/credentials.json` (the old password hashes).

Someone the hub no longer lets use the tracker is hidden; their workouts stay in `data/workouts/<user id>` until you
delete that folder. Given access again, they get them back.

### Where the data is

Everything is in `data/` as JSON files (see [Data Storage](#data-storage)). Include `data/` in your Hyper Backup task.

### Automatic updates

`scripts/nas-update.sh` checks for new images and installs them, the same way as in the other family
apps:
- it pulls the images
- if there is a new one, or `compose.yaml` names another image than the one running, it archives `data/` to
  `data-backups/`, keeps the old images as `:previous` and restarts the app
- it waits until the backend is healthy, logging to `logs/update.log`
- if the backend doesn't get healthy, it puts the previous images back (rollback), leaves the data as it is and ends
  with a failure; the log names the backup

1. Copy `scripts/nas-update.sh` into `/volume1/docker/fitness-tracker` and make it executable (or let
   `scripts/deploy-nas.sh` upload it):
   ```bash
   sudo chmod +x /volume1/docker/fitness-tracker/nas-update.sh
   sudo /volume1/docker/fitness-tracker/nas-update.sh     # should end with "Up to date" or "Update complete"
   ```
2. In **Control Panel → Task Scheduler → Create → Scheduled Task → User-defined script**:
   - user **root**
   - daily, a few minutes apart from the other apps' updates (e.g. 04:15)
   - command `bash /volume1/docker/fitness-tracker/nas-update.sh`

If the images are private, log in to the registry once as root:
`sudo docker login ghcr.io -u <github-user>` with a token that has `read:packages`.

To deploy right away from your computer:
```bash
cp .deploy.env.example .deploy.env   # once; then set NAS_HOST and NAS_DIR
scripts/deploy-nas.sh
```

### Trying the Go backend

`backend-go/` is the same backend in Go: the same API and the same files in `data/`, so you can switch between the two at
any time, and nothing is converted. Its main point is memory, measured at rest: 7.7 MiB, against 59.5 MiB with Python.

Do the steps in this order. Always change over with `nas-update.sh`, never with `docker compose up`: only the script
backs up the data first and goes back when the new backend doesn't get healthy.

1. **Make the image public.** After the first build from `main`, on GitHub: your profile → **Packages** →
   `gainz/fitness-backend-go` → **Package settings → Change visibility → Public**. (Or log in to the registry as root on
   the NAS, as under [Automatic updates](#automatic-updates).)
2. **Get the new `nas-update.sh` onto the NAS first.** An older one doesn't notice a changed image name (it says "Up to
   date") and can't go back. Either `scripts/deploy-nas.sh` from your computer (it uploads the script itself, shows the
   difference and runs it), or copy `scripts/nas-update.sh` into `/volume1/docker/fitness-tracker` by hand and
   `sudo chmod +x` it.
3. **Prepare `compose.yaml`** on the NAS. In the `backend` service, add to `environment`:
   ```yaml
         - GOMEMLIMIT=64MiB
   ```
   and replace the `healthcheck`'s `test` line with this one, which works for both backends:
   ```yaml
         test: ["CMD-SHELL", "fitness healthcheck 2>/dev/null || python -c 'import urllib.request; urllib.request.urlopen(\"http://localhost:8000/health\")' 2>/dev/null || exit 1"]
   ```
   Then recreate the containers, still with Python: `scripts/deploy-nas.sh --force`, or on the NAS
   ```bash
   sudo /volume1/docker/fitness-tracker/nas-update.sh --force
   ```
   It should end with "Update complete, backend healthy". If it doesn't, correct the two lines before going on.
4. **Switch.** Change the backend's image line in `compose.yaml` to
   ```yaml
       image: ghcr.io/frankandreas/gainz/fitness-backend-go:latest
   ```
   and run the script again: `scripts/deploy-nas.sh`, or `sudo /volume1/docker/fitness-tracker/nas-update.sh`.
5. **Check:**
   - log in (from the hub)
   - save a workout
   - the week history shows it and the older ones
   - the records are as before
   - memory: `sudo docker stats --no-stream fitness-backend`
   - the next morning: `logs/update.log` ends with "Up to date" or "Update complete"

**If the new backend doesn't get healthy,** the script puts the previous image back, says "Rolled back" and ends with a
failure. It does so under the name `compose.yaml` asks for, so the local `fitness-backend-go:latest` then is the Python
image (or the other way round) until the next pull. The next night's run pulls the new image and tries again: **set the
image line back, or pause the scheduled task,** until the problem is fixed.

**The way back:** set the image line to `ghcr.io/frankandreas/gainz/fitness-backend:latest` and run the script again.
Workouts saved with the Go backend are still there. The healthcheck and `GOMEMLIMIT` can stay.

### Rolling back

Before each update the running images are tagged `:previous` (after a change of the image name, under the old name: to
undo that, set the image line in `compose.yaml` back and run `nas-update.sh`). To go back to an older version of the same
image:
```bash
cd /volume1/docker/fitness-tracker
sudo docker tag ghcr.io/frankandreas/gainz/fitness-backend:previous ghcr.io/frankandreas/gainz/fitness-backend:latest
sudo docker tag ghcr.io/frankandreas/gainz/fitness-frontend:previous ghcr.io/frankandreas/gainz/fitness-frontend:latest
sudo docker-compose up -d
```
With the Go backend, write `fitness-backend-go` instead of `fitness-backend` in the first of the two `docker tag` lines.
If the new version changed the data, restore the matching archive from `data-backups/` first
(`sudo tar -xzf data-backups/data-<date>.tar.gz`, with the app stopped). Pause the scheduled task
until a fixed version is published, or it installs the new one again the next night.

## Development

### Pre-commit hooks

Hooks run automatically before every commit: file hygiene, Python linting (ruff), backend tests, TypeScript type-check, ESLint, and frontend tests.

```bash
pip install pre-commit
pre-commit install
```

After that, every `git commit` triggers the checks. To run them manually on all files:

```bash
pre-commit run --all-files
```

### Running tests

```bash
# Backend (from repo root)
python -m pytest backend -v

# Frontend
cd frontend && npm test

# Go backend (in Docker, no Go needed)
GO_DIR=backend-go scripts/go-dev.sh go test -race ./...
scripts/test-parity.sh       # every Python test has a Go test
scripts/contract-check.sh    # the same requests against both backends

# The NAS update script: switching the backend and rolling back (real containers, needs curl and python3)
scripts/test-nas-update.sh
```

### Environment variables

| Variable | Default | Description |
|---|---|---|
| `HUB_URL` | `http://localhost:8086` | How the backend reaches the family hub |
| `HUB_PUBLIC_URL` | `HUB_URL` | Where browsers log in (the hub's home address) |
| `HUB_APP_KEY` | `fitness` | The tracker's key in the hub |
| `API_PROXY` | `http://localhost:8000` | Where the Vite dev server forwards `/api` |
| `GOMEMLIMIT` | `64MiB` in the compose file | Go backend only: memory it tries to stay below |

## Troubleshooting

**Backend not starting** — check port 8000 is free; run `pip install -r backend/requirements.txt` inside the container.

**Frontend not loading** — check port 3000 is free; run `npm install` inside `frontend/`.

**Data not saving** — check write permissions on the `data/` directory.

**Backend not starting on the NAS** — `sudo docker logs fitness-backend`. `PermissionError` (Python) or
`permission denied` (Go) on `data`: the folder must belong to `PUID:PGID` from `.env` (`sudo chown -R <PUID>:<PGID> data`).

**"The family hub can't be reached"** — the backend can't reach `HUB_URL`; check the hub runs and the address.

**Sent to the hub's login again and again** — the tracker isn't at `https://fitness.local.<domain>` (the hub's cookie
only reaches `*.local.<domain>`), or the tile's address doesn't match.

**"No access"** — the person isn't ticked in the hub's tile, or the tile's App-Schlüssel isn't `fitness`.

## Pre-commit checks

`.githooks/pre-commit` runs the fast checks CI runs (lint, types) for the parts a commit touches. `npm install` in `frontend/` enables it; or once per clone: `git config core.hooksPath .githooks`. Skip once with `git commit --no-verify`.
