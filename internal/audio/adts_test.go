package audio

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"
)

func TestGenerateSilenceProducesAACAccessUnit(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	au, err := GenerateSilence(ctx, "ffmpeg")
	if err != nil {
		t.Fatal(err)
	}
	if len(au) == 0 {
		t.Fatal("silent AAC access unit is empty")
	}
}

func TestADTSReaderReturnsRawAccessUnits(t *testing.T) {
	stream := append(adtsFrame([]byte{0x01, 0x02, 0x03}), adtsFrame([]byte{0x04, 0x05})...)
	reader := NewADTSReader(bytes.NewReader(stream))

	first, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(first, []byte{0x01, 0x02, 0x03}) {
		t.Fatalf("first AU = %x", first)
	}
	second, err := reader.Next()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(second, []byte{0x04, 0x05}) {
		t.Fatalf("second AU = %x", second)
	}
	if _, err := reader.Next(); err != io.EOF {
		t.Fatalf("final error = %v", err)
	}
}

func TestADTSReaderRejectsInvalidSyncWord(t *testing.T) {
	reader := NewADTSReader(bytes.NewReader([]byte{0x00, 0x01, 0x02, 0x03, 0x04, 0x05, 0x06}))
	if _, err := reader.Next(); err == nil {
		t.Fatal("Next() accepted invalid ADTS header")
	}
}

func adtsFrame(payload []byte) []byte {
	length := len(payload) + 7
	header := []byte{
		0xff, 0xf1, 0x50,
		0x80 | byte(length>>11),
		byte(length >> 3),
		byte((length&7)<<5) | 0x1f,
		0xfc,
	}
	return append(header, payload...)
}
