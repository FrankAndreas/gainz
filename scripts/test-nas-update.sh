#!/usr/bin/env bash
# Tests scripts/nas-update.sh with real containers: new images, new images that never get healthy, and
# the way back to the former Python backend and from it.
#   scripts/test-nas-update.sh [case...]      (default: all; the names are at the end of this file)
# GO_IMAGE: the backend's image to use instead of building it; PYTHON_IMAGE: the Python one's instead of the last one
# published (below, pulled); NAS_UPDATE: another script to test; PORT: the app's port on 127.0.0.1 (default 8127); COMPOSE_V1: the path of a docker-compose 1.29 to use instead of "docker compose", as
# on an older DSM. It can't replace containers on Docker 25 or newer, so this needs an older Docker.
#
# Needs Docker, curl and python3. The compose file is docker-compose.prod.yml with names and images of this run alone and
# a faster healthcheck, plus a stand-in family hub (scripts/fake_hub.py); all people and workouts are invented.
# The script under test calls "docker" through a stand-in (below): "pull" takes the images from a list that plays the
# registry, and nothing is pruned. Everything is removed at the end, also after a failure.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
script="$(realpath "${NAS_UPDATE:-$root/scripts/nas-update.sh}")"
port="${PORT:-8127}"
run="fitness-update-test-$$"
url="http://127.0.0.1:$port/api"
day=2026-01-05
# Python is no longer in the repository: its last image, as the README's "The way back to Python" names it
last_python=ghcr.io/frankandreas/gainz/fitness-backend:b054d404d80e9a00afaa84d9c3aca443085ab41b

if (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null; then
    echo "port $port is taken" >&2
    exit 1
fi
tmp=""
remove_containers() { # not "compose down": a case may have left a compose file with a mistake
    local things
    things=$(docker ps -aq --filter "label=com.docker.compose.project=$run")
    # shellcheck disable=SC2086  # ids, split on purpose
    [ -z "$things" ] || docker rm -f $things >/dev/null 2>&1 || true
}
cleanup() {
    local things
    trap '' INT TERM    # a second one must not leave half of it
    remove_containers
    docker network rm "${run}_default" >/dev/null 2>&1 || true
    things=$(docker images --format '{{.Repository}}:{{.Tag}}' --filter "reference=$run/*")
    # shellcheck disable=SC2086
    [ -z "$things" ] || docker rmi $things >/dev/null 2>&1 || true
    [ -z "$tmp" ] || rm -rf "$tmp"
}
# Before the first build, so a failure from here on leaves nothing
trap cleanup EXIT
trap 'exit 130' INT TERM
tmp="$(mktemp -d)"
app="$tmp/$run"    # the app folder; compose names the project after it
bin="$tmp/bin"
mkdir -p "$app" "$bin" "$tmp/nginx"

# --- images ------------------------------------------------------------------------------------------------------------
# $run/src-* are the images; the names the compose file uses are moved between them, as a pull does.

take() { # <name> <image given or empty> <Dockerfile to build, from the repository's root>
    if [ -n "$2" ]; then docker tag "$2" "$run/$1"; else docker build -q -t "$run/$1" -f "$root/$3" "$root" >/dev/null; fi
}
derive() { # <name> <image> <Dockerfile lines>
    printf 'FROM %s\n%b\n' "$2" "$3" | docker build -q -t "$run/$1" - >/dev/null
}
echo "== Images"
if [ -z "${PYTHON_IMAGE:-}" ] && ! docker image inspect "$last_python" >/dev/null 2>&1; then
    docker pull -q "$last_python" >/dev/null
fi
take src-python "${PYTHON_IMAGE:-$last_python}"
take src-go "${GO_IMAGE:-}" backend/Dockerfile
derive src-go-new "$run/src-go" 'LABEL version=new'
# Never healthy: it answers on another port
derive src-go-broken "$run/src-go" 'CMD ["serve", "--port", "8009"]'
# The frontend's nginx with its real settings, without the page
cp "$root/nginx.conf" "$tmp/nginx/"
nginx="$(sed -n 's/^FROM \(nginx[^ ]*\).*/\1/p' "$root/Dockerfile.frontend")"
for version in one two; do
    printf 'FROM %s\nLABEL version=%s\nCOPY nginx.conf /etc/nginx/conf.d/default.conf\n' "$nginx" "$version" \
        | docker build -q -t "$run/src-frontend-$version" -f - "$tmp/nginx" >/dev/null
done

# --- docker, as the script sees it -------------------------------------------------------------------------------------
# The file "registry" says which image a pull brings for which name, the file "fault" what goes wrong.

real_docker="$(command -v docker)"
cat > "$bin/docker" <<EOF
#!/usr/bin/env bash
tmp="$tmp" docker="$real_docker" v1="${COMPOSE_V1:-}"
EOF
cat >> "$bin/docker" <<'EOF'
called="$(basename "$0") $*"
printf '%s\n' "${called%%$'\n'*}" >> "$tmp/calls"
if [ -n "$v1" ] && [ "$1" = compose ]; then echo "docker: 'compose' is not a docker command" >&2; exit 1; fi
case "$called" in
    *" pull --quiet "*)
        while read -r name image; do "$docker" tag "$image" "$name"; done < "$tmp/registry"
        exit 0 ;;
    # Would remove other projects' images as well
    *" image prune "*) exit 0 ;;
    # The rollback's tag (an image's id onto a name; the :previous tags are not meant)
    "docker tag sha256:"*":latest")
        if [ "$(cat "$tmp/fault" 2>/dev/null)" = tag-fails ]; then echo "made to fail" >&2; exit 1; fi ;;
