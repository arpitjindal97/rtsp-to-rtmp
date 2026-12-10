# rtsp-go

An RTSP video proxy that keeps downstream client sessions alive when an upstream camera fails. It forwards encoded H.264 or H.265 access units without transcoding. When source frames stop, it publishes an encoded static image on the same RTSP session and switches back after the source supplies a random-access frame.

## Requirements

- Go 1.24 or newer
- `ffmpeg` in `PATH` (used once at startup to encode the placeholder image)

## Run

```sh
go run ./cmd/rtsp-go -config config.yaml
```

The included configuration publishes:

```text
rtsp://localhost:8554/tapo
```

Force TCP when testing:

```sh
ffplay -rtsp_transport tcp rtsp://localhost:8554/tapo
```

## Build and test

```sh
go test ./...
go test -race ./...
go vet ./...
go build -o rtsp-go ./cmd/rtsp-go
```

## Behaviour

- The downstream RTSP server and client session remain alive across upstream failures.
- Missing source frames trigger the placeholder after `health_check.frame_timeout`.
- Reconnection uses exponential backoff bounded by `reconnect.max_delay`.
- The proxy waits for a source random-access frame before switching back.
- RTP sequence numbers and timestamps are regenerated continuously, preventing discontinuities when switching.
- Source video is repacketized but not decoded or transcoded.
- The current implementation is video-only; upstream audio is intentionally omitted.

The configured codec, resolution and frame rate must describe the source. The placeholder is encoded with those values so clients do not see a format change during failover.
