package rtmp

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestBuildArgsCopiesVideoWithoutTranscoding(t *testing.T) {
	args := BuildArgs(Config{
		InputURL:  "rtsp://127.0.0.1:8554/tapo",
		OutputURL: "rtmp://stream.example/live/tapo",
	})

	if !containsPair(args, "-c:v", "copy") {
		t.Fatalf("args do not copy video: %q", args)
	}
	if slices.Contains(args, "libx264") || slices.Contains(args, "h264_videotoolbox") {
		t.Fatalf("args contain a transcoder: %q", args)
	}
	if !containsPair(args, "-f", "flv") {
		t.Fatalf("args do not use FLV: %q", args)
	}
}

func TestBuildArgsAddsSilentAACAudioForYouTubeCompatibility(t *testing.T) {
	args := BuildArgs(Config{
		InputURL:  "rtsp://127.0.0.1:8554/terrace",
		OutputURL: "rtmp://stream.example/live/terrace",
	})

	for _, pair := range [][2]string{
		{"-map", "1:a:0"},
		{"-c:a", "aac"},
		{"-b:a", "128k"},
		{"-ar", "44100"},
	} {
		if !containsPair(args, pair[0], pair[1]) {
			t.Fatalf("args missing %q %q: %q", pair[0], pair[1], args)
		}
	}
	if !slices.Contains(args, "anullsrc=channel_layout=stereo:sample_rate=44100") {
		t.Fatalf("args do not generate silent audio: %q", args)
	}
}

func containsPair(values []string, first, second string) bool {
	for i := 0; i+1 < len(values); i++ {
		if values[i] == first && values[i+1] == second {
			return true
		}
	}
	return false
}

type fakeRunner struct {
	calls atomic.Int32
}

func (r *fakeRunner) Run(ctx context.Context, _ string, _ []string, _ io.Writer) error {
	call := r.calls.Add(1)
	if call < 3 {
		return errors.New("publisher failed")
	}
	<-ctx.Done()
	return ctx.Err()
}

func TestPublisherReconnectsAfterFFmpegExits(t *testing.T) {
	runner := &fakeRunner{}
	publisher := newPublisher(Config{
		FFmpegPath:   "ffmpeg",
		InputURL:     "rtsp://127.0.0.1:8554/camera",
		OutputURL:    "rtmp://stream.example/live/camera",
		InitialDelay: time.Millisecond,
		MaxDelay:     2 * time.Millisecond,
	}, log.New(io.Discard, "", 0), runner)

	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	if err := publisher.Run(ctx); err != nil {
		t.Fatalf("Run() error = %v", err)
	}
	if calls := runner.calls.Load(); calls < 3 {
		t.Fatalf("runner calls = %d", calls)
	}
}

func TestRedactingWriterHidesRTMPURLAcrossWrites(t *testing.T) {
	const secretURL = "rtmp://stream.example/live/private-key"
	var output bytes.Buffer
	writer := newRedactingWriter(&output, secretURL)
	_, _ = writer.Write([]byte("failed: rtmp://stream.example/live/private-"))
	_, _ = writer.Write([]byte("key\n"))
	writer.Flush()

	if strings.Contains(output.String(), secretURL) || strings.Contains(output.String(), "private-key") {
		t.Fatalf("secret leaked in %q", output.String())
	}
	if !strings.Contains(output.String(), "[REDACTED]") {
		t.Fatalf("redaction marker missing in %q", output.String())
	}
}
