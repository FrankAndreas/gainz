#!/bin/bash
# Nightly auto-update for a Fitness Tracker Docker deployment (e.g. on a Synology NAS).
#
# Pulls the app images (backend, frontend) and, only if a newer image was
# published or the compose file names another one, backs up the data folder,
# recreates the app containers and waits until the backend is healthy. If it
# doesn't get healthy, the previous images are put back (rollback); the data is
# not. That also works between the Python and the Go backend, in both
# directions. Without a new image it only checks that the backend is healthy.
# The compose/.env configuration is never changed by this script.
#
# Usage:   nas-update.sh [--force] [APP_DIR]
#   APP_DIR  folder containing the compose file (compose.yaml, docker-compose.yml, ...)
#            (default: the folder this script is in)
#   --force  recreate the app containers even if no new image was pulled
#            (e.g. after editing the compose file)
#
# Exit codes: 0 = up to date or updated successfully, 1 = failure (including a
#             backend that isn't healthy, and an update that was rolled back).
# See "Automatic updates" in the README for the Task Scheduler setup.

set -uo pipefail

# Task Scheduler runs with a minimal PATH; Docker lives in /usr/local/bin on DSM
export PATH="$PATH:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

APP_SERVICES="backend frontend"
BACKUP_KEEP=5        # always keep at least the newest 5 backups
BACKUP_MIN_DAYS=7    # and every backup younger than 7 days
HEALTH_TIMEOUT=${HEALTH_TIMEOUT:-300}

FORCE=0
APP_DIR=""
for arg in "$@"; do
    case "$arg" in
        --force) FORCE=1 ;;
        -h|--help) sed -n '2,/^$/{/^#/p;}' "$0"; exit 0 ;;
        *) APP_DIR="$arg" ;;
    esac
done
APP_DIR="${APP_DIR:-$(cd "$(dirname "$0")" && pwd)}"
cd "$APP_DIR" || { echo "Cannot cd to $APP_DIR"; exit 1; }

LOG_DIR="$APP_DIR/logs"
BACKUP_DIR="$APP_DIR/data-backups"
mkdir -p "$LOG_DIR" "$BACKUP_DIR"
LOG_FILE="$LOG_DIR/update.log"

log() { echo "$(date '+%Y-%m-%d %H:%M:%S') $*" | tee -a "$LOG_FILE"; }
fail() { log "FAILED: $*"; exit 1; }

# Only one run at a time (mkdir is atomic; flock isn't available everywhere)
LOCK_DIR="$APP_DIR/.update.lock"
if ! mkdir "$LOCK_DIR" 2>/dev/null; then
    log "Another update is running (remove $LOCK_DIR if it is stale)"
    exit 1
fi
trap 'rmdir "$LOCK_DIR"' EXIT

compose_file=""
for f in compose.yaml compose.yml docker-compose.yaml docker-compose.yml; do
    [ -f "$f" ] && { compose_file=$f; break; }
done
[ -n "$compose_file" ] || fail "no compose file (compose.yaml or docker-compose.yml) in $APP_DIR"

if docker compose version >/dev/null 2>&1; then
    COMPOSE=(docker compose)
elif command -v docker-compose >/dev/null 2>&1; then
    COMPOSE=(docker-compose)
else
    fail "neither 'docker compose' nor 'docker-compose' found"
fi

# Reuse the project name of the running stack, so a project created in the
# Container Manager UI isn't duplicated under the folder name
if [ -z "${COMPOSE_PROJECT_NAME:-}" ]; then
    backend_id=$("${COMPOSE[@]}" ps -q backend 2>/dev/null | head -n1)
    # The container name comes from CONTAINER_PREFIX in .env (a second instance uses its own)
    prefix=$(sed -n 's/^CONTAINER_PREFIX=//p' .env 2>/dev/null | tail -n1 | tr -d "\"' \r")
    backend_name="${prefix:-fitness}-backend"
    [ -z "$backend_id" ] && backend_id=$(docker ps -aq --filter name="^${backend_name}\$" | head -n1)
    if [ -n "$backend_id" ]; then
        project=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project" }}' "$backend_id" 2>/dev/null)
        workdir=$(docker inspect -f '{{ index .Config.Labels "com.docker.compose.project.working_dir" }}' "$backend_id" 2>/dev/null)
        # Never take over a stack that was started from another folder
        if [ -n "$workdir" ] && [ "$(cd "$workdir" 2>/dev/null && pwd -P)" != "$(pwd -P)" ]; then
            fail "$backend_name belongs to the stack in $workdir, not $APP_DIR; run the script from that folder or set COMPOSE_PROJECT_NAME"
        fi
        [ -n "$project" ] && export COMPOSE_PROJECT_NAME="$project"
    fi
