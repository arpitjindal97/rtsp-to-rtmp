package rtspin

import (
	"context"
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/arpitjindal97/rtsp-go/internal/rtspout"
	streamframe "github.com/arpitjindal97/rtsp-go/internal/stream"
)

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
	go func() {
		ticker := time.NewTicker(20 * time.Millisecond)
		defer ticker.Stop()
		au := [][]byte{{0x26, 0x01, 0xaa}}
		for {
			select {
			case now := <-ticker.C:
				_ = output.WriteAU(au, now)
			case <-ctx.Done():
				return
			}
		}
	}()

	frames := make(chan streamframe.Frame, 1)
	reader := Reader{
		URL:         fmt.Sprintf("rtsp://%s/source", address),
		Codec:       "h265",
		ReadTimeout: time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- reader.Run(ctx, frames) }()

	select {
	case frame := <-frames:
		if !frame.RandomAccess {
			t.Fatal("received frame is not random access")
		}
		if len(frame.AU) != 1 || string(frame.AU[0]) != string([]byte{0x26, 0x01, 0xaa}) {
			t.Fatalf("unexpected frame: %v", frame.AU)
		}
	case err := <-errCh:
		t.Fatalf("Reader.Run() error = %v", err)
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for frame")
	}
}

func TestPrependParametersOnRandomAccess(t *testing.T) {
	params := [][]byte{[]byte("vps"), []byte("sps"), []byte("pps")}
	frame := [][]byte{[]byte("idr")}
	got := prependParameters(frame, params, true)
	if len(got) != 4 || string(got[0]) != "vps" || string(got[3]) != "idr" {
		t.Fatalf("prependParameters() = %q", got)
	}
	got = prependParameters(frame, params, false)
	if len(got) != 1 || string(got[0]) != "idr" {
		t.Fatalf("non-random-access frame changed: %q", got)
	}
}
