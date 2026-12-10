package audio

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
)

const (
	SampleRate = 44100
	Channels   = 2
)

func GenerateSilence(ctx context.Context, ffmpegPath string) ([]byte, error) {
	if ffmpegPath == "" {
		ffmpegPath = "ffmpeg"
	}
	command := exec.CommandContext(ctx, ffmpegPath,
		"-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "anullsrc=channel_layout=stereo:sample_rate=44100",
		"-frames:a", "1",
		"-c:a", "aac", "-b:a", "128k", "-ar", "44100", "-ac", "2",
		"-f", "adts", "pipe:1",
	)
	var stdout, stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return nil, fmt.Errorf("generate silent AAC: %w: %s", err, stderr.String())
	}
	au, err := NewADTSReader(&stdout).Next()
	if err != nil {
		return nil, fmt.Errorf("parse silent AAC: %w", err)
	}
	return au, nil
}
