package rtspin

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
	"github.com/bluenviron/mediacommon/v2/pkg/formats/mpegts"

	streamframe "github.com/arpitjindal97/rtsp-go/internal/stream"
)

type Reader struct {
	FFmpegPath     string
	URL            string
	Codec          string
	ConnectTimeout time.Duration
	ReadTimeout    time.Duration
}

func BuildSourceArgs(sourceURL string, timeout time.Duration) []string {
	return []string{
		"-nostdin",
		"-loglevel", "warning",
		"-timeout", strconv.FormatInt(timeout.Microseconds(), 10),
		"-rtsp_transport", "tcp",
		"-i", sourceURL,
		"-map", "0:v:0",
		"-c:v", "copy",
		"-map", "0:a:0?",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-muxdelay", "0",
		"-muxpreload", "0",
		"-f", "mpegts",
		"pipe:1",
	}
}

func (r *Reader) Run(ctx context.Context, videoFrames chan<- streamframe.Frame, audioFrames chan<- []byte) error {
	executable := r.FFmpegPath
	if executable == "" {
		executable = "ffmpeg"
	}
	if r.ConnectTimeout <= 0 {
		return fmt.Errorf("connect timeout must be positive")
	}
	if r.ReadTimeout <= 0 {
		return fmt.Errorf("read timeout must be positive")
	}

	command := exec.CommandContext(ctx, executable, BuildSourceArgs(r.URL, r.ReadTimeout)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return err
	}

	started := make(chan struct{})
	var startedOnce sync.Once
	readResult := make(chan error, 1)
	go func() {
		readResult <- readTransportStream(ctx, stdout, r.Codec, videoFrames, audioFrames, func() {
			startedOnce.Do(func() { close(started) })
		})
	}()

	connectTimer := time.NewTimer(r.ConnectTimeout)
	select {
	case <-started:
		if !connectTimer.Stop() {
			<-connectTimer.C
		}
	case err := <-readResult:
		_ = command.Process.Kill()
		_ = command.Wait()
		if ctx.Err() != nil {
			return nil
		}
		return err
	case <-connectTimer.C:
		_ = command.Process.Kill()
		_ = command.Wait()
		return fmt.Errorf("source did not produce video within %s", r.ConnectTimeout)
	case <-ctx.Done():
		if !connectTimer.Stop() {
			<-connectTimer.C
		}
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil
	}

	select {
	case err := <-readResult:
		_ = command.Process.Kill()
		waitErr := command.Wait()
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		if waitErr != nil {
			return fmt.Errorf("source process: %w", waitErr)
		}
		return io.EOF
	case <-ctx.Done():
		_ = command.Process.Kill()
		_ = command.Wait()
		return nil
	}
}

func readTransportStream(
	ctx context.Context,
	input io.Reader,
	codec string,
	videoFrames chan<- streamframe.Frame,
	audioFrames chan<- []byte,
	onVideo func(),
) error {
	reader := &mpegts.Reader{R: input}
	if err := reader.Initialize(); err != nil {
		return fmt.Errorf("initialize source transport stream: %w", err)
	}

	videoFound := false
	for _, track := range reader.Tracks() {
		switch track.Codec.(type) {
		case *mpegts.CodecH264:
			if codec != "h264" {
				continue
			}
			videoFound = true
			reader.OnDataH264(track, func(_ int64, _ int64, au [][]byte) error {
				onVideo()
				frame := streamframe.Frame{AU: au, RandomAccess: h264.IsRandomAccess(au)}
				select {
				case videoFrames <- frame:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})

		case *mpegts.CodecH265:
			if codec != "h265" && codec != "hevc" {
				continue
			}
			videoFound = true
			reader.OnDataH265(track, func(_ int64, _ int64, au [][]byte) error {
				onVideo()
				frame := streamframe.Frame{AU: au, RandomAccess: h265.IsRandomAccess(au)}
				select {
				case videoFrames <- frame:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			})

		case *mpegts.CodecMPEG4Audio:
			reader.OnDataMPEG4Audio(track, func(_ int64, aus [][]byte) error {
				for _, au := range aus {
					select {
					case audioFrames <- au:
					case <-ctx.Done():
						return ctx.Err()
					}
				}
				return nil
			})
		}
	}
	if !videoFound {
		return fmt.Errorf("source does not contain %s video", codec)
	}

	for {
		if err := reader.Read(); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read source transport stream: %w", err)
		}
	}
}