fi
compose() { "${COMPOSE[@]}" "$@"; }

# Container of a service, running or stopped (running_container_of: running only)
container_of() { compose ps -a -q "$1" 2>/dev/null | head -n1; }
running_container_of() { compose ps -q "$1" 2>/dev/null | head -n1; }

backend_status() {
    docker inspect -f '{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}' "$(container_of backend)" 2>/dev/null
}

# Wait up to $HEALTH_TIMEOUT seconds for the backend's Docker healthcheck;
# leaves the last status in $status
wait_healthy() {
    local deadline=$(( $(date +%s) + HEALTH_TIMEOUT ))
    status=""
    while [ "$(date +%s)" -lt "$deadline" ]; do
        status=$(backend_status)
        [ "$status" = "healthy" ] && return 0
        sleep 10
    done
    return 1
}

image_id() { docker image inspect -f '{{.Id}}' "$1" 2>/dev/null; }

# The image the compose file names for a service, with the values of .env filled
# in. Read from "compose config", as docker-compose 1.29 can't print the images
# alone. The levels are told apart by their indentation, whatever its width
wanted_image() {
    compose config 2>>"$LOG_FILE" | awk -v want="$1:" -v quotes="[\"']" '
        { sub(/[ \t\r]+$/, "") }
        /^[^ #]/ { services = ($0 == "services:"); level = 0; found = 0; next }
        !services || !NF { next }
        { depth = match($0, /[^ ]/) - 1 }
        !level { level = depth }
        depth == level { found = ($1 == want); field = 0; next }
        found && !field { field = depth }
        found && depth == field && $1 == "image:" { gsub(quotes, "", $2); print $2 }'
}

# True if the service's container is missing or runs another image than the one
# the compose file names: a newer one under the same name, or another name
needs_update() {
    local cid running wanted name=wanted_$1
    cid=$(container_of "$1")
    [ -z "$cid" ] && return 0
    running=$(docker inspect -f '{{.Image}}' "$cid") || return 0
    wanted=$(image_id "${!name}") || return 0
    [ "$running" != "$wanted" ]
}

# What each updated service ran before: "service image-id name-in-the-compose-file"
previous=()

# Puts the images from before back under the names the compose file asks for and
# starts them; false with the reason in $why
roll_back() {
    local entry service id name
    for entry in "${previous[@]}"; do
        read -r service id name <<<"$entry"
        docker tag "$id" "$name" >>"$LOG_FILE" 2>&1 || { why="could not tag the previous $service image as $name"; return 1; }
        log "Rolling back $service: $name is the previous image again"
    done
    compose up -d $APP_SERVICES >>"$LOG_FILE" 2>&1 || { why="docker compose up failed"; return 1; }
    compose restart frontend >>"$LOG_FILE" 2>&1 || { why="restarting frontend failed"; return 1; }
    wait_healthy || { why="backend not healthy after ${HEALTH_TIMEOUT}s (status: ${status:-unknown})"; return 1; }
    for entry in "${previous[@]}"; do
        read -r service id name <<<"$entry"
        [ "$(docker inspect -f '{{.Image}}' "$(container_of "$service")" 2>/dev/null)" = "$id" ] \
            || { why="$service doesn't run its previous image"; return 1; }
    done
}

# Known before anything is touched: without an image there is nothing to compare
for service in $APP_SERVICES; do
    image=$(wanted_image "$service")
    [ -n "$image" ] || fail "the compose file ($compose_file) names no image for $service, or 'compose config' failed (see $LOG_FILE)"
    printf -v "wanted_$service" '%s' "$image"
done

log "Checking for updates in $APP_DIR (project: ${COMPOSE_PROJECT_NAME:-default})"
compose pull --quiet $APP_SERVICES >>"$LOG_FILE" 2>&1 || fail "docker pull failed (network or registry login?)"

changed=""
for service in $APP_SERVICES; do
    needs_update "$service" && changed="$changed $service"
done

if [ -z "$changed" ] && [ "$FORCE" -eq 0 ]; then
    # Nothing to install, but report a broken app (e.g. a backend crash-looping
    # after a change to .env) instead of calling it up to date
    if ! wait_healthy; then
        compose logs --tail 50 backend >>"$LOG_FILE" 2>&1
        fail "up to date, but the backend is not healthy (status: ${status:-unknown}); last logs in $LOG_FILE. If an update was cut off before this, go back as under 'Rolling back' in the README"
    fi
    log "Up to date"
    exit 0
fi
log "Updating:${changed:- (forced)}"

# From here on the run finishes, or goes back, also when the SSH connection that
# started it is lost (deploy-nas.sh): the next run would only find a broken app
trap '' HUP PIPE

# Back up the data first: a new version may change it when it starts.
# The data is plain JSON files in ./data (the compose file's bind mount); the
# backend writes each file atomically, so archiving the folder gives a usable copy.
stamp=$(date '+%Y%m%d-%H%M%S')
about_backup="There was no data to back up."
if [ ! -d "$APP_DIR/data" ] || [ -z "$(ls -A "$APP_DIR/data" 2>/dev/null)" ]; then
    log "No data to back up yet (./data is missing or empty)"
else
    backup="$BACKUP_DIR/data-$stamp.tar.gz"
    if tar -czf "$backup" -C "$APP_DIR" data && tar -tzf "$backup" >/dev/null; then
        log "Data backup: $backup"
        about_backup="Data backup from before the update: $backup."
        # Delete a backup only if it is beyond the newest $BACKUP_KEEP and older than $BACKUP_MIN_DAYS days
        ls -1t "$BACKUP_DIR"/data-*.tar.gz 2>/dev/null | tail -n +$((BACKUP_KEEP + 1)) | while read -r old; do
            if [ -n "$(find "$old" -mmin +$((BACKUP_MIN_DAYS * 24 * 60)))" ]; then
                rm -f "$old" && log "Removed old backup $(basename "$old")"
            fi
        done
    else
        rm -f "$backup"
        fail "data backup failed, not updating"
    fi
fi

# Keep the running images as :previous, so pruning can't remove them and a
# rollback stays possible (see "Rolling back" in the README). With a new image
# name in the compose file, :previous belongs to the old name
for service in $changed; do
    cid=$(container_of "$service")
    [ -z "$cid" ] && continue
    running=$(docker inspect -f '{{.Image}}' "$cid")
    name=wanted_$service
    [ "$running" != "$(image_id "${!name}")" ] && previous+=("$service $running ${!name}")
    image=$(docker inspect -f '{{.Config.Image}}' "$cid")
    image=${image%@*}
    case "${image##*/}" in *:*) image=${image%:*} ;; esac    # a ":" before the last "/" is a registry's port
    docker tag "$running" "$image:previous" && log "Kept current $service image as $image:previous"
