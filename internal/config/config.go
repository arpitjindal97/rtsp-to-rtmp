package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Server  ServerConfig   `yaml:"server"`
	Streams []StreamConfig `yaml:"streams"`
}

type ServerConfig struct {
	Listen string `yaml:"listen"`
}

type StreamConfig struct {
	Name        string             `yaml:"name"`
	Source      string             `yaml:"source"`
	OutputPath  string             `yaml:"output_path"`
	Video       VideoConfig        `yaml:"video"`
	Reconnect   ReconnectConfig    `yaml:"reconnect"`
	HealthCheck HealthConfig       `yaml:"health_check"`
	RTMPOutputs []RTMPOutputConfig `yaml:"rtmp_outputs"`
}

type RTMPOutputConfig struct {
	URL        string          `yaml:"url"`
	VideoCodec string          `yaml:"video_codec"`
	Reconnect  ReconnectConfig `yaml:"reconnect"`
}

type VideoConfig struct {
	Codec       string `yaml:"codec"`
	Resolution  string `yaml:"resolution"`
	Width       int    `yaml:"-"`
	Height      int    `yaml:"-"`
	FPS         int    `yaml:"fps"`
	Placeholder string `yaml:"placeholder"`
}

type ReconnectConfig struct {
	InitialDelay time.Duration `yaml:"-"`
	MaxDelay     time.Duration `yaml:"-"`
}

func (c *ReconnectConfig) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		InitialDelay string `yaml:"initial_delay"`
		MaxDelay     string `yaml:"max_delay"`
	}
	if err := node.Decode(&raw); err != nil {
		return err
	}
	var err error
	c.InitialDelay, err = time.ParseDuration(raw.InitialDelay)
	if err != nil {
		return fmt.Errorf("invalid initial_delay: %w", err)
	}
	c.MaxDelay, err = time.ParseDuration(raw.MaxDelay)
	if err != nil {
		return fmt.Errorf("invalid max_delay: %w", err)
	}
	return nil
}

type HealthConfig struct {
	ConnectTimeout time.Duration `yaml:"-"`
	ReadTimeout    time.Duration `yaml:"-"`
	FrameTimeout   time.Duration `yaml:"-"`
}

func (c *HealthConfig) UnmarshalYAML(node *yaml.Node) error {
	var raw struct {
		ConnectTimeout string `yaml:"connect_timeout"`
		ReadTimeout    string `yaml:"read_timeout"`
		FrameTimeout   string `yaml:"frame_timeout"`
	}
	if err := node.Decode(&raw); err != nil {
		return err
	}
	var err error
	c.ConnectTimeout, err = time.ParseDuration(raw.ConnectTimeout)
	if err != nil {
		return fmt.Errorf("invalid connect_timeout: %w", err)
	}
	if raw.ReadTimeout == "" {
		c.ReadTimeout = 30 * time.Second
	} else {
		c.ReadTimeout, err = time.ParseDuration(raw.ReadTimeout)
		if err != nil {
			return fmt.Errorf("invalid read_timeout: %w", err)
		}
	}
	c.FrameTimeout, err = time.ParseDuration(raw.FrameTimeout)
	if err != nil {
		return fmt.Errorf("invalid frame_timeout: %w", err)
	}
	return nil
}

func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}

	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, err
	}

	seenPaths := make(map[string]struct{}, len(cfg.Streams))
	for i := range cfg.Streams {
		stream := &cfg.Streams[i]
		if err := validateStream(stream, filepath.Dir(path)); err != nil {
			return nil, fmt.Errorf("stream %q: %w", stream.Name, err)
		}
		if _, ok := seenPaths[stream.OutputPath]; ok {
			return nil, fmt.Errorf("duplicate output path %q", stream.OutputPath)
		}
		seenPaths[stream.OutputPath] = struct{}{}
	}

	return &cfg, nil
}

func parseResolution(video *VideoConfig) error {
	parts := strings.Split(video.Resolution, "x")
	if len(parts) != 2 {
		return fmt.Errorf("invalid resolution %q", video.Resolution)
	}

	width, err := strconv.Atoi(parts[0])
	if err != nil || width <= 0 {
		return fmt.Errorf("invalid resolution %q", video.Resolution)
	}
	height, err := strconv.Atoi(parts[1])
	if err != nil || height <= 0 {
		return fmt.Errorf("invalid resolution %q", video.Resolution)
	}
	video.Width = width
	video.Height = height
	return nil
}

func validateStream(stream *StreamConfig, configDir string) error {
	if stream.Name == "" {
		return fmt.Errorf("name is required")
	}
	parsedURL, err := url.Parse(stream.Source)
	if err != nil || (parsedURL.Scheme != "rtsp" && parsedURL.Scheme != "rtsps") || parsedURL.Host == "" {
		return fmt.Errorf("invalid source URL %q", stream.Source)
	}
	stream.OutputPath = strings.Trim(stream.OutputPath, "/")
	if stream.OutputPath == "" {
		return fmt.Errorf("output_path is required")
	}
	stream.Video.Codec = strings.ToLower(stream.Video.Codec)
	if stream.Video.Codec == "hevc" {
		stream.Video.Codec = "h265"
	}
	if stream.Video.Codec != "h264" && stream.Video.Codec != "h265" {
		return fmt.Errorf("unsupported codec %q", stream.Video.Codec)
	}
	if err := parseResolution(&stream.Video); err != nil {
		return err
	}
	if stream.Video.FPS <= 0 {
		return fmt.Errorf("fps must be greater than zero")
	}
	if stream.Video.Placeholder == "" {
		return fmt.Errorf("placeholder is required")
	}
	if !filepath.IsAbs(stream.Video.Placeholder) {
		stream.Video.Placeholder = filepath.Join(configDir, stream.Video.Placeholder)
	}
	if stream.Reconnect.InitialDelay <= 0 || stream.Reconnect.MaxDelay <= 0 || stream.Reconnect.InitialDelay > stream.Reconnect.MaxDelay {
		return fmt.Errorf("reconnect delays must be positive and initial_delay must not exceed max_delay")
	}
	if stream.HealthCheck.ConnectTimeout <= 0 || stream.HealthCheck.ReadTimeout <= 0 || stream.HealthCheck.FrameTimeout <= 0 {
		return fmt.Errorf("health-check timeouts must be positive")
	}
	for i := range stream.RTMPOutputs {
		output := &stream.RTMPOutputs[i]
		parsed, err := url.Parse(output.URL)
		if err != nil || (parsed.Scheme != "rtmp" && parsed.Scheme != "rtmps") || parsed.Host == "" {
			return fmt.Errorf("invalid RTMP output URL %q", output.URL)
		}
		if output.VideoCodec == "" {
			output.VideoCodec = "copy"
		}
		if output.VideoCodec != "copy" {
			return fmt.Errorf("RTMP transcoding is disabled; video_codec must be copy")
		}
		if output.Reconnect.InitialDelay == 0 && output.Reconnect.MaxDelay == 0 {
			output.Reconnect.InitialDelay = time.Second
			output.Reconnect.MaxDelay = 10 * time.Second
		}
		if output.Reconnect.InitialDelay <= 0 || output.Reconnect.MaxDelay <= 0 || output.Reconnect.InitialDelay > output.Reconnect.MaxDelay {
			return fmt.Errorf("RTMP reconnect delays must be positive and initial_delay must not exceed max_delay")
		}
	}
	return nil
}
