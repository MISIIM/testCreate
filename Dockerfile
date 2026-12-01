# ---------- ساخت ----------
FROM golang:1.23-alpine AS build

WORKDIR /src

# وابستگی‌ها وندور شده‌اند؛ برای ساخت به شبکه نیازی نیست.
COPY go.mod go.sum ./
COPY vendor ./vendor
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web

RUN CGO_ENABLED=0 go build -mod=vendor -trimpath \
    -ldflags="-s -w -X main.version=docker" \
    -o /out/omegaform ./cmd/server

# ---------- اجرا ----------
FROM alpine:3.20

RUN apk add --no-cache ca-certificates tzdata wget \
    && adduser -D -u 10001 -h /var/lib/omegaform omegaform \
    && mkdir -p /var/lib/omegaform/media \
    && chown -R omegaform:omegaform /var/lib/omegaform

COPY --from=build /out/omegaform /usr/local/bin/omegaform

USER omegaform
WORKDIR /var/lib/omegaform

EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=3s --start-period=10s --retries=3 \
    CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1

ENTRYPOINT ["/usr/local/bin/omegaform"]
