# syntax=docker/dockerfile:1

FROM golang:1.27-bookworm AS builder

WORKDIR /src
COPY go.mod ./
RUN go mod download || true
COPY . .
RUN go mod tidy && CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/actilo ./cmd/actilo

FROM debian:bookworm-slim

ENV DEBIAN_FRONTEND=noninteractive \
    DISPLAY=:99 \
    ACTILO_DRIVER=x11 \
    ACTILO_PROVIDER=mock \
    ACTILO_LISTEN=:8080 \
    ACTILO_TRUST_DESKTOP=true

RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates \
    curl \
    xvfb \
    openbox \
    xdotool \
    scrot \
    xclip \
    x11-apps \
    x11-utils \
    xterm \
    fonts-dejavu-core \
  && rm -rf /var/lib/apt/lists/*

RUN useradd -m -u 10001 -s /bin/bash actilo

COPY --from=builder /out/actilo /usr/local/bin/actilo
COPY docker/entrypoint.sh /usr/local/bin/actilo-entrypoint.sh
RUN chmod +x /usr/local/bin/actilo-entrypoint.sh

USER actilo
WORKDIR /home/actilo
EXPOSE 8080

HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 \
  CMD curl -fsS http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/actilo-entrypoint.sh"]
CMD ["serve"]
