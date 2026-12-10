package placeholder

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strconv"

	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h264"
	"github.com/bluenviron/mediacommon/v2/pkg/codecs/h265"
)

type Config struct {
	Codec  string
	Width  int
	Height int
	FPS    int
	Path   string
}

func Generate(ctx context.Context, cfg Config) ([][]byte, error) {
	var codecArgs []string
	var muxer string
	switch cfg.Codec {
	case "h264":
		codecArgs = []string{
			"-c:v", "libx264",
			"-preset", "ultrafast",
			"-tune", "stillimage,zerolatency",
			"-x264-params", "keyint=1:min-keyint=1:scenecut=0:repeat-headers=1",
		}
		muxer = "h264"
	case "h265", "hevc":
		codecArgs = []string{
			"-c:v", "libx265",
			"-preset", "ultrafast",
			"-tune", "zerolatency",
			"-x265-params", "keyint=1:min-keyint=1:scenecut=0:repeat-headers=1:log-level=error",
		}
		muxer = "hevc"
	default:
		return nil, fmt.Errorf("unsupported codec %q", cfg.Codec)
	}

	filter := fmt.Sprintf(
		"scale=%d:%d:force_original_aspect_ratio=decrease,pad=%d:%d:(ow-iw)/2:(oh-ih)/2",
		cfg.Width, cfg.Height, cfg.Width, cfg.Height,
	)
	args := []string{
		"-v", "error",
		"-i", cfg.Path,
		"-vf", filter,
		"-frames:v", "1",
		"-an",
		"-r", strconv.Itoa(cfg.FPS),
		"-pix_fmt", "yuv420p",
	}
	args = append(args, codecArgs...)
	args = append(args, "-f", muxer, "pipe:1")

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("encode placeholder: %w: %s", err, stderr.String())
	}

	var annexB h264.AnnexB
	if err := annexB.Unmarshal(stdout.Bytes()); err != nil {
		return nil, fmt.Errorf("parse encoded placeholder: %w", err)
	}
	return annexB, nil
}

func IsRandomAccess(codec string, au [][]byte) bool {
	switch codec {
	case "h264":
		return h264.IsRandomAccess(au)
	case "h265", "hevc":
		return h265.IsRandomAccess(au)
	default:
		return false
	}
}
