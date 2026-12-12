package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoadParsesStreamAndDurations(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(path, []byte(`
server:
  listen: ":8554"
streams:
  - name: camera1
    source: rtsp://camera.example/stream
    output_path: /camera1
    video:
      codec: h265
      resolution: 3840x2160
      fps: 25
      placeholder: offline.jpg
    reconnect:
      initial_delay: 500ms
      max_delay: 3s
    health_check:
      connect_timeout: 2s
      read_timeout: 30s
      frame_timeout: 3s
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Server.Listen != ":8554" {
		t.Fatalf("listen = %q", cfg.Server.Listen)
	}
	if len(cfg.Streams) != 1 {
		t.Fatalf("streams = %d", len(cfg.Streams))
	}
	stream := cfg.Streams[0]
	if stream.Video.Width != 3840 || stream.Video.Height != 2160 {
		t.Fatalf("resolution = %dx%d", stream.Video.Width, stream.Video.Height)
	}
	if stream.Reconnect.InitialDelay != 500*time.Millisecond {
		t.Fatalf("initial delay = %v", stream.Reconnect.InitialDelay)
	}
	if stream.HealthCheck.FrameTimeout != 3*time.Second {
		t.Fatalf("frame timeout = %v", stream.HealthCheck.FrameTimeout)
	}
	if stream.HealthCheck.ReadTimeout != 30*time.Second {
		t.Fatalf("read timeout = %v", stream.HealthCheck.ReadTimeout)
	}
}

func TestLoadRejectsDuplicateOutputPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(path, []byte(`
server:
  listen: ":8554"
streams:
  - name: one
    source: rtsp://camera.example/one
    output_path: /camera
    video: {codec: h264, resolution: 1920x1080, fps: 15, placeholder: offline.jpg}
    reconnect: {initial_delay: 500ms, max_delay: 3s}
    health_check: {connect_timeout: 2s, frame_timeout: 3s}
  - name: two
    source: rtsp://camera.example/two
    output_path: camera
    video: {codec: h264, resolution: 1920x1080, fps: 15, placeholder: offline.jpg}
    reconnect: {initial_delay: 500ms, max_delay: 3s}
    health_check: {connect_timeout: 2s, frame_timeout: 3s}
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	_, err = Load(path)
	if err == nil {
		t.Fatal("Load() succeeded with duplicate output paths")
	}
}

func TestLoadRejectsUnsupportedCodec(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(path, []byte(`
server: {listen: ":8554"}
streams:
  - name: camera
    source: rtsp://camera.example/stream
    output_path: camera
    video: {codec: vp9, resolution: 1920x1080, fps: 15, placeholder: offline.jpg}
    reconnect: {initial_delay: 500ms, max_delay: 3s}
    health_check: {connect_timeout: 2s, frame_timeout: 3s}
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() succeeded with unsupported codec")
	}
}

func TestLoadParsesRTMPOutputsAndAppliesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(path, []byte(`
server: {listen: ":8554"}
streams:
  - name: camera
    source: rtsp://camera.example/stream
    output_path: camera
    video: {codec: h264, resolution: 1920x1080, fps: 25, placeholder: offline.jpg}
    reconnect: {initial_delay: 500ms, max_delay: 3s}
    health_check: {connect_timeout: 2s, frame_timeout: 3s}
    rtmp_outputs:
      - url: rtmp://stream.example/live/camera
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	outputs := cfg.Streams[0].RTMPOutputs
	if len(outputs) != 1 {
		t.Fatalf("RTMP outputs = %d", len(outputs))
	}
	if outputs[0].VideoCodec != "copy" {
		t.Fatalf("video codec = %q", outputs[0].VideoCodec)
	}
	if outputs[0].Reconnect.InitialDelay != time.Second || outputs[0].Reconnect.MaxDelay != 10*time.Second {
		t.Fatalf("reconnect = %v/%v", outputs[0].Reconnect.InitialDelay, outputs[0].Reconnect.MaxDelay)
	}
}

func TestLoadRejectsRTMPTranscoding(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	err := os.WriteFile(path, []byte(`
server: {listen: ":8554"}
streams:
  - name: tapo
    source: rtsp://camera.example/tapo
    output_path: tapo
    video: {codec: h265, resolution: 3840x2160, fps: 25, placeholder: offline.jpg}
    reconnect: {initial_delay: 500ms, max_delay: 3s}
    health_check: {connect_timeout: 2s, frame_timeout: 3s}
    rtmp_outputs:
      - url: rtmp://stream.example/live/tapo
        video_codec: libx264
`), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() accepted RTMP transcoding")
	}
}
