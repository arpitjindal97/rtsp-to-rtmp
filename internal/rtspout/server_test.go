package rtspout

import (
	"fmt"
	"net"
	"testing"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/gortsplib/v5/pkg/format/rtph265"
	"github.com/pion/rtp"
)

func TestServerSetupAfterCloseDoesNotReturnOKWithNilStream(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	server := NewServer(address)
	if _, err := server.Add("camera1", "h264"); err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	server.Close()

	response, stream, err := server.OnSetup(&gortsplib.ServerHandlerOnSetupCtx{Path: "camera1"})
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode == base.StatusOK && stream == nil {
		t.Fatal("OnSetup returned StatusOK with nil stream")
	}
}

func TestServerPublishesAACAccessUnit(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	server := NewServer(address)
	output, err := server.Add("camera1", "h264")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	url, err := base.ParseURL(fmt.Sprintf("rtsp://%s/camera1", address))
	if err != nil {
		t.Fatal(err)
	}
	client := gortsplib.Client{Scheme: url.Scheme, Host: url.Host}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	desc, _, err := client.Describe(url)
	if err != nil {
		t.Fatal(err)
	}
	var forma *format.MPEG4Audio
	media := desc.FindFormat(&forma)
	if media == nil {
		t.Fatal("AAC format not found")
	}
	if forma.Config.SampleRate != 44100 || forma.Config.ChannelConfig != 2 {
		t.Fatalf("AAC config = %d Hz, channels=%d", forma.Config.SampleRate, forma.Config.ChannelConfig)
	}
	decoder, err := forma.CreateDecoder()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		t.Fatal(err)
	}

	received := make(chan [][]byte, 1)
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		au, decodeErr := decoder.Decode(packet)
		if decodeErr != nil {
			return
		}
		select {
		case received <- au:
		default:
		}
	})
	if _, err := client.Play(nil); err != nil {
		t.Fatal(err)
	}

	wanted := [][]byte{{0x01, 0x02, 0x03}}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := output.WriteAudio(wanted, time.Now()); err != nil {
			t.Fatal(err)
		}
		select {
		case au := <-received:
			if len(au) != 1 || string(au[0]) != string(wanted[0]) {
				t.Fatalf("received AU = %v", au)
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("client did not receive AAC access unit")
}

func TestServerAudioTimestampsAdvanceByAACFrameDuration(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	server := NewServer(address)
	output, err := server.Add("camera1", "h264")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	url, err := base.ParseURL(fmt.Sprintf("rtsp://%s/camera1", address))
	if err != nil {
		t.Fatal(err)
	}
	client := gortsplib.Client{Scheme: url.Scheme, Host: url.Host}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	desc, _, err := client.Describe(url)
	if err != nil {
		t.Fatal(err)
	}
	var forma *format.MPEG4Audio
	media := desc.FindFormat(&forma)
	if media == nil {
		t.Fatal("AAC format not found")
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		t.Fatal(err)
	}

	timestamps := make(chan uint32, 32)
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		select {
		case timestamps <- packet.Timestamp:
		default:
		}
	})
	if _, err := client.Play(nil); err != nil {
		t.Fatal(err)
	}

	fixedTime := time.Now()
	wanted := [][]byte{{0x01, 0x02, 0x03}}
	deadline := time.Now().Add(time.Second)
	for len(timestamps) < 3 && time.Now().Before(deadline) {
		if err := output.WriteAudio(wanted, fixedTime); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if len(timestamps) < 3 {
		t.Fatal("client did not receive three AAC packets")
	}
	first := <-timestamps
	second := <-timestamps
	third := <-timestamps
	if second-first != 1024 || third-second != 1024 {
		t.Fatalf("AAC timestamp deltas = %d, %d; want 1024, 1024", second-first, third-second)
	}
}

func TestServerPublishesH265AccessUnit(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	listener.Close()

	server := NewServer(address)
	output, err := server.Add("camera1", "h265")
	if err != nil {
		t.Fatal(err)
	}
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	defer server.Close()

	url, err := base.ParseURL(fmt.Sprintf("rtsp://%s/camera1", address))
	if err != nil {
		t.Fatal(err)
	}
	client := gortsplib.Client{Scheme: url.Scheme, Host: url.Host}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	defer client.Close()

	desc, _, err := client.Describe(url)
	if err != nil {
		t.Fatal(err)
	}
	var forma *format.H265
	media := desc.FindFormat(&forma)
	if media == nil {
		t.Fatal("H265 format not found")
	}
	decoder, err := forma.CreateDecoder()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		t.Fatal(err)
	}

	received := make(chan [][]byte, 1)
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		au, decodeErr := decoder.Decode(packet)
		if decodeErr != nil {
			if decodeErr != rtph265.ErrMorePacketsNeeded && decodeErr != rtph265.ErrNonStartingPacketAndNoPrevious {
				t.Errorf("decode RTP: %v", decodeErr)
			}
			return
		}
		select {
		case received <- au:
		default:
		}
	})
	if _, err := client.Play(nil); err != nil {
		t.Fatal(err)
	}

	wanted := [][]byte{{0x26, 0x01, 0xaa}}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if err := output.WriteAU(wanted, time.Now()); err != nil {
			t.Fatal(err)
		}
		select {
		case au := <-received:
			if len(au) != 1 || string(au[0]) != string(wanted[0]) {
				t.Fatalf("received AU = %v", au)
			}
			return
		case <-time.After(20 * time.Millisecond):
		}
	}
	t.Fatal("client did not receive access unit")
}
