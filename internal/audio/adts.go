package audio

import (
	"fmt"
	"io"
)

type ADTSReader struct {
	reader io.Reader
}

func NewADTSReader(reader io.Reader) *ADTSReader {
	return &ADTSReader{reader: reader}
}

func (r *ADTSReader) Next() ([]byte, error) {
	header := make([]byte, 7)
	if _, err := io.ReadFull(r.reader, header); err != nil {
		return nil, err
	}
	if header[0] != 0xff || header[1]&0xf6 != 0xf0 {
		return nil, fmt.Errorf("invalid ADTS sync word")
	}

	headerLength := 7
	if header[1]&1 == 0 {
		headerLength = 9
		crc := make([]byte, 2)
		if _, err := io.ReadFull(r.reader, crc); err != nil {
			return nil, err
		}
	}
	frameLength := int(header[3]&3)<<11 | int(header[4])<<3 | int(header[5]>>5)
	if frameLength < headerLength {
		return nil, fmt.Errorf("invalid ADTS frame length %d", frameLength)
	}
	payload := make([]byte, frameLength-headerLength)
	if _, err := io.ReadFull(r.reader, payload); err != nil {
		return nil, err
	}
	return payload, nil
}
