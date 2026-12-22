# Built from the repository root (CI builds every image with context "."):
#   docker build -f backend-go/Dockerfile .
# Stage 1: build a static binary (no cgo)
FROM golang:1.27.5-alpine AS build

WORKDIR /src
COPY backend-go/go.mod backend-go/go.sum ./
RUN go mod download
COPY backend-go/ .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /fitness ./cmd/fitness

# Stage 2: the binary on Alpine; ca-certificates for a hub behind https
FROM alpine:3.25

# Non-root user (999:999, as in the Python image), and the data folder mounted as a volume. Alpine gives the group id
# 999 to "ping", which nothing here needs. Compose can run the container as another user instead (PUID/PGID, see the
# README).
RUN apk add --no-cache ca-certificates \
    && delgroup ping \
    && addgroup -S -g 999 appgroup && adduser -S -D -H -u 999 -G appgroup appuser \
    && mkdir -p /app/backend/data && chown appuser:appgroup /app/backend/data

COPY --from=build /fitness /usr/local/bin/fitness

WORKDIR /app
USER appuser

EXPOSE 8000

# No HEALTHCHECK here: compose decides ("fitness healthcheck" answers it, over HTTP)
ENTRYPOINT ["fitness"]
CMD ["serve"]