esac
if [ "$(basename "$0")" = docker-compose ]; then exec "$v1" "$@"; fi
exec "$docker" "$@"
EOF
chmod +x "$bin/docker"
[ -z "${COMPOSE_V1:-}" ] || ln -s docker "$bin/docker-compose"

# --- the app -----------------------------------------------------------------------------------------------------------

cp "$root/scripts/fake_hub.py" "$tmp/hub.py"
chmod 644 "$tmp/hub.py"

compose() { # the same one as the script's: each would replace the other's containers
    local command=("$bin/docker" compose)
    [ -z "${COMPOSE_V1:-}" ] || command=("$bin/docker-compose")
    (cd "$app" && "${command[@]}" -p "$run" "$@")
}
image_id() { docker image inspect -f '{{.Id}}' "$run/$1"; }
running() { docker inspect -f '{{.Image}}' "$run-$1"; } # the image's id of the service's container
health() { docker inspect -f '{{.State.Health.Status}}' "$run-backend"; }
publish() { # <image> <name:tag>: from the next pull on, the name stands for this image
    sed -i "\|^$run/$2 |d" "$tmp/registry"
    echo "$run/$2 $run/$1" >> "$tmp/registry"
}
name_image() { # <name:tag>: the backend's image line in the compose file
    sed -i "s|image: $run/fitness-backend.*|image: $run/$1|" "$app/compose.yaml"
}
healthcheck_for_both() { # the README's line for the way back: the compose file's own one asks "fitness", not in Python
    grep '^ *test: \["CMD-SHELL", "fitness healthcheck ' "$root/README.md" | sed 's/^ */      /' > "$tmp/healthcheck"
    [ "$(wc -l < "$tmp/healthcheck")" = 1 ] || { echo "README.md must give the healthcheck line for both once" >&2; return 1; }
    sed -i -e "/^      test: /{r $tmp/healthcheck" -e 'd}' "$app/compose.yaml"
    grep -q 'fitness healthcheck .*python' "$app/compose.yaml"
}
api() { # <curl arguments>: a request as an invented person, once nginx has found the backend
    local _
    for _ in $(seq 60); do
        if curl -fsS --noproxy '*' --max-time 5 -H 'Authorization: Bearer tok-anna' "$@" 2>/dev/null; then return 0; fi
        sleep 0.5
    done
    echo "no answer: $*" >&2
    return 1
}
save_workout() {
    api -o /dev/null -H 'Content-Type: application/json' "$url/workouts" \
        -d "{\"date\":\"$day\",\"exercise_id\":\"pushups\",\"sets\":[{\"reps\":11},{\"reps\":7,\"weight\":2.5}]}"
}
reps() { # of the saved workout, as the backend that runs now answers
    api "$url/workouts/$day" | python3 -c '
import json, sys
print(*(s["reps"] for e in json.load(sys.stdin)["exercises"] for s in e["sets"]))'
}
data_files() { (cd "$app/data" && find . -type f ! -name '*.lock' -print0 | sort -z | xargs -0 sha256sum); }

