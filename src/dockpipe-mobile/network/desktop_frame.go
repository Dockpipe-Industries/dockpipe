package network

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"io"
)

const desktopVideoHeaderBytes = 32
const desktopMaximumWidth = 960
const desktopMaximumHeight = 540

// DesktopFrame is one complete immutable RGBA frame.
type DesktopFrame struct {
	Sequence uint64
	Width    int
	Height   int
	Pixels   []byte
}

func decodeDesktopFrame(payload []byte, previous uint64) (DesktopFrame, error) {
	if len(payload) <= desktopVideoHeaderBytes || len(payload) > desktopMaximumMedia ||
		string(payload[:4]) != "DNP\x01" || payload[4] != 1 || payload[5] != 1 ||
		payload[6] != 0 || payload[7] != 0 {
		return DesktopFrame{}, errors.New("the host sent an invalid lossless desktop frame")
	}

	width := binary.BigEndian.Uint32(payload[8:12])
	height := binary.BigEndian.Uint32(payload[12:16])
	sequence := binary.BigEndian.Uint64(payload[24:32])
	if width < 2 || width > desktopMaximumWidth || width%2 != 0 ||
		height < 2 || height > desktopMaximumHeight || height%2 != 0 || sequence <= previous {
		return DesktopFrame{}, errors.New("the lossless desktop frame changed its bounds or order")
	}

	compressed := bytes.NewReader(payload[desktopVideoHeaderBytes:])
	inflater, err := zlib.NewReader(compressed)
	if err != nil {
		return DesktopFrame{}, errors.New("the lossless desktop frame could not be decoded")
	}
	defer inflater.Close()

	pixels := make([]byte, int(width*height*4))
	if _, err := io.ReadFull(inflater, pixels); err != nil {
		return DesktopFrame{}, errors.New("the lossless desktop pixels were incomplete")
	}
	var overflow [1]byte
	if _, err := io.ReadFull(inflater, overflow[:]); err != io.EOF || compressed.Len() != 0 {
		return DesktopFrame{}, errors.New("the lossless desktop pixels exceeded their bounds or failed verification")
	}

	for offset := 0; offset < len(pixels); offset += 4 {
		pixels[offset], pixels[offset+2] = pixels[offset+2], pixels[offset]
		pixels[offset+3] = 255
	}
	return DesktopFrame{Sequence: sequence, Width: int(width), Height: int(height), Pixels: pixels}, nil
}
