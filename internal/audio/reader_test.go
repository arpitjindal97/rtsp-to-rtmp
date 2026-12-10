package audio

import (
	"slices"
	"testing"
	"time"
)

func TestBuildSourceArgsTranscodesOnlyAudioToStandardAAC(t *testing.T) {
	args := BuildSourceArgs("rtsp://camera.example/stream", 3*time.Second)
	for _, pair := range [][2]string{
		{"-timeout", "3000000"},
		{"-analyzeduration", "0"},
		{"-probesize", "32"},
		{"-map", "0:a:0"},
		{"-c:a", "aac"},
		{"-b:a", "128k"},
		{"-ar", "44100"},
		{"-ac", "2"},
		{"-flush_packets", "1"},
		{"-f", "adts"},
	} {
		if !containsArgPair(args, pair[0], pair[1]) {
			t.Fatalf("args missing %q %q: %q", pair[0], pair[1], args)
		}
	}
	if !slices.Contains(args, "-vn") {
		t.Fatalf("args do not disable video: %q", args)
	}
}

func containsArgPair(values []string, first, second string) bool {
	for i := 0; i+1 < len(values); i++ {
		if values[i] == first && values[i+1] == second {
			return true
		}
	}
	return false
}
