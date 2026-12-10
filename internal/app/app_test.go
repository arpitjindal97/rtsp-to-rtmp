package app

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"

	"github.com/arpitjindal97/rtsp-go/internal/config"
	"github.com/arpitjindal97/rtsp-go/internal/rtspout"
)

func TestAppKeepsClientConnectedAcrossSourceFailureAndRecovery(t *testing.T) {
	sourceAddress := freeAddress(t)
	outputAddress := freeAddress(t)
	placeholderPath := writeJPEG(t)

	sourceServer, stopSource := startSource(t, sourceAddress)
	defer func() {
		if sourceServer != nil {
			stopSource()
		}
	}()

	cfg := &config.Config{
		Server: config.ServerConfig{Listen: outputAddress},
		Streams: []config.StreamConfig{{
			Name:       "camera1",
			Source:     fmt.Sprintf("rtsp://%s/source", sourceAddress),
			OutputPath: "camera1",
			Video: config.VideoConfig{
				Codec: "h265", Width: 320, Height: 180, FPS: 20, Placeholder: placeholderPath,
			},
			Reconnect: config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			HealthCheck: config.HealthConfig{
				ConnectTimeout: 200 * time.Millisecond,
				FrameTimeout:   150 * time.Millisecond,
			},
		}},
	}

	application, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- application.Run(ctx) }()

	frames, closeClient := readOutput(t, fmt.Sprintf("rtsp://%s/camera1", outputAddress))
	defer closeClient()

	waitForFrameKind(t, frames, true, 3*time.Second)

	stopSource()
	sourceServer = nil
	waitForFrameKind(t, frames, false, 3*time.Second)

	sourceServer, stopSource = startSource(t, sourceAddress)
	waitForFrameKind(t, frames, true, 3*time.Second)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("application did not stop")
	}
}

func TestAppKeepsTwoClientsConnectedAcrossSharedSourceFailureAndRecovery(t *testing.T) {
	sourceAddress := freeAddress(t)
	outputAddress := freeAddress(t)
	placeholderPath := writeJPEG(t)

	sourceServer, stopSource := startDualSource(t, sourceAddress)
	defer func() {
		if sourceServer != nil {
			stopSource()
		}
	}()

	streamConfig := func(name, codec string) config.StreamConfig {
		return config.StreamConfig{
			Name: name, Source: fmt.Sprintf("rtsp://%s/%s", sourceAddress, name), OutputPath: name,
			Video:       config.VideoConfig{Codec: codec, Width: 320, Height: 180, FPS: 20, Placeholder: placeholderPath},
			Reconnect:   config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			HealthCheck: config.HealthConfig{ConnectTimeout: 200 * time.Millisecond, FrameTimeout: 150 * time.Millisecond},
		}
	}
	cfg := &config.Config{
		Server: config.ServerConfig{Listen: outputAddress},
		Streams: []config.StreamConfig{
			streamConfig("tapo", "h265"),
			streamConfig("maingate", "h264"),
		},
	}

	application, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	errCh := make(chan error, 1)
	go func() { errCh <- application.Run(ctx) }()

	tapoFrames, closeTapo := readOutputCodec(t, fmt.Sprintf("rtsp://%s/tapo", outputAddress), "h265", []byte{0x26, 0x01, 0xaa})
	defer closeTapo()
	maingateFrames, closeMaingate := readOutputCodec(t, fmt.Sprintf("rtsp://%s/maingate", outputAddress), "h264", []byte{0x65, 0xaa})
	defer closeMaingate()

	waitForFrameKind(t, tapoFrames, true, 3*time.Second)
	waitForFrameKind(t, maingateFrames, true, 3*time.Second)

	stopSource()
	sourceServer = nil
	waitForFrameKind(t, tapoFrames, false, 3*time.Second)
	waitForFrameKind(t, maingateFrames, false, 3*time.Second)

	sourceServer, stopSource = startDualSource(t, sourceAddress)
	waitForFrameKind(t, tapoFrames, true, 3*time.Second)
	waitForFrameKind(t, maingateFrames, true, 3*time.Second)

	cancel()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("Run() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("application did not stop")
	}
}

