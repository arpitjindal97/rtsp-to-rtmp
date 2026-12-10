package audio

import (
	"context"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"time"
)

func BuildSourceArgs(sourceURL string, timeout time.Duration) []string {
	return []string{
		"-nostdin",
		"-loglevel", "warning",
		"-timeout", strconv.FormatInt(timeout.Microseconds(), 10),
		"-analyzeduration", "0",
		"-probesize", "32",
		"-rtsp_transport", "tcp",
		"-i", sourceURL,
		"-map", "0:a:0",
		"-vn",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-flush_packets", "1",
		"-f", "adts",
		"pipe:1",
	}
}

type Reader struct {
	FFmpegPath string
	URL        string
	Timeout    time.Duration
}

func (r *Reader) Run(ctx context.Context, frames chan<- []byte) error {
	executable := r.FFmpegPath
	if executable == "" {
		executable = "ffmpeg"
	}
	command := exec.CommandContext(ctx, executable, BuildSourceArgs(r.URL, r.Timeout)...)
	stdout, err := command.StdoutPipe()
	if err != nil {
		return err
	}
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		return err
	}

	reader := NewADTSReader(stdout)
	for {
		au, readErr := reader.Next()
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			_ = command.Process.Kill()
			_ = command.Wait()
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("read source AAC: %w", readErr)
		}
		select {
		case frames <- au:
		case <-ctx.Done():
			_ = command.Process.Kill()
			_ = command.Wait()
			return nil
		}
	}

	err = command.Wait()
	if ctx.Err() != nil {
		return nil
	}
	if err != nil {
		return fmt.Errorf("source audio process: %w", err)
	}
	return io.EOF
}
