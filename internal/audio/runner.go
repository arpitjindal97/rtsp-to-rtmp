package audio

import (
	"context"
	"fmt"
	"time"
)

type Runner struct {
	FrameTimeout time.Duration
	Silence      []byte
	OnModeChange func(silence bool)
}

func (r *Runner) Run(ctx context.Context, source <-chan []byte, emit func([]byte) error) error {
	if r.FrameTimeout <= 0 {
		return fmt.Errorf("frame timeout must be positive")
	}
	if len(r.Silence) == 0 {
		return fmt.Errorf("silent AAC access unit is empty")
	}

	interval := time.Second * 1024 / SampleRate
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastSource := time.Time{}
	silenceMode := true
	if r.OnModeChange != nil {
		r.OnModeChange(true)
	}

	for {
		select {
		case <-ctx.Done():
			return nil

		case frame := <-source:
			lastSource = time.Now()
			if silenceMode {
				silenceMode = false
				if r.OnModeChange != nil {
					r.OnModeChange(false)
				}
			}
			if err := emit(frame); err != nil {
				return err
			}

		case now := <-ticker.C:
			if !lastSource.IsZero() && now.Sub(lastSource) < r.FrameTimeout {
				continue
			}
			if !silenceMode {
				silenceMode = true
				if r.OnModeChange != nil {
					r.OnModeChange(true)
				}
			}
			if err := emit(r.Silence); err != nil {
				return err
			}
		}
	}
}