start() { # <image> <name:tag>: the app with this backend image under this name, one workout saved, nothing to update
    remove_containers
    rm -rf "${app:?}"/* "$app/.env" "$tmp/fault" "$tmp/calls"
    cp "$script" "$app/nas-update.sh"
    # The repository's compose file, with names and a faster healthcheck of this run, and the stand-in hub
    sed -e "s|ghcr.io/frankandreas/gainz/|$run/|" \
        -e '/^    build:/,/^    container_name:/{/container_name/!d}' \
        -e 's/interval: 30s/interval: 2s/' -e 's/start_period: 15s/start_period: 6s/' \
        "$root/docker-compose.prod.yml" > "$app/compose.yaml"
    cat >> "$app/compose.yaml" <<EOF

  hub:
    image: $run/src-python
    container_name: $run-hub
    command: ["python", "/hub.py", "0.0.0.0:8086"]
    volumes:
      - $tmp/hub.py:/hub.py:ro
EOF
    printf 'PUID=%s\nPGID=%s\nPORT=127.0.0.1:%s\nCONTAINER_PREFIX=%s\nHUB_URL=http://%s-hub:8086\n' \
        "$(id -u)" "$(id -g)" "$port" "$run" "$run" > "$app/.env"
    mkdir -p "$app/data"
    : > "$tmp/registry"
    publish src-go fitness-backend:latest
    publish src-python fitness-backend:python
    publish src-frontend-one fitness-frontend:latest
    publish "$1" "$2"
    name_image "$2"
    if [ "$1" = src-python ]; then healthcheck_for_both; fi
    # Only the names in use are on this machine, as on the NAS
    docker rmi "$run/fitness-backend" "$run/fitness-backend:python" "$run/fitness-backend:previous" \
        "$run/fitness-backend-go" "$run/fitness-backend-go:previous" "$run/fitness-frontend:previous" >/dev/null 2>&1 || true
    docker tag "$run/$1" "$run/$2"
    docker tag "$run/src-frontend-one" "$run/fitness-frontend"
    compose up -d hub backend frontend >"$tmp/up.log" 2>&1 || { cat "$tmp/up.log" >&2; return 1; }
    save_workout
}

update() { # [--force]: a night's run of the script; its exit code is in $code, its output in $tmp/out
    : > "$tmp/calls"
    code=0
    env -u COMPOSE_PROJECT_NAME PATH="$bin:$PATH" HEALTH_TIMEOUT=60 bash "$app/nas-update.sh" "$@" \
        >"$tmp/out" 2>&1 || code=$?
}

wrong() {
    echo "   $*"
    echo "   --- the script's output"
    sed 's/^/   | /' "$tmp/out" 2>/dev/null || true
    exit 1
}
is() { [ "$2" = "$3" ] || wrong "$1: expected '$3', got '$2'"; }
says() { grep -qF -- "$1" "$tmp/out" || wrong "the output doesn't say: $1"; }
exit_code() { is "exit code" "$code" "$1"; }
runs() { # <service> <image>
    is "the image of $1" "$(running "$1")" "$(image_id "$2")"
}
pruned() { grep -c ' image prune ' "$tmp/calls" || true; }
backup_name() { basename "$(ls "$app"/data-backups/data-*.tar.gz | tail -n1)"; }
works() { # healthy, and the workout saved before is there
    is "the backend's health" "$(health)" healthy
    is "the saved workout" "$(reps)" "11 7"
}

# --- the cases ---------------------------------------------------------------------------------------------------------

case_readme() { # the README names the Python image these tests go back to
    grep -qF -- "image: $last_python" "$root/README.md" || { echo "   README.md doesn't name $last_python"; return 1; }
}

case_nothing_new() {
    local before
    start src-go fitness-backend:latest
    before=$(docker inspect -f '{{.Id}}' "$run-backend" "$run-frontend")
    update
    exit_code 0
    says "Up to date"
    is "the containers" "$(docker inspect -f '{{.Id}}' "$run-backend" "$run-frontend")" "$before"
    works
    # Recreating without anything new (after an edit of the compose file)
    update --force
    exit_code 0
    says "Update complete"
    grep -q " restart frontend" "$tmp/calls" || wrong "nginx wasn't restarted for the recreated backend"
    works
}

case_switch_to_go() { # from the Python image
    start src-python fitness-backend:python
    name_image fitness-backend:latest
    update
    exit_code 0
    says "Update complete"
    runs backend src-go
    works
    is "fitness-backend:previous" "$(image_id fitness-backend:previous)" "$(image_id src-python)"
    grep -q "workouts/.*/$day.json" <<<"$(tar -tzf "$app/data-backups/$(backup_name)")" || wrong "the backup lacks the workout"
    is "prunes" "$(pruned)" 1
    update
    exit_code 0
    says "Up to date"
}

case_switch_to_python() { # as in the README's "The way back to Python"
    start src-go fitness-backend:latest
    healthcheck_for_both
    name_image fitness-backend:python
    update
    exit_code 0
    says "Update complete"
    runs backend src-python
    works
    is "fitness-backend:previous" "$(image_id fitness-backend:previous)" "$(image_id src-go)"
}

