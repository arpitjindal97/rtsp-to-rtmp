package rtspin

import (
	"context"
	"fmt"
	"net"
	"slices"
	"testing"
	"time"

	"github.com/arpitjindal97/rtsp-go/internal/audio"
	"github.com/arpitjindal97/rtsp-go/internal/placeholder"
	"github.com/arpitjindal97/rtsp-go/internal/rtspout"
	streamframe "github.com/arpitjindal97/rtsp-go/internal/stream"
)

func TestBuildSourceArgsUsesOneRTSPInputForVideoAndAudio(t *testing.T) {
	args := BuildSourceArgs("rtsp://camera.example/stream", 30*time.Second)
	if got := countArg(args, "-i"); got != 1 {
		t.Fatalf("input count = %d, want 1: %q", got, args)
	}
	for _, pair := range [][2]string{
		{"-timeout", "30000000"},
		{"-map", "0:v:0"},
		{"-c:v", "copy"},
		{"-map", "0:a:0?"},
		{"-c:a", "aac"},
		{"-ar", "44100"},
		{"-ac", "2"},
		{"-f", "mpegts"},
	} {
		if !containsArgPair(args, pair[0], pair[1]) {
			t.Fatalf("args missing %q %q: %q", pair[0], pair[1], args)
		}
	}
	if slices.Contains(args, "-vn") || slices.Contains(args, "-an") {
		t.Fatalf("args disable a required media type: %q", args)
	}
}

func TestReaderReceivesH265Frames(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	server := rtspout.NewServer(address)
	output, err := server.Add("source", "h265")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	videoAU, err := placeholder.Generate(ctx, placeholder.Config{
		Codec: "h265", Width: 320, Height: 180, FPS: 25, Path: "../../offline.jpg",
	})
	if err != nil {
		t.Fatal(err)
	}
	audioAU, err := audio.GenerateSilence(ctx, "ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	go func() {
		videoTicker := time.NewTicker(40 * time.Millisecond)
		audioTicker := time.NewTicker(time.Second * 1024 / audio.SampleRate)
		defer videoTicker.Stop()
		defer audioTicker.Stop()
		for {
			select {
			case now := <-videoTicker.C:
				_ = output.WriteAU(videoAU, now)
			case now := <-audioTicker.C:
				_ = output.WriteAudio([][]byte{audioAU}, now)
			case <-ctx.Done():
				return
			}
		}
	}()

	frames := make(chan streamframe.Frame, 1)
	audioFrames := make(chan []byte, 1)
	reader := Reader{
		URL:            fmt.Sprintf("rtsp://%s/source", address),
		Codec:          "h265",
		ConnectTimeout: 5 * time.Second,
		ReadTimeout:    5 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- reader.Run(ctx, frames, audioFrames) }()

	var gotVideo, gotAudio bool
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	for !gotVideo || !gotAudio {
		select {
		case frame := <-frames:
			if !frame.RandomAccess {
				t.Fatal("received frame is not random access")
			}
			gotVideo = true
		case frame := <-audioFrames:
			if len(frame) == 0 {
				t.Fatal("received empty audio frame")
			}
			gotAudio = true
		case err := <-errCh:
			t.Fatalf("Reader.Run() error = %v", err)
		case <-timer.C:
			t.Fatalf("timed out waiting for media: video=%v audio=%v", gotVideo, gotAudio)
		}
	}
}

func countArg(values []string, target string) int {
	count := 0
	for _, value := range values {
		if value == target {
			count++
		}
	}
	return count
}

func containsArgPair(values []string, first, second string) bool {
	for i := 0; i+1 < len(values); i++ {
		if values[i] == first && values[i+1] == second {
			return true
		}
	}
	return false
}