func freeAddress(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()
	return address
}

func writeJPEG(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "offline.jpg")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 18))
	for y := 0; y < 18; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 10, G: 20, B: 30, A: 255})
		}
	}
	if err := jpeg.Encode(file, img, &jpeg.Options{Quality: 85}); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func startSource(t *testing.T, address string) (*rtspout.Server, func()) {
	t.Helper()
	server := rtspout.NewServer(address)
	output, err := server.Add("source", "h265")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				_ = output.WriteAU([][]byte{{0x26, 0x01, 0xaa}}, now)
			case <-ctx.Done():
				return
			}
		}
	}()
	return server, func() {
		cancel()
		server.Close()
	}
}

func startDualSource(t *testing.T, address string) (*rtspout.Server, func()) {
	t.Helper()
	server := rtspout.NewServer(address)
	tapo, err := server.Add("tapo", "h265")
	if err != nil {
		t.Fatal(err)
	}
	maingate, err := server.Add("maingate", "h264")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		ticker := time.NewTicker(40 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case now := <-ticker.C:
				_ = tapo.WriteAU([][]byte{{0x26, 0x01, 0xaa}}, now)
				_ = maingate.WriteAU([][]byte{{0x65, 0xaa}}, now)
			case <-ctx.Done():
				return
			}
		}
	}()
	return server, func() {
		cancel()
		server.Close()
	}
}

func readOutput(t *testing.T, rawURL string) (<-chan bool, func()) {
	return readOutputCodec(t, rawURL, "h265", []byte{0x26, 0x01, 0xaa})
}

type testRTPDecoder interface {
	Decode(*rtp.Packet) ([][]byte, error)
}

func readOutputCodec(t *testing.T, rawURL string, codec string, marker []byte) (<-chan bool, func()) {
	t.Helper()
	url, err := base.ParseURL(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		conn, dialErr := net.DialTimeout("tcp", url.Host, 50*time.Millisecond)
		if dialErr == nil {
			conn.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(dialErr)
		}
		time.Sleep(20 * time.Millisecond)
	}
	var client *gortsplib.Client
	for {
		client = &gortsplib.Client{Scheme: url.Scheme, Host: url.Host}
		if err = client.Start(); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	desc, _, err := client.Describe(url)
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	var media *description.Media
	var forma format.Format
	var decoder testRTPDecoder
	switch codec {
	case "h264":
		var f *format.H264
		media = desc.FindFormat(&f)
		if media == nil {
			client.Close()
			t.Fatal("H264 format not found")
		}
		decoder, err = f.CreateDecoder()
		forma = f
	case "h265":
		var f *format.H265
		media = desc.FindFormat(&f)
		if media == nil {
			client.Close()
			t.Fatal("H265 format not found")
		}
		decoder, err = f.CreateDecoder()
		forma = f
	default:
		client.Close()
		t.Fatalf("unsupported test codec %q", codec)
	}
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		client.Close()
		t.Fatal(err)
	}
	frames := make(chan bool, 100)
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		au, decodeErr := decoder.Decode(packet)
		if decodeErr != nil {
			return
		}
		isSource := false
		for _, nalu := range au {
			if bytes.Equal(nalu, marker) {
				isSource = true
			}
		}
		select {
		case frames <- isSource:
		default:
		}
	})
	if _, err := client.Play(nil); err != nil {
		client.Close()
		t.Fatal(err)
	}
	return frames, client.Close
}

func waitForFrameKind(t *testing.T, frames <-chan bool, source bool, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case got := <-frames:
			if got == source {
				return
			}
		case <-timer.C:
			t.Fatalf("did not receive source=%v frame", source)
		}
	}
}