case_drop_backend_go() { # the name from the time of both backends, for the same image; --force makes the new one stick
    start src-go fitness-backend-go:latest
    name_image fitness-backend:latest
    update --force
    exit_code 0
    says "Update complete"
    is "the container's image name" "$(docker inspect -f '{{.Config.Image}}' "$run-backend")" "$run/fitness-backend:latest"
    works
    publish src-go-new fitness-backend:latest
    update
    exit_code 0
    runs backend src-go-new
    works
    is "fitness-backend:previous" "$(image_id fitness-backend:previous)" "$(image_id src-go)"
}

case_new_image() { # a newer image under the same name
    start src-go fitness-backend:latest
    publish src-go-new fitness-backend:latest
    update
    exit_code 0
    runs backend src-go-new
    works
    is "fitness-backend:previous" "$(image_id fitness-backend:previous)" "$(image_id src-go)"
}

case_switch_never_healthy() { # with a new frontend in the same run; both go back
    local data night
    start src-python fitness-backend:python
    name_image fitness-backend:latest
    publish src-go-broken fitness-backend:latest
    publish src-frontend-two fitness-frontend:latest
    data=$(data_files)
    for night in first second; do # the next night pulls the same image again, and it ends the same way
        echo "   - the $night night"
        update
        exit_code 1
        says "Rolled back"
        says "$(backup_name)"
        says "pause the scheduled task"
        runs backend src-python
        runs frontend src-frontend-one
        is "the data" "$(data_files)" "$data"
        is "prunes" "$(pruned)" 0
        # The name the compose file asks for has the old image until the next pull
        is "fitness-backend:latest" "$(image_id fitness-backend:latest)" "$(image_id src-python)"
        works
    done
}

case_new_image_never_healthy() { # under the same name
    local data
    start src-go fitness-backend:latest
    publish src-go-broken fitness-backend:latest
    data=$(data_files)
    update
    exit_code 1
    says "Rolled back"
    says "$(backup_name)"
    runs backend src-go
    is "the data" "$(data_files)" "$data"
    is "prunes" "$(pruned)" 0
    works
}

case_connection_lost() { # the SSH session that started a switch ends while it waits for a backend that never gets healthy
    local pid _
    start src-python fitness-backend:python
    name_image fitness-backend:latest
    publish src-go-broken fitness-backend:latest
    : > "$tmp/calls"
    # Its output goes into a pipe whose reader ends with the first line
    env -u COMPOSE_PROJECT_NAME PATH="$bin:$PATH" HEALTH_TIMEOUT=60 bash "$app/nas-update.sh" > >(head -n 1 >/dev/null) 2>&1 &
    pid=$!
    for _ in $(seq 120); do
        grep -q " up -d " "$tmp/calls" && break
        sleep 0.5
    done
    kill -HUP "$pid"
    code=0
    wait "$pid" || code=$?
    cp "$app/logs/update.log" "$tmp/out"
    exit_code 1
    says "Rolled back"
    runs backend src-python
    works
}

case_rollback_fails() {
    start src-python fitness-backend:python
    name_image fitness-backend:latest
    publish src-go-broken fitness-backend:latest
    echo tag-fails > "$tmp/fault"
    update
    exit_code 1
    says "the rollback failed too"
    says "$(backup_name)"
    is "prunes" "$(pruned)" 0
}

case_no_image() { # a service without an image line
    local before
    start src-go fitness-backend:latest
    before=$(docker inspect -f '{{.Id}}' "$run-backend" "$run-frontend")
    # With "build" instead, so the compose file is still a valid one
    sed -i "s|image: $run/fitness-frontend:latest|build: $tmp/nginx|" "$app/compose.yaml"
    update
    exit_code 1
    says "names no image for frontend"
    is "the containers" "$(docker inspect -f '{{.Id}}' "$run-backend" "$run-frontend")" "$before"
}

cases=("$@")
[ $# -gt 0 ] || cases=(readme nothing_new switch_to_go switch_to_python drop_backend_go new_image switch_never_healthy
    new_image_never_healthy connection_lost rollback_fails no_image)
failed=0
for name in "${cases[@]}"; do
    echo "== $name"
    started=$SECONDS
    set +e
    ( set -e; "case_$name" )
    result=$?
    set -e
    if [ "$result" = 0 ]; then
        echo "   ok ($((SECONDS - started))s)"
    else
        echo "   FAILED ($((SECONDS - started))s)"
        failed=$((failed + 1))
    fi
done
echo "== ${#cases[@]} cases, $failed failed"
[ "$failed" = 0 ]
