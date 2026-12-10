package placeholder

import (
	"context"
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestGenerateH265ProducesRandomAccessUnit(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "offline.jpg")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 32, 18))
	for y := 0; y < 18; y++ {
		for x := 0; x < 32; x++ {
			img.Set(x, y, color.RGBA{R: 30, G: 40, B: 50, A: 255})
		}
	}
	if err := jpeg.Encode(file, img, &jpeg.Options{Quality: 85}); err != nil {
		file.Close()
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	au, err := Generate(ctx, Config{
		Codec:  "h265",
		Width:  320,
		Height: 180,
		FPS:    5,
		Path:   path,
	})
	if err != nil {
		t.Fatalf("Generate() error = %v", err)
	}
	if len(au) == 0 {
		t.Fatal("Generate() returned an empty access unit")
	}
	if !IsRandomAccess("h265", au) {
		t.Fatal("placeholder is not a random-access unit")
	}
}
