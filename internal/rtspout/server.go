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
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/mpeg4audio"
	"github.com/pion/rtp"
)

type auEncoder interface {
	Encode([][]byte) ([]*rtp.Packet, error)
}

type Output struct {
	videoMedia     *description.Media
	videoEncoder   auEncoder
	audioMedia     *description.Media
	audioEncoder   auEncoder
	stream         *gortsplib.ServerStream
	start          time.Time
	audioTimestamp uint32
	audioStarted   bool
	mu             sync.Mutex
}

func (o *Output) serverStream() *gortsplib.ServerStream {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.stream
}

func (o *Output) WriteAU(au [][]byte, now time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.stream == nil {
		return fmt.Errorf("output is not initialized")
	}
	packets, err := o.videoEncoder.Encode(au)
	if err != nil {
		return err
	}
	timestamp := uint32(now.Sub(o.start).Nanoseconds() * 90000 / int64(time.Second))
	for _, packet := range packets {
		packet.Timestamp = timestamp
		if err := o.stream.WritePacketRTPWithNTP(o.videoMedia, packet, now); err != nil {
			return err
		}
	}
	return nil
}

func (o *Output) WriteAudio(au [][]byte, now time.Time) error {
	o.mu.Lock()
	defer o.mu.Unlock()

	if o.stream == nil {
		return fmt.Errorf("output is not initialized")
	}
	packets, err := o.audioEncoder.Encode(au)
	if err != nil {
		return err
	}
	if !o.audioStarted {
		o.audioTimestamp = uint32(now.Sub(o.start).Nanoseconds() * 44100 / int64(time.Second))
		o.audioStarted = true
	}
	timestamp := o.audioTimestamp
	o.audioTimestamp += uint32(len(au) * 1024)
	for _, packet := range packets {
		packet.Timestamp = timestamp
		if err := o.stream.WritePacketRTPWithNTP(o.audioMedia, packet, now); err != nil {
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

	videoMedia := &description.Media{
		Type:    description.MediaTypeVideo,
		Formats: []format.Format{forma},
	}
	audioFormat := &format.MPEG4Audio{
		PayloadTyp: 97,
		Config: &mpeg4audio.AudioSpecificConfig{
			Type:          mpeg4audio.ObjectTypeAACLC,
			SampleRate:    44100,
			ChannelConfig: 2,
			ChannelCount:  2,
		},
		SizeLength:       13,
		IndexLength:      3,
		IndexDeltaLength: 3,
	}
	audioEncoder, err := audioFormat.CreateEncoder()
	if err != nil {
		return nil, err
	}
	audioMedia := &description.Media{
		Type:    description.MediaTypeAudio,
		Formats: []format.Format{audioFormat},
	}
	output := &Output{
		videoMedia:   videoMedia,
		videoEncoder: encoder,
		audioMedia:   audioMedia,
		audioEncoder: audioEncoder,
	}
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
		output.mu.Lock()
		output.stream = &gortsplib.ServerStream{
			Server: s.server,
			Desc: &description.Session{Medias: []*description.Media{
				output.videoMedia,
				output.audioMedia,
			}},
		}
		if err := output.stream.Initialize(); err != nil {
			output.mu.Unlock()
			s.server.Close()
			return err
		}
		output.start = time.Now()
		output.audioTimestamp = 0
		output.audioStarted = false
		output.mu.Unlock()
	}
	return nil
}

func (s *Server) Close() {
	s.mu.Lock()
	for _, output := range s.outputs {
		output.mu.Lock()
		stream := output.stream
		output.stream = nil
		output.mu.Unlock()
		if stream != nil {
			stream.Close()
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
	stream := output.serverStream()
	if stream == nil {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, stream, nil
}

func (s *Server) OnSetup(ctx *gortsplib.ServerHandlerOnSetupCtx) (*base.Response, *gortsplib.ServerStream, error) {
	output := s.output(ctx.Path)
	if output == nil {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	stream := output.serverStream()
	if stream == nil {
		return &base.Response{StatusCode: base.StatusNotFound}, nil, nil
	}
	return &base.Response{StatusCode: base.StatusOK}, stream, nil
}

func (s *Server) OnPlay(_ *gortsplib.ServerHandlerOnPlayCtx) (*base.Response, error) {
	return &base.Response{StatusCode: base.StatusOK}, nil
}
