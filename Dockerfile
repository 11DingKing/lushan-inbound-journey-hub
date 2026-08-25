# syntax=docker/dockerfile:1
FROM golang:1.24-bookworm AS build

WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o /out/journey-server ./cmd/server

FROM debian:bookworm-slim
RUN apt-get update \
    && apt-get install -y --no-install-recommends ca-certificates curl \
    && rm -rf /var/lib/apt/lists/* \
    && useradd --system --uid 10001 --create-home journey \
    && mkdir -p /data \
    && chown journey:journey /data
COPY --from=build /out/journey-server /usr/local/bin/journey-server
USER journey
WORKDIR /data
ENV LISTEN_ADDR=:8080 DATABASE_PATH=/data/journey.db
EXPOSE 8080
HEALTHCHECK --interval=5s --timeout=2s --start-period=10s --retries=6 CMD curl --fail --silent http://127.0.0.1:8080/healthz >/dev/null || exit 1
ENTRYPOINT ["/usr/local/bin/journey-server"]
