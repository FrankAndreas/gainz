#!/usr/bin/env bash
# The contract check of the Go backend: starts the Python backend and the Go backend (both images) on the same data of an
# install from before the hub, runs the same API session against both and compares answers and files
# (scripts/contract_session.py says how and what not). Then it swaps the folders: each backend goes on with the other's.
# Then a first start on empty folders, and link_user.py beside `fitness link-user`.
#   scripts/contract-check.sh
# PYTHON: a Python (standard library only, default python3); PYTHON_IMAGE, GO_IMAGE: images to use instead of building
# them; KEEP: a folder to keep both backends' logs in; HUB_PORT: the stand-in hub's port (default 8140).
#
# The containers are in a network of their own that leads nowhere but to this machine, where the stand-in hub listens;
# they have no published port. Everything is in a temporary folder, removed at the end with the containers, the network
# and the images built here: backend/data is never read.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python="${PYTHON:-python3}"
session="$root/scripts/contract_session.py"
hub_port="${HUB_PORT:-8140}"
# Names of this run alone, so the cleanup never takes another run's
name="fitness-contract-$$"
built=()
tmp="" hub_pid=""
cleanup() {
    docker rm -f "$name-python" "$name-go" "$name-link" >/dev/null 2>&1 || true
    if [ -n "$hub_pid" ]; then
        kill "$hub_pid" 2>/dev/null || true
        wait "$hub_pid" 2>/dev/null || true
    fi
    docker network rm "$name" >/dev/null 2>&1 || true
    if [ ${#built[@]} -gt 0 ]; then docker rmi "${built[@]}" >/dev/null 2>&1 || true; fi
    if [ -n "$tmp" ]; then
        if [ -n "${KEEP:-}" ]; then mkdir -p "$KEEP" && cp "$tmp"/*.log "$KEEP" || true; fi
        chmod -R u+rwX "$tmp"
        rm -rf "$tmp"
    fi
}
trap cleanup EXIT
trap 'exit 130' INT TERM

if [ -z "${PYTHON_IMAGE:-}" ]; then
    PYTHON_IMAGE="$name:python"
    built+=("$PYTHON_IMAGE")
    docker build -q -t "$PYTHON_IMAGE" -f "$root/Dockerfile.backend" "$root" >/dev/null
fi
if [ -z "${GO_IMAGE:-}" ]; then
    GO_IMAGE="$name:go"
    built+=("$GO_IMAGE")
    docker build -q -t "$GO_IMAGE" -f "$root/backend-go/Dockerfile" "$root" >/dev/null
fi
docker network create --internal "$name" >/dev/null
gateway="$(docker network inspect -f '{{(index .IPAM.Config 0).Gateway}}' "$name")"
tmp="$(mktemp -d)"
mkdir -p "$tmp/state" "$tmp"/{data,fresh}-{python,go}

"$python" "$session" hub --hub "$gateway:$hub_port" >"$tmp/hub.log" 2>&1 &
hub_pid=$!

wait_for() {
    local _
    for _ in $(seq 1 120); do
        if curl -fsS -o /dev/null --noproxy '*' "$1" 2>/dev/null; then return 0; fi
        sleep 0.5
    done
    echo "no answer: $1" >&2
    tail -n 30 "$tmp"/*.log >&2 || true
    return 1
}

start() {  # <side> <image> <data folder>
    docker run -d --name "$name-$1" --network "$name" --user "$(id -u):$(id -g)" -v "$3:/app/backend/data" \
        -e TZ=Europe/Zurich -e HUB_URL="http://$gateway:$hub_port" -e HUB_PUBLIC_URL=http://hub.local.example.org/ \
        -e HUB_APP_KEY=fitness "${@:4}" "$2" >/dev/null
    address="$(docker inspect -f "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}" "$name-$1")"
    wait_for "http://$address:8000/health"
}

start_backends() {  # <Python's data folder> <Go's>
    python_data="$1" go_data="$2"
    start python "$PYTHON_IMAGE" "$python_data"
    python_address="$address"
    # GOMEMLIMIT as in compose
    start go "$GO_IMAGE" "$go_data" -e GOMEMLIMIT=64MiB
    go_address="$address"
}

stop_backends() {
    local side
    for side in python go; do
        docker stop "$name-$side" >/dev/null
        docker logs "$name-$side" >>"$tmp/$side.log" 2>&1
        docker rm "$name-$side" >/dev/null
    done
}

status=0
since="$(date +%s)"
run() {  # one mode; differences are kept for the end, anything else ends the check
    local code=0
    "$python" "$session" "$@" --state "$tmp/state" --since "$since" || code=$?
    case "$code" in
        0) ;;
        3) status=1 ;;
        *) tail -n 30 "$tmp"/*.log >&2; docker logs --tail 30 "$name-go" >&2 || true; exit 1 ;;
    esac
}
backends() {
    run "$1" --hub "$gateway:$hub_port" --python "$python_address:8000=$python_data" --go "$go_address:8000=$go_data"
}

echo "== The same session against both"
"$python" "$session" seed --data "$tmp/data-python" --data "$tmp/data-go"
start_backends "$tmp/data-python" "$tmp/data-go"
backends first
stop_backends

echo "== Swapped: each goes on with the other's data"
start_backends "$tmp/data-go" "$tmp/data-python"
backends swapped
stop_backends

echo "== A first start"
start_backends "$tmp/fresh-python" "$tmp/fresh-go"
backends fresh
stop_backends

echo "== link-user"
run link --python-image "$PYTHON_IMAGE" --go-image "$GO_IMAGE" --name "$name-link"

echo "== Routes and refusals"
"$python" "$session" coverage --state "$tmp/state" || status=1

echo "== The logs"
# Not "grep | head": with many lines grep would die of the closed pipe, and pipefail call that "none found"
found="$(grep -hE 'tok-[a-z]' "$tmp/python.log" "$tmp/go.log" || true)"
if [ -n "$found" ]; then
    head -n 5 <<<"$found" | cut -c1-220
    echo "a login is in a log (see above)" >&2
    status=1
else
    echo "no login in $(cat "$tmp/python.log" "$tmp/go.log" | wc -l) lines"
fi
echo "The Go backend's warnings and errors (each once):"
grep -E ' (WARN|ERROR) |level=(WARN|ERROR)' "$tmp/go.log" | sed -E 's/^[0-9/ T:.+-]+//; s/^time=[^ ]+ //' \
    | sed -E 's/fitness-contract[^ "]*//g' | sort | uniq -c | sed 's/^/  /' | cut -c1-220 || true

if [ "$status" = 0 ]; then echo "contract ok"; else echo "contract check failed" >&2; fi
exit "$status"
