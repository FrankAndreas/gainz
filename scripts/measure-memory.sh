#!/usr/bin/env bash
# The memory both backends use, measured the same way: each in its image, on fresh data, at rest and 30 s after 200
# saved workouts and 200 reads of /records (by one person, whose days they fill). From /proc/<pid>/status of the
# container's one process; swap counts, so a process pushed out to swap doesn't look small.
#   scripts/measure-memory.sh
# PYTHON: a Python (standard library only, default python3), for the stand-in hub; PYTHON_IMAGE, GO_IMAGE: images to use
# instead of building them; HUB_PORT: the stand-in hub's port (default 8141). The Go backend runs with
# GOMEMLIMIT=64MiB, as compose sets it. The containers are in a network of their own that leads nowhere but to this
# machine; they, it and the images built here are removed at the end.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
python="${PYTHON:-python3}"
hub_port="${HUB_PORT:-8141}"
name="fitness-memory-$$"
built=()
tmp="" hub_pid=""
cleanup() {
    docker rm -f "$name" >/dev/null 2>&1 || true
    if [ -n "$hub_pid" ]; then
        kill "$hub_pid" 2>/dev/null || true
        wait "$hub_pid" 2>/dev/null || true
    fi
    docker network rm "$name" >/dev/null 2>&1 || true
    if [ ${#built[@]} -gt 0 ]; then docker rmi "${built[@]}" >/dev/null 2>&1 || true; fi
    if [ -n "$tmp" ]; then rm -rf "$tmp"; fi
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
"$python" "$root/scripts/contract_session.py" hub --hub "$gateway:$hub_port" >"$tmp/hub.log" 2>&1 &
hub_pid=$!

memory() {  # <when>
    awk -v when="$1" '
        /^VmHWM:/ { peak = $2 } /^VmRSS:/ { rss = $2 } /^RssAnon:/ { anon = $2 } /^VmSwap:/ { swap = $2 }
        END { printf "  %-18s %6.1f MiB in all, %6.1f MiB its own (not mapped files), %6.1f MiB at most so far\n",
              when, (rss + swap) / 1024, (anon + swap) / 1024, peak / 1024 }' "/proc/$pid/status"
}

ask() {  # <curl option>... <path>
    curl -fsS -o /dev/null --noproxy '*' -H 'Authorization: Bearer tok-anna' "${@:1:$#-1}" "$address${!#}"
}

measure() {  # <title> <image> <option>...
    local title="$1" image="$2" i began
    shift 2
    mkdir "$tmp/data"
    docker run -d --name "$name" --network "$name" --user "$(id -u):$(id -g)" -v "$tmp/data:/app/backend/data" \
        -e TZ=Europe/Zurich -e HUB_URL="http://$gateway:$hub_port" -e HUB_PUBLIC_URL=http://hub.local.example.org \
        "$@" "$image" >/dev/null
    address="http://$(docker inspect -f "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}" "$name"):8000"
    pid="$(docker inspect -f '{{.State.Pid}}' "$name")"
    for _ in $(seq 60); do
        if curl -fsS -o /dev/null --noproxy '*' "$address/health" 2>/dev/null; then break; fi
        sleep 0.5
    done
    echo "$title"
    sleep 10
    memory "at rest"
    began=$(date +%s%N)
    # 200 workouts over 100 days of one year, two a day
    for i in $(seq 0 199); do
        ask -H 'Content-Type: application/json' -d "{\"exercise_id\": \"pushups\", \"date\": \"$(date -d "2026-01-01 +$((i / 2)) days" +%F)\",
            \"sets\": [{\"reps\": 10}, {\"reps\": 8, \"weight\": 12.5}, {\"reps\": 6, \"weight\": 14}]}" /workouts
    done
    for i in $(seq 200); do ask /records; done
    echo "  200 workouts and 200 reads in $(( ($(date +%s%N) - began) / 1000000 )) ms"
    memory "right after"
    sleep 30
    memory "30 s later"
    docker rm -f "$name" >/dev/null
    rm -rf "$tmp/data"
}

measure "Python" "$PYTHON_IMAGE"
measure "Go, GOMEMLIMIT=64MiB" "$GO_IMAGE" -e GOMEMLIMIT=64MiB
