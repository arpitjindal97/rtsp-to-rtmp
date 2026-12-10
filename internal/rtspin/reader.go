package rtspin

import (
	"context"
	"fmt"
	"net"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/pion/rtp"

	streamframe "github.com/arpitjindal97/rtsp-go/internal/stream"
)

type rtpDecoder interface {
	Decode(*rtp.Packet) ([][]byte, error)
}

type Reader struct {
	URL            string
	Codec          string
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
}

func (r *Reader) Run(ctx context.Context, frames chan<- streamframe.Frame) error {
	u, err := base.ParseURL(r.URL)
	if err != nil {
		return err
	}
	protocol := gortsplib.ProtocolTCP
	client := &gortsplib.Client{
		Scheme:      u.Scheme,
		Host:        u.Host,
		Protocol:    &protocol,
		ReadTimeout: r.ReadTimeout,
		DialContext: (&net.Dialer{Timeout: r.ConnectTimeout}).DialContext,
	}
	if err := client.Start(); err != nil {
		return err
	}
	defer client.Close()

	desc, _, err := client.Describe(u)
	if err != nil {
		return err
	}

	var media *description.Media
	var forma format.Format
	var decoder rtpDecoder
	var randomAccess func([][]byte) bool
	var parameters [][]byte
	switch r.Codec {
	case "h264":
		var f *format.H264
		media = desc.FindFormat(&f)
		if media == nil {
			return fmt.Errorf("source does not contain H264 video")
		}
		decoder, err = f.CreateDecoder()
		forma = f
		randomAccess = h264.IsRandomAccess
		parameters = compactParameters(f.SPS, f.PPS)
	case "h265", "hevc":
		var f *format.H265
		media = desc.FindFormat(&f)
		if media == nil {
			return fmt.Errorf("source does not contain H265 video")
		}
		decoder, err = f.CreateDecoder()
		forma = f
		randomAccess = h265.IsRandomAccess
		parameters = compactParameters(f.VPS, f.SPS, f.PPS)
	default:
		return fmt.Errorf("unsupported codec %q", r.Codec)
	}
	if err != nil {
		return err
	}

	if _, err := client.Setup(desc.BaseURL, media, 0, 0); err != nil {
		return err
	}
	client.OnPacketRTP(media, forma, func(packet *rtp.Packet) {
		au, decodeErr := decoder.Decode(packet)
		if decodeErr != nil {
			return
		}
		random := randomAccess(au)
		frame := streamframe.Frame{AU: prependParameters(au, parameters, random), RandomAccess: random}
		select {
		case frames <- frame:
		case <-ctx.Done():
		}
	})

	if _, err := client.Play(nil); err != nil {
		return err
	}

	wait := make(chan error, 1)
	go func() { wait <- client.Wait() }()
	select {
	case <-ctx.Done():
		client.Close()
		<-wait
		return nil
	case err := <-wait:
		return err
	}
}

func compactParameters(values ...[]byte) [][]byte {
	out := make([][]byte, 0, len(values))
	for _, value := range values {
		if len(value) != 0 {
			out = append(out, value)
		}
	}
	return out
}

func prependParameters(au [][]byte, parameters [][]byte, randomAccess bool) [][]byte {
	if !randomAccess || len(parameters) == 0 {
		return au
	}
	out := make([][]byte, 0, len(parameters)+len(au))
	out = append(out, parameters...)
	out = append(out, au...)
	return out
}
