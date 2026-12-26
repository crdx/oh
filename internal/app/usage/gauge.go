package usage

import (
	"fmt"
	"image"
	"image/color"
	"os"
	"sync"

	"crdx.org/oh/internal/app/graphics"
	"crdx.org/oh/pkg/ui/style"
)

const (
	barPadding     = 5
	tickCells      = 8
	tickDivisor    = 2
	mostPlacements = 64
)

type Graphics struct {
	CellWidth  int
	CellHeight int
}

type Measure func() (Graphics, bool)

type Gauges struct {
	measure Measure

	mutex      sync.Mutex
	placements map[string]string
}

func NewGauges(measure Measure) *Gauges {
	return &Gauges{measure: measure, placements: map[string]string{}}
}

func BuildTerminalGauges(input *os.File, output *os.File) *Gauges {
	cellWidth, cellHeight, hasGraphics := graphics.Detect(input, output)
	return BuildGauges(output, cellWidth, cellHeight, hasGraphics)
}

func BuildGauges(output *os.File, cellWidth int, cellHeight int, hasGraphics bool) *Gauges {
	if !hasGraphics {
		return NewGauges(nil)
	}

	return NewGauges(func() (Graphics, bool) {
		if width, height := graphics.ReadCellSize(output); width > 0 && height > 0 {
			return Graphics{CellWidth: width, CellHeight: height}, true
		}

		return Graphics{CellWidth: cellWidth, CellHeight: cellHeight}, true
	})
}

func (self *Gauges) Draw(usedPercent int, expectedPercent *int, pace Pace, cells int) string {
	if self != nil && self.measure != nil {
		if drawing, hasGraphics := self.measure(); hasGraphics {
			if placement, isPlaced := self.place(usedPercent, expectedPercent, pace, cells, drawing); isPlaced {
				return placement
			}
		}
	}

	return renderBlockGauge(usedPercent, expectedPercent, pace, cells)
}

func (self *Gauges) place(
	usedPercent int, expectedPercent *int, pace Pace, cells int, drawing Graphics,
) (string, bool) {
	key := formatGaugeKey(usedPercent, expectedPercent, pace, cells, drawing)

	self.mutex.Lock()
	defer self.mutex.Unlock()

	if placement, isKnown := self.placements[key]; isKnown {
		return placement, true
	}

	placement, isPlaced := graphics.Place(
		drawGaugeImage(usedPercent, expectedPercent, pace, cells, drawing), cells,
	)
	if !isPlaced {
		return "", false
	}

	if len(self.placements) >= mostPlacements {
		clear(self.placements)
	}

	self.placements[key] = placement

	return placement, true
}

func formatGaugeKey(usedPercent int, expectedPercent *int, pace Pace, cells int, drawing Graphics) string {
	pacePercent := -1
	if expectedPercent != nil {
		pacePercent = *expectedPercent
	}

	fill, dim := getPaceColour(pace), style.GetDimColour()
	track := style.Recede(dim)

	return fmt.Sprintf(
		"%d/%d/%d/%d/%dx%d/%x/%x/%x",
		usedPercent, pacePercent, pace, cells, drawing.CellWidth, drawing.CellHeight,
		[]uint8{fill.R, fill.G, fill.B}, []uint8{dim.R, dim.G, dim.B}, []uint8{track.R, track.G, track.B},
	)
}

func drawGaugeImage(usedPercent int, expectedPercent *int, pace Pace, cells int, drawing Graphics) *image.RGBA {
	pixelWidth := cells * drawing.CellWidth
	pixelHeight := drawing.CellHeight

	picture := image.NewRGBA(image.Rect(0, 0, pixelWidth, pixelHeight))

	padding := pixelHeight / barPadding
	fillWidth := usedPercent * pixelWidth / percentCeiling

	tickColumn := -1
	tickHalf := max(1, drawing.CellWidth/tickCells)

	if expectedPercent != nil {
		tickColumn = *expectedPercent * pixelWidth / percentCeiling
	}

	fill := getPaceColour(pace)
	track := style.Recede(style.GetDimColour())

	for y := padding; y < pixelHeight-padding; y++ {
		for x := range pixelWidth {
			isFilled := x < fillWidth

			pixel := track
			if isFilled {
				pixel = fill
			}

			if tickColumn >= 0 && calculateAbsolute(x-tickColumn) <= tickHalf {
				pixel = style.GetDimColour()
				if isFilled {
					pixel = scale(fill, tickDivisor)
				}
			}

			picture.SetRGBA(x, y, pixel)
		}
	}

	return picture
}

func scale(value color.RGBA, divisor uint8) color.RGBA {
	return color.RGBA{
		R: value.R / divisor,
		G: value.G / divisor,
		B: value.B / divisor,
		A: value.A,
	}
}

func calculateAbsolute(value int) int {
	if value < 0 {
		return -value
	}

	return value
}
