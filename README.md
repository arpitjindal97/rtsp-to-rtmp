# rtsp-go

An RTSP video proxy that keeps downstream client sessions alive when an upstream camera fails and can publish each post-failover stream to independent RTMP or RTMPS destinations. It forwards encoded H.264 or H.265 access units without transcoding. When source frames stop, it publishes an encoded static image and switches back after the source supplies a random-access frame.

## Requirements

- Docker Desktop or Docker Engine with Docker Compose

Go and FFmpeg are installed inside the image stages; neither is required on the host.

## Run

`config.yaml` and `offline.jpg` are mounted read-only and are not copied into the image. This keeps RTMP stream keys out of Docker image layers.

```sh
docker compose up --build -d
```

The Compose file defaults to native `linux/arm64` images for this Mac. On an Intel/AMD64 host, run `DOCKER_PLATFORM=linux/amd64 docker compose up --build -d` instead.

The Go binary is compiled by the multi-stage `Dockerfile`, and the service runs only inside the container. Check its state and logs with:

```sh
docker compose ps
docker compose logs -f rtsp-go
```

Stop it with:

```sh
docker compose down
```

The included configuration publishes five local RTSP paths:

```text
rtsp://localhost:8554/tapo
rtsp://localhost:8554/maingate
rtsp://localhost:8554/terrace
rtsp://localhost:8554/backstairs
rtsp://localhost:8554/parking
```

Force TCP when testing:

```sh
ffplay -rtsp_transport tcp rtsp://localhost:8554/tapo
```

## RTMP outputs

Add one or more destinations to an individual stream. An empty list disables RTMP publishing for that stream:

```yaml
rtmp_outputs:
  - url: rtmp://stream.example/live/camera-key
    reconnect:
      initial_delay: 1s
      max_delay: 10s
```

RTMP publishing always uses stream copy. The `tapo` stream therefore remains H.265 end to end and cannot be transcoded by this program. Its RTMP destination must support HEVC in Enhanced RTMP/FLV; a conventional H.264-only RTMP service will reject it.

Each destination is supervised independently. If FFmpeg exits or the destination disconnects, the program restarts only that publisher with exponential backoff. RTMP reads the stable local RTSP output, so it receives the same source/placeholder/source failover sequence as RTSP clients. Video is copied unchanged. Source audio is normalized to 44.1 kHz stereo AAC, published on both RTSP and RTMP, and replaced with encoded silence while the source is unavailable. Destination URLs are redacted from FFmpeg error logs because they commonly contain stream keys.

Each source uses one RTSP connection for both video and audio. `health_check.connect_timeout` limits how long startup may take before the first video frame arrives, `health_check.read_timeout` controls the RTSP socket inactivity timeout, and `health_check.frame_timeout` controls when the stable output switches to its placeholder. Keep the read timeout substantially longer than the frame timeout so a brief network pause does not reconnect the source.

## Build

The image build downloads dependencies, runs Go vet, then compiles a stripped Linux binary in the builder stage:

```sh
docker compose build
```

## Behaviour

- The downstream RTSP server and client session remain alive across upstream failures.
- Video and audio share one upstream RTSP connection per configured stream.
- Missing source frames trigger the placeholder after `health_check.frame_timeout`.
- Reconnection uses exponential backoff bounded by `reconnect.max_delay`.
- The proxy waits for a source random-access frame before switching back.
- RTP sequence numbers and timestamps are regenerated continuously, preventing discontinuities when switching.
- Source video is repacketized but not decoded or transcoded.
- RTMP outputs always use stream copy and do not transcode.
- A failed RTMP destination does not stop RTSP or any other RTMP publisher.
- RTSP and RTMP carry 44.1 kHz stereo AAC source audio, with silence during source outages.

The configured codec, resolution and frame rate must describe the source. The placeholder is encoded with those values so clients do not see a format change during failover.
