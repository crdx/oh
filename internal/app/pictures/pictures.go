package pictures

import (
	"bytes"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	MaxStoredBytes = 16 << 20
	DisplayWidth   = 800
)

func shrink(data []byte) ([]byte, int, int, error) {
	picture, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, 0, 0, fmt.Errorf("decode the picture: %w", err)
	}

	bounds := picture.Bounds()
	width, height := bounds.Dx(), bounds.Dy()

	if width > DisplayWidth {
		height = max(height*DisplayWidth/width, 1)
		width = DisplayWidth

		smaller := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.CatmullRom.Scale(smaller, smaller.Bounds(), picture, bounds, draw.Over, nil)
		picture = smaller
	}

	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		return nil, 0, 0, fmt.Errorf("encode the picture: %w", err)
	}

	return buffer.Bytes(), width, height, nil
}