done

# "compose up" fails as well when the backend doesn't get healthy, as the frontend waits for it
problem=""
compose up -d $APP_SERVICES >>"$LOG_FILE" 2>&1 || problem="docker compose up failed (backend status: $(backend_status))"
# nginx resolves the backend's address once at startup; a recreated backend may have a new one (with --force, too)
if [ -z "$problem" ]; then
    case "$changed:$FORCE" in
        *backend*|*:1) compose restart frontend >>"$LOG_FILE" 2>&1 || problem="restarting frontend failed" ;;
    esac
fi
if [ -z "$problem" ] && ! wait_healthy; then
    problem="backend not healthy after ${HEALTH_TIMEOUT}s (status: ${status:-unknown})"
fi

if [ -n "$problem" ]; then
    compose logs --tail 50 backend >>"$LOG_FILE" 2>&1
    [ ${#previous[@]} -gt 0 ] || fail "$problem; last logs in $LOG_FILE. There is no other image to go back to. $about_backup"
    log "$problem; going back to the previous images (last logs in $LOG_FILE)"
    if ! roll_back; then
        compose logs --tail 50 backend >>"$LOG_FILE" 2>&1
        fail "$problem, and the rollback failed too ($why): the app may be down, see $LOG_FILE. $about_backup"
    fi
    fail "$problem. Rolled back: the previous images run again and the backend is healthy. The data was not put back. $about_backup The names in $compose_file point to the previous images only until the next pull: the next run pulls the new image and tries again, so set the image line back or pause the scheduled task until it is fixed"
fi

# Remove superseded (dangling) images to save disk space
docker image prune -f >/dev/null 2>&1

log "Update complete, backend healthy"
