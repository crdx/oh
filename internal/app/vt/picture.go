package vt

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"io"
	"strconv"
	"strings"

	"crdx.org/oh/internal/app/graphics"
)

type picture struct {
	image   image.Image
	columns int
	rows    int
}

type pictureCell struct {
	id, row, column int
}

type transmission struct {
	control map[string]string
	data    strings.Builder
}

func (self *Screen) KeepPictures() {
	self.keepsPictures = true
	self.pictures = map[int]picture{}
}

func (self *Screen) applyGraphicsCommand(payload string) {
	controlText, data, _ := strings.Cut(payload, ";")
	control := map[string]string{}
	for pair := range strings.SplitSeq(controlText, ",") {
		if key, value, isPair := strings.Cut(pair, "="); isPair {
			control[key] = value
		}
	}

	if self.transmission == nil {
		if action := control["a"]; action != "T" && action != "t" {
			return
		}
		self.transmission = &transmission{control: control}
	}

	self.transmission.data.WriteString(data)
	if control["m"] == "1" {
		return
	}

	message := self.transmission
	self.transmission = nil

	id, err := strconv.Atoi(message.control["i"])
	if err != nil {
		self.failf("the screen was sent a picture with no id: %q", controlText)
		return
	}

	content, err := decodePicture(message.control, message.data.String())
	if err != nil {
		self.failf("the screen could not read picture %d: %v", id, err)
		return
	}

	self.pictures[id] = content
}

func decodePicture(control map[string]string, data string) (picture, error) {
	payload, err := base64.StdEncoding.DecodeString(data)
	if err != nil {
		return picture{}, err
	}

	if control["o"] == "z" {
		reader, err := zlib.NewReader(bytes.NewReader(payload))
		if err != nil {
			return picture{}, err
		}
		payload, err = io.ReadAll(reader)
		if err != nil {
			return picture{}, err
		}
	}

	columns, columnsErr := strconv.Atoi(control["c"])
	rows, rowsErr := strconv.Atoi(control["r"])
	if columnsErr != nil || rowsErr != nil || columns < 1 || rows < 1 {
		return picture{}, errUnsizedPicture
	}

	pixels, err := decodePixels(control, payload)
	if err != nil {
		return picture{}, err
	}

	return picture{image: pixels, columns: columns, rows: rows}, nil
}

func decodePixels(control map[string]string, payload []byte) (image.Image, error) {
	format := control["f"]
	if format == "100" {
		return png.Decode(bytes.NewReader(payload))
	}

	width, widthErr := strconv.Atoi(control["s"])
	height, heightErr := strconv.Atoi(control["v"])
	if widthErr != nil || heightErr != nil || width < 1 || height < 1 {
		return nil, errUnsizedPixels
	}

	pixelBytes := map[string]int{"32": 4, "24": 3}[format]
	if pixelBytes == 0 {
		return nil, errUnknownFormat
	}
	if len(payload) != width*height*pixelBytes {
		return nil, errShortPixels
	}

	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	if pixelBytes == 4 {
		copy(canvas.Pix, payload)
		return canvas, nil
	}

	for at := range width * height {
		copy(canvas.Pix[at*4:at*4+3], payload[at*3:at*3+3])
		canvas.Pix[at*4+3] = 0xff
	}

	return canvas, nil
}

func (self *Screen) placePicture(grapheme string) *pictureCell {
	id, isColoured := parsePictureID(self.style.foreground)
	if !isColoured {
		self.failf("the screen was sent a picture placeholder with no id colour")
		return nil
	}

	marks := []rune(strings.TrimPrefix(grapheme, graphics.Placeholder))
	if len(marks) > 2 {
		id |= self.findMarkIndex(marks[2]) << 24
	}

	cell := &pictureCell{id: id}
	switch {
	case len(marks) >= 2:
		cell.row = self.findMarkIndex(marks[0])
		cell.column = self.findMarkIndex(marks[1])
	case self.column > 0 && self.row < len(self.rows) && self.column-1 < len(self.rows[self.row]):
		if left := self.rows[self.row][self.column-1].picture; left != nil && left.id == id {
			cell.row = left.row
			cell.column = left.column + 1
		}
	}

	if _, isSent := self.pictures[id]; !isSent {
		self.failf("the screen was sent a placeholder for picture %d before the picture", id)
		return nil
	}

	return cell
}

func (self *Screen) findMarkIndex(mark rune) int {
	index, isMark := graphics.FindMarkIndex(mark)
	if !isMark {
		self.failf("the screen was sent a picture placeholder with an unknown mark: %U", mark)
	}

	return index
}

func parsePictureID(foreground string) (int, bool) {
	parts := strings.Split(foreground, ";")
	switch {
	case len(parts) == 5 && parts[0] == "38" && parts[1] == "2":
		red, _ := strconv.Atoi(parts[2])
		green, _ := strconv.Atoi(parts[3])
		blue, _ := strconv.Atoi(parts[4])
		return red<<16 | green<<8 | blue, true
	case len(parts) == 3 && parts[0] == "38" && parts[1] == "5":
		index, _ := strconv.Atoi(parts[2])
		return index, true
	default:
		return 0, false
	}
}

func (self *Screen) findPictureRun(row []Cell, column int) (string, int) {
	first := row[column].picture
	count := 1
	for column+count < len(row) {
		next := row[column+count].picture
		if next == nil || next.id != first.id || next.row != first.row || next.column != first.column+count {
			break
		}
		count++
	}

	source := self.pictures[first.id]
	bounds := source.image.Bounds()
	crop := image.Rect(
		bounds.Min.X+first.column*bounds.Dx()/source.columns,
		bounds.Min.Y+first.row*bounds.Dy()/source.rows,
		bounds.Min.X+min(first.column+count, source.columns)*bounds.Dx()/source.columns,
		bounds.Min.Y+(first.row+1)*bounds.Dy()/source.rows,
	)
	part := image.NewRGBA(image.Rect(0, 0, crop.Dx(), crop.Dy()))
	draw.Draw(part, part.Bounds(), source.image, crop.Min, draw.Src)

	var drawing bytes.Buffer
	if err := png.Encode(&drawing, part); err != nil {
		return strings.Repeat(graphics.Placeholder, count), count
	}

	return "\x1b_Ga=T,f=100,q=2,c=" + strconv.Itoa(count) + ",r=1;" +
		base64.StdEncoding.EncodeToString(drawing.Bytes()) + "\x1b\\", count
}

var (
	errUnsizedPicture = errors.New("it has no cell size (c= and r=)")
	errUnsizedPixels  = errors.New("it has no pixel size (s= and v=)")
	errUnknownFormat  = errors.New("its format is not f=24, f=32 or f=100")
	errShortPixels    = errors.New("its pixels do not match its pixel size")
)
