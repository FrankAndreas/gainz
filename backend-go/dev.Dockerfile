# Development image for the Go backend: the Go toolchain.
# Built by scripts/go-dev.sh and by CI, so tests run in the same environment everywhere.
FROM golang:1.27.5-trixie

# Cache folder for the named volume scripts/go-dev.sh mounts; writable for whichever user the container runs as
# (a new volume takes over this folder's permissions)
RUN mkdir -m 1777 /go-cache
