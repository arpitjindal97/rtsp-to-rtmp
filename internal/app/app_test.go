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
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"

	"github.com/arpitjindal97/rtsp-go/internal/audio"
	"github.com/arpitjindal97/rtsp-go/internal/config"
	"github.com/arpitjindal97/rtsp-go/internal/placeholder"
	"github.com/arpitjindal97/rtsp-go/internal/rtspout"
)

func TestLocalRTSPURLUsesLoopbackForWildcardListener(t *testing.T) {
	for _, listen := range []string{":8554", "0.0.0.0:8554", "[::]:8554"} {
		if got := localRTSPURL(listen, "tapo"); got != "rtsp://127.0.0.1:8554/tapo" {
			t.Fatalf("localRTSPURL(%q) = %q", listen, got)
		}
	}
}

func TestAppPublishesSilentAACToRTSPWhenSourceUnavailable(t *testing.T) {
	outputAddress := freeAddress(t)
	placeholderPath := writeJPEG(t)
	cfg := &config.Config{
		Server: config.ServerConfig{Listen: outputAddress},
		Streams: []config.StreamConfig{{
			Name: "camera", Source: "rtsp://127.0.0.1:1/unreachable", OutputPath: "camera",
			Video:       config.VideoConfig{Codec: "h264", Width: 320, Height: 180, FPS: 20, Placeholder: placeholderPath},
			Reconnect:   config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			HealthCheck: config.HealthConfig{ConnectTimeout: 50 * time.Millisecond, FrameTimeout: 100 * time.Millisecond},
		}},
	}
	application, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- application.Run(ctx) }()

	audioFrames, closeClient := readAudioOutput(t, fmt.Sprintf("rtsp://%s/camera", outputAddress))
	defer closeClient()
	select {
	case frame := <-audioFrames:
		if len(frame) == 0 {
			t.Fatal("received empty AAC access unit")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("RTSP client did not receive silent AAC")
	}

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

func TestAppPublishesPlaceholderToRTMP(t *testing.T) {
	for _, codec := range []string{"h264", "h265"} {
		t.Run(codec, func(t *testing.T) {
			testAppPublishesPlaceholderToRTMP(t, codec)
		})
	}
}

func testAppPublishesPlaceholderToRTMP(t *testing.T, codec string) {
	outputAddress := freeAddress(t)
	rtmpAddress := freeAddress(t)
	rtmpURL := fmt.Sprintf("rtmp://%s/live/camera", rtmpAddress)
	placeholderPath := writeJPEG(t)

	var receiverStderr bytes.Buffer
	receiver := exec.Command(
		"ffmpeg", "-v", "error", "-listen", "1",
		"-i", rtmpURL,
		"-frames:v", "5", "-f", "null", "-",
	)
	receiver.Stderr = &receiverStderr
	if err := receiver.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if receiver.ProcessState == nil || !receiver.ProcessState.Exited() {
			_ = receiver.Process.Kill()
			_, _ = receiver.Process.Wait()
		}
	}()

	cfg := &config.Config{
		Server: config.ServerConfig{Listen: outputAddress},
		Streams: []config.StreamConfig{{
			Name: "camera", Source: "rtsp://127.0.0.1:1/unreachable", OutputPath: "camera",
			Video:       config.VideoConfig{Codec: codec, Width: 320, Height: 180, FPS: 20, Placeholder: placeholderPath},
			Reconnect:   config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			HealthCheck: config.HealthConfig{ConnectTimeout: 50 * time.Millisecond, FrameTimeout: 100 * time.Millisecond},
			RTMPOutputs: []config.RTMPOutputConfig{{
				URL:       rtmpURL,
				Reconnect: config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			}},
		}},
	}
	application, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- application.Run(ctx) }()

	receiverDone := make(chan error, 1)
	go func() { receiverDone <- receiver.Wait() }()
	select {
	case err := <-receiverDone:
		if err != nil {
			t.Fatalf("RTMP receiver error = %v; stderr=%s", err, receiverStderr.String())
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RTMP receiver did not receive placeholder frames")
	}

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

func TestRTMPClientStaysConnectedAcrossH265SourceFailover(t *testing.T) {
	sourceAddress := freeAddress(t)
	outputAddress := freeAddress(t)
	rtmpAddress := freeAddress(t)
	rtmpURL := fmt.Sprintf("rtmp://%s/live/tapo", rtmpAddress)
	placeholderPath := writeJPEG(t)

	sourceServer, stopSource := startSource(t, sourceAddress)
	defer func() {
		if sourceServer != nil {
			stopSource()
		}
	}()

	var receiverStdout, receiverStderr bytes.Buffer
	receiver := exec.Command(
		"ffmpeg", "-v", "error", "-nostats", "-progress", "pipe:1", "-listen", "1",
		"-i", rtmpURL,
		"-map", "0:v:0", "-c:v", "copy", "-frames:v", "100", "-f", "null", "-",
	)
	receiver.Stdout = &receiverStdout
	receiver.Stderr = &receiverStderr
	if err := receiver.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if receiver.ProcessState == nil || !receiver.ProcessState.Exited() {
			_ = receiver.Process.Kill()
			_, _ = receiver.Process.Wait()
		}
	}()

	cfg := &config.Config{
		Server: config.ServerConfig{Listen: outputAddress},
		Streams: []config.StreamConfig{{
			Name: "tapo", Source: fmt.Sprintf("rtsp://%s/source", sourceAddress), OutputPath: "tapo",
			Video:       config.VideoConfig{Codec: "h265", Width: 320, Height: 180, FPS: 20, Placeholder: placeholderPath},
			Reconnect:   config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			HealthCheck: config.HealthConfig{ConnectTimeout: 200 * time.Millisecond, FrameTimeout: 150 * time.Millisecond},
			RTMPOutputs: []config.RTMPOutputConfig{{
				URL:       rtmpURL,
				Reconnect: config.ReconnectConfig{InitialDelay: 20 * time.Millisecond, MaxDelay: 100 * time.Millisecond},
			}},
		}},
	}
	application, err := New(cfg, log.New(io.Discard, "", 0))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() { errCh <- application.Run(ctx) }()

	frames, closeClient := readOutput(t, fmt.Sprintf("rtsp://%s/tapo", outputAddress))
	defer closeClient()
	waitForFrameKind(t, frames, true, 3*time.Second)

	stopSource()
	sourceServer = nil
	waitForFrameKind(t, frames, false, 3*time.Second)

	sourceServer, stopSource = startSource(t, sourceAddress)
	waitForFrameKind(t, frames, true, 3*time.Second)

	receiverDone := make(chan error, 1)
	go func() { receiverDone <- receiver.Wait() }()
	select {
	case err := <-receiverDone:
		if err != nil {
			t.Fatalf("RTMP receiver error = %v; stderr=%s", err, receiverStderr.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatal("RTMP receiver did not remain connected for 100 frames")
	}
	if !strings.Contains(receiverStdout.String(), "frame=100") {
		t.Fatalf("RTMP receiver ended before 100 frames; progress=%s stderr=%s", receiverStdout.String(), receiverStderr.String())
	}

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
	audioFrames, closeAudioClient := readAudioOutput(t, fmt.Sprintf("rtsp://%s/camera1", outputAddress))
	defer closeAudioClient()
	silenceContext, silenceCancel := context.WithTimeout(context.Background(), 5*time.Second)
	silence, err := audio.GenerateSilence(silenceContext, "ffmpeg")
	silenceCancel()
	if err != nil {
		t.Fatal(err)
	}

	waitForFrameKind(t, frames, true, 3*time.Second)
	waitForAudioKind(t, audioFrames, silence, false, 5*time.Second)

	stopSource()
	sourceServer = nil
	waitForFrameKind(t, frames, false, 3*time.Second)
	waitForAudioKind(t, audioFrames, silence, true, 3*time.Second)

	sourceServer, stopSource = startSource(t, sourceAddress)
	waitForFrameKind(t, frames, true, 3*time.Second)
	waitForAudioKind(t, audioFrames, silence, false, 5*time.Second)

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
	maingateFrames, closeMaingate := readOutputCodec(t, fmt.Sprintf("rtsp://%s/maingate", outputAddress), "h264", []byte{0x06, 0x05, 0x01, 0x00, 0x80})
	defer closeMaingate()

	waitForFrameKind(t, tapoFrames, true, 8*time.Second)
	waitForFrameKind(t, maingateFrames, true, 8*time.Second)

	stopSource()
	sourceServer = nil
	waitForFrameKind(t, tapoFrames, false, 3*time.Second)
	waitForFrameKind(t, maingateFrames, false, 3*time.Second)

	sourceServer, stopSource = startDualSource(t, sourceAddress)
	waitForFrameKind(t, tapoFrames, true, 8*time.Second)
	waitForFrameKind(t, maingateFrames, true, 8*time.Second)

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

func generateTestAAC(t *testing.T) []byte {
	t.Helper()
	command := exec.Command(
		"ffmpeg", "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "sine=frequency=1000:sample_rate=44100",
		"-frames:a", "1", "-c:a", "aac", "-b:a", "128k", "-ac", "2",
		"-f", "adts", "pipe:1",
	)
	data, err := command.Output()
	if err != nil {
		t.Fatal(err)
	}
	au, err := audio.NewADTSReader(bytes.NewReader(data)).Next()
	if err != nil {
		t.Fatal(err)
	}
	return au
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
	tone := generateTestAAC(t)
	videoAU := generateSourceAU(t, "h265", []byte{0x26, 0x01, 0xaa})
	ctx, cancel := context.WithCancel(context.Background())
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
				_ = output.WriteAudio([][]byte{tone}, now)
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
	tapoAU := generateSourceAU(t, "h265", []byte{0x26, 0x01, 0xaa})
	maingateAU := generateSourceAU(t, "h264", []byte{0x06, 0x05, 0x01, 0x00, 0x80})
	tone := generateTestAAC(t)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		videoTicker := time.NewTicker(40 * time.Millisecond)
		audioTicker := time.NewTicker(time.Second * 1024 / audio.SampleRate)
		defer videoTicker.Stop()
		defer audioTicker.Stop()
		for {
			select {
			case now := <-videoTicker.C:
				_ = tapo.WriteAU(tapoAU, now)
				_ = maingate.WriteAU(maingateAU, now)
			case now := <-audioTicker.C:
				_ = tapo.WriteAudio([][]byte{tone}, now)
				_ = maingate.WriteAudio([][]byte{tone}, now)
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

func generateSourceAU(t *testing.T, codec string, marker []byte) [][]byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	au, err := placeholder.Generate(ctx, placeholder.Config{
		Codec: codec, Width: 320, Height: 180, FPS: 20, Path: writeJPEG(t),
	})
	if err != nil {
		t.Fatal(err)
	}
	return append(au, marker)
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

func readAudioOutput(t *testing.T, rawURL string) (<-chan []byte, func()) {
	t.Helper()
	url, err := base.ParseURL(rawURL)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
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
	var forma *format.MPEG4Audio
	media := desc.FindFormat(&forma)
	if media == nil {
		client.Close()
		t.Fatal("AAC format not found")
	}
	decoder, err := forma.CreateDecoder()
	if err != nil {
		client.Close()
		t.Fatal(err)
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		client.Close()
		t.Fatal(err)
	}
	frames := make(chan []byte, 100)
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		aus, decodeErr := decoder.Decode(packet)
		if decodeErr != nil {
			return
		}
		for _, au := range aus {
			select {
			case frames <- au:
			default:
			}
		}
	})
	if _, err := client.Play(nil); err != nil {
		client.Close()
		t.Fatal(err)
	}
	return frames, func() { client.Close() }
}

func waitForAudioKind(t *testing.T, frames <-chan []byte, silence []byte, wantSilence bool, timeout time.Duration) {
	t.Helper()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case frame := <-frames:
			if bytes.Equal(frame, silence) == wantSilence {
				return
			}
		case <-timer.C:
			t.Fatalf("did not receive audio frame with silence=%v", wantSilence)
		}
	}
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
