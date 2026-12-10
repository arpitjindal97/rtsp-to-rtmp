package rtspout

import (
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/bluenviron/gortsplib/v5"
	"github.com/bluenviron/gortsplib/v5/pkg/base"
	"github.com/bluenviron/gortsplib/v5/pkg/description"
	"github.com/bluenviron/gortsplib/v5/pkg/format"
	"github.com/pion/rtp"
)

type auEncoder interface {
	Encode([][]byte) ([]*rtp.Packet, error)
}

type Output struct {
	media   *description.Media
	encoder auEncoder
	stream  *gortsplib.ServerStream
	start   time.Time
	mu      sync.Mutex
}

func (o *Output) WriteAU(au [][]byte, now time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.stream == nil {
		return fmt.Errorf("output is not initialized")
	}
	packets, err := o.encoder.Encode(au)
	if err != nil {
		return err
	}
	timestamp := uint32(now.Sub(o.start).Nanoseconds() * 90000 / int64(time.Second))
	for _, packet := range packets {
		packet.Timestamp = timestamp
		if err := o.stream.WritePacketRTPWithNTP(o.media, packet, now); err != nil {
			return err
		}
	}
	return nil
}

type Server struct {
	server  *gortsplib.Server
	outputs map[string]*Output
	mu      sync.RWMutex
}

func NewServer(address string) *Server {
	s := &Server{outputs: make(map[string]*Output)}
	s.server = &gortsplib.Server{
		Handler:     s,
		RTSPAddress: address,
	}
	return s
}

func (s *Server) Add(path string, codec string) (*Output, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.outputs[path]; ok {
		return nil, fmt.Errorf("output path %q already exists", path)
	}

	var forma format.Format
	var encoder auEncoder
	switch codec {
	case "h264":
		f := &format.H264{PayloadTyp: 96, PacketizationMode: 1}
		e, err := f.CreateEncoder()
		if err != nil {
			return nil, err
		}
		forma, encoder = f, e
	case "h265", "hevc":
		f := &format.H265{PayloadTyp: 96}
		e, err := f.CreateEncoder()
		if err != nil {
			return nil, err
		}
		forma, encoder = f, e
	default:
		return nil, fmt.Errorf("unsupported codec %q", codec)
	}

	media := &description.Media{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{forma},
	}
	output := &Output{media: media, encoder: encoder}
	s.outputs[path] = output
	return output, nil
}

func (s *Server) Start() error {
	if err := s.server.Start(); err != nil {
		return err
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	for _, output := range s.outputs {
		output.stream = &gortsplib.ServerStream{
			Server: s.server,
			Desc:   &description.Session{Medias: []*description.Media{output.media}},
		}
		if err := output.stream.Initialize(); err != nil {
			s.server.Close()
			return err
		}
		output.start = time.Now()
	}
	return nil
}

func (s *Server) Close() {
	s.mu.Lock()
	for _, output := range s.outputs {
		if output.stream != nil {
			output.stream.Close()
			output.stream = nil
		}
	}
	s.mu.Unlock()
	s.server.Close()
}

func (s *Server) Wait() error {
	return s.server.Wait()
}

func (s *Server) output(path string) *Output {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.outputs[strings.Trim(path, "/")]
}

func (s *Server) OnDescribe(ctx *gortsplib.ServerHandlerOnDescribeCtx) (*base.Response, *gortsplib.ServerStream, error) {
	output := s.output(ctx.Path)
	if output == nil {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, output.stream, nil
}

func (s *Server) OnSetup(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	output := s.output(ctx.Path)
	if output == nil {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, output.stream, nil
}

func (s *Server) OnPlay(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return &base.Response{StatusCode: base.StatusOK}, nil
}
