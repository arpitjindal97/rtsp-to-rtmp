package rtmp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/url"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/arpitjindal97/rtsp-go/internal/reconnect"
)

type Config struct {
	FFmpegPath     string
	InputURL       string
	OutputURL      string
	InitialDelay   time.Duration
	MaxDelay       time.Duration
	StableDuration time.Duration
}

func BuildArgs(cfg Config) []string {
	args := []string{
		"-nostdin",
		"-loglevel", "warning",
		"-rtsp_transport", "tcp",
		"-i", cfg.InputURL,
		"-re",
		"-f", "lavfi",
		"-i", "anullsrc=channel_layout=stereo:sample_rate=44100",
		"-map", "0:v:0",
		"-map", "1:a:0",
		"-c:v", "copy",
		"-c:a", "aac",
		"-b:a", "128k",
		"-ar", "44100",
		"-ac", "2",
		"-flvflags", "no_duration_filesize",
		"-f", "flv",
		cfg.OutputURL,
	}
	return args
}

type redactingWriter struct {
	mutex   sync.Mutex
	dst     io.Writer
	secret  string
	pending []byte
}

func newRedactingWriter(dst io.Writer, secret string) *redactingWriter {
	return &redactingWriter{dst: dst, secret: secret}
}

func (w *redactingWriter) Write(data []byte) (int, error) {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	w.pending = append(w.pending, data...)
	for {
		newline := bytes.IndexByte(w.pending, '\n')
		if newline < 0 {
			return len(data), nil
		}
		line := string(w.pending[:newline+1])
		w.pending = w.pending[newline+1:]
		if _, err := io.WriteString(w.dst, strings.ReplaceAll(line, w.secret, "[REDACTED]")); err != nil {
			return len(data), err
		}
	}
}

func (w *redactingWriter) Flush() {
	w.mutex.Lock()
	defer w.mutex.Unlock()
	if len(w.pending) == 0 {
		return
	}
	_, _ = io.WriteString(w.dst, strings.ReplaceAll(string(w.pending), w.secret, "[REDACTED]"))
	w.pending = nil
}

type processRunner interface {
	Run(context.Context, string, []string, io.Writer) error
}

type commandRunner struct{}

func (commandRunner) Run(ctx context.Context, executable string, args []string, stderr io.Writer) error {
	command := exec.CommandContext(ctx, executable, args...)
	command.Stderr = stderr
	return command.Run()
}

type Publisher struct {
	config Config
	logger *log.Logger
	runner processRunner
}

func NewPublisher(cfg Config, logger *log.Logger) *Publisher {
	return newPublisher(cfg, logger, commandRunner{})
}

func newPublisher(cfg Config, logger *log.Logger, runner processRunner) *Publisher {
	if cfg.FFmpegPath == "" {
		cfg.FFmpegPath = "ffmpeg"
	}
	if cfg.StableDuration == 0 {
		cfg.StableDuration = 30 * time.Second
	}
	if logger == nil {
		logger = log.Default()
	}
	return &Publisher{config: cfg, logger: logger, runner: runner}
}

func (p *Publisher) Run(ctx context.Context) error {
	backoff := reconnect.NewBackoff(p.config.InitialDelay, p.config.MaxDelay)
	args := BuildArgs(p.config)
	for {
		started := time.Now()
		stderr := newRedactingWriter(p.logger.Writer(), p.config.OutputURL)
		err := p.runner.Run(ctx, p.config.FFmpegPath, args, stderr)
		stderr.Flush()
		if ctx.Err() != nil {
			return nil
		}
		if time.Since(started) >= p.config.StableDuration {
			backoff.Reset()
		}
		delay := backoff.Next()
		p.logger.Printf("RTMP publisher target=%s error=%q reconnect_in=%s", safeTarget(p.config.OutputURL), err, delay)
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return nil
		}
	}
}

func safeTarget(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return "[invalid RTMP URL]"
	}
	return fmt.Sprintf("%s://%s", parsed.Scheme, parsed.Host)
}
