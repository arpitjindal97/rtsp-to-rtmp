# syntax=docker/dockerfile:1.7

FROM golang:1.26.5-alpine AS builder

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY cmd ./cmd
COPY internal ./internal

RUN go vet ./...

RUN CGO_ENABLED=0 GOOS=linux go build \
    -trimpath \
    -ldflags="-s -w" \
    -o /out/rtsp-go \
    ./cmd/rtsp-go

FROM alpine:3.23

RUN apk add --no-cache ca-certificates ffmpeg tzdata \
    && addgroup -S app \
    && adduser -S -G app app \
    && mkdir -p /config \
    && chown app:app /config

COPY --from=builder /out/rtsp-go /usr/local/bin/rtsp-go

USER app
WORKDIR /config

EXPOSE 8554/tcp

STOPSIGNAL SIGTERM

ENTRYPOINT ["/usr/local/bin/rtsp-go"]
CMD ["-config", "/config/config.yaml"]
