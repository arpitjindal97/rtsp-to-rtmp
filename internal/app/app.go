package app

import (
	"context"
	"fmt"
	"log"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/arpitjindal97/rtsp-go/internal/audio"
	"github.com/arpitjindal97/rtsp-go/internal/config"
	"github.com/arpitjindal97/rtsp-go/internal/placeholder"
	"github.com/arpitjindal97/rtsp-go/internal/reconnect"
	"github.com/arpitjindal97/rtsp-go/internal/rtmp"
	"github.com/arpitjindal97/rtsp-go/internal/rtspin"
	"github.com/arpitjindal97/rtsp-go/internal/rtspout"
	streamframe "github.com/arpitjindal97/rtsp-go/internal/stream"
)

type runtimeStream struct {
	config      config.StreamConfig
	output      *rtspout.Output
	placeholder [][]byte
	silence     []byte
}

type App struct {
	server     *rtspout.Server
	rtspListen string
	streams    []runtimeStream
	logger     *log.Logger
}

func New(cfg *config.Config, logger *log.Logger) (*App, error) {
	if logger == nil {
		logger = log.Default()
	}
	application := &App{
		server:     rtspout.NewServer(cfg.Server.Listen),
		rtspListen: cfg.Server.Listen,
		logger:     logger,
	}

	audioContext, audioCancel := context.WithTimeout(context.Background(), 30*time.Second)
	silence, err := audio.GenerateSilence(audioContext, "ffmpeg")
	audioCancel()
	if err != nil {
		return nil, err
	}

	for _, streamConfig := range cfg.Streams {
		output, err := application.server.Add(streamConfig.OutputPath, streamConfig.Video.Codec)
		if err != nil {
			return nil, fmt.Errorf("stream %q: create output: %w", streamConfig.Name, err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		placeholderAU, err := placeholder.Generate(ctx, placeholder.Config{
			Codec:  streamConfig.Video.Codec,
			Width:  streamConfig.Video.Width,
			Height: streamConfig.Video.Height,
			FPS:    streamConfig.Video.FPS,
			Path:   streamConfig.Video.Placeholder,
		})
		cancel()
		if err != nil {
			return nil, fmt.Errorf("stream %q: %w", streamConfig.Name, err)
		}
		application.streams = append(application.streams, runtimeStream{
			config:      streamConfig,
			output:      output,
			placeholder: placeholderAU,
			silence:     silence,
		})
	}
	return application, nil
}

func (a *App) Run(parent context.Context) error {
	if err := a.server.Start(); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()

	errCh := make(chan error, len(a.streams)*2+1)
	var wg sync.WaitGroup
	for i := range a.streams {
		runtime := &a.streams[i]
		inputURL := localRTSPURL(a.rtspListen, runtime.config.OutputPath)
		for _, outputConfig := range runtime.config.RTMPOutputs {
			publisher := rtmp.NewPublisher(rtmp.Config{
				InputURL:     inputURL,
				OutputURL:    outputConfig.URL,
				InitialDelay: outputConfig.Reconnect.InitialDelay,
				MaxDelay:     outputConfig.Reconnect.MaxDelay,
			}, a.logger)
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = publisher.Run(ctx)
			}()
		}
		frames := make(chan streamframe.Frame, 256)

		wg.Add(1)
		go func() {
			defer wg.Done()
			runner := streamframe.Runner{
				FPS:          runtime.config.Video.FPS,
				FrameTimeout: runtime.config.HealthCheck.FrameTimeout,
				Placeholder:  runtime.placeholder,
				OnModeChange: func(usingPlaceholder bool) {
					if usingPlaceholder {
						a.logger.Printf("stream=%s mode=placeholder", runtime.config.Name)
					} else {
						a.logger.Printf("stream=%s mode=source", runtime.config.Name)
					}
				},
			}
			if err := runner.Run(ctx, frames, func(frame streamframe.Frame) error {
				return runtime.output.WriteAU(frame.AU, time.Now())
			}); err != nil {
				select {
				case errCh <- fmt.Errorf("stream %q output: %w", runtime.config.Name, err):
				case <-ctx.Done():
				}
			}
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			a.runSource(ctx, runtime.config, frames)
		}()

		audioFrames := make(chan []byte, 256)
		wg.Add(1)
		go func() {
			defer wg.Done()
			runner := audio.Runner{
				FrameTimeout: runtime.config.HealthCheck.FrameTimeout,
				Silence:      runtime.silence,
				OnModeChange: func(usingSilence bool) {
					if usingSilence {
						a.logger.Printf("stream=%s audio=silence", runtime.config.Name)
					} else {
						a.logger.Printf("stream=%s audio=source", runtime.config.Name)
					}
				},
			}
			if err := runner.Run(ctx, audioFrames, func(frame []byte) error {
				return runtime.output.WriteAudio([][]byte{frame}, time.Now())
			}); err != nil {
				select {
				case errCh <- fmt.Errorf("stream %q audio output: %w", runtime.config.Name, err):
				case <-ctx.Done():
				}
			}
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			a.runAudioSource(ctx, runtime.config, audioFrames)
		}()
	}

	serverErr := make(chan error, 1)
	go func() { serverErr <- a.server.Wait() }()

	var result error
	select {
	case <-parent.Done():
	case result = <-errCh:
	case result = <-serverErr:
	}
	cancel()
	a.server.Close()
	wg.Wait()
	if parent.Err() != nil {
		return nil
	}
	return result
}

func localRTSPURL(listen string, path string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return ""
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("rtsp://%s/%s", net.JoinHostPort(host, port), strings.Trim(path, "/"))
}

func (a *App) runAudioSource(ctx context.Context, cfg config.StreamConfig, frames chan<- []byte) {
	backoff := reconnect.NewBackoff(cfg.Reconnect.InitialDelay, cfg.Reconnect.MaxDelay)
	for {
		started := time.Now()
		timeout := cfg.HealthCheck.FrameTimeout
		if timeout < 2*time.Second {
			timeout = 2 * time.Second
		}
		reader := audio.Reader{URL: cfg.Source, Timeout: timeout}
		err := reader.Run(ctx, frames)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= cfg.HealthCheck.FrameTimeout {
			backoff.Reset()
		}
		delay := backoff.Next()
		a.logger.Printf("stream=%s audio_source_error=%q reconnect_in=%s", cfg.Name, err, delay)
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			timer.Stop()
			return
		}
	}
}

func (a *App) runSource(ctx context.Context, cfg config.StreamConfig, frames chan<- streamframe.Frame) {
	backoff := reconnect.NewBackoff(cfg.Reconnect.InitialDelay, cfg.Reconnect.MaxDelay)
	for {
		started := time.Now()
		reader := rtspin.Reader{
			URL:            cfg.Source,
			Codec:          cfg.Video.Codec,
			ConnectTimeout: cfg.HealthCheck.ConnectTimeout,
			ReadTimeout:    cfg.HealthCheck.FrameTimeout,
		}
		err := reader.Run(ctx, frames)
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) >= cfg.HealthCheck.FrameTimeout {
			backoff.Reset()
		}
		delay := backoff.Next()
		a.logger.Printf("stream=%s source_error=%q reconnect_in=%s", cfg.Name, err, delay)
		timer := time.NewTimer(delay)
		select {
		case <-timer.C:
		case <-ctx.Done():
			if !timer.Stop() {
				<-timer.C
			}
			return
		}
	}
}
