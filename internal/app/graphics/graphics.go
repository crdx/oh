package graphics

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"fmt"
	"image"
	"io"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"crdx.org/oh/pkg/ui/tty"
)

const (
	openCommand  = "\x1b_G"
	closeCommand = "\x1b\\"

	Probe            = openCommand + "i=1,s=1,v=1,a=q,t=d,f=24;AAAA" + closeCommand
	SupportedReply   = openCommand + "i=1;OK" + closeCommand
	deviceAttempt    = "\x1b[c"
	probeSuccess     = ";OK"
	deviceReplyStart = "\x1b[?"
)

var probeReply = regexp.MustCompile(`\x1b_G[^\x1b]*\x1b\\|\x1b\[\?[0-9;]*c`)

const (
	placeholder    = "\U0010EEEE"
	chunkSize      = 4096
	maximumImageID = 1<<24 - 1

	defaultCellWidth  = 10
	defaultCellHeight = 20
)

var lastImageID atomic.Uint32

func Detect(input *os.File, output *os.File) (int, int, bool) {
	if !tty.Is(input) || !tty.Is(output) {
		return 0, 0, false
	}

	if !isSupported(input, output) {
		return 0, 0, false
	}

	cellWidth, cellHeight := ReadCellSize(output)

	return cellWidth, cellHeight, true
}

func isSupported(input *os.File, output *os.File) bool {
	terminalState, err := term.MakeRaw(int(input.Fd()))
	if err != nil {
		return false
	}
	defer func() { _ = term.Restore(int(input.Fd()), terminalState) }()

	if _, err := io.WriteString(output, Probe+deviceAttempt); err != nil {
		return false
	}

	replies := tty.ReadReplies(input, probeReply, hasDeviceReplied)

	return slices.ContainsFunc(replies, func(reply string) bool { return strings.Contains(reply, probeSuccess) })
}

func hasDeviceReplied(replies []string) bool {
	return slices.ContainsFunc(replies, func(reply string) bool { return strings.HasPrefix(reply, deviceReplyStart) })
}

func ReadCellSize(output *os.File) (int, int) {
	size, err := unix.IoctlGetWinsize(int(output.Fd()), unix.TIOCGWINSZ)
	if err != nil || size.Xpixel == 0 || size.Ypixel == 0 || size.Col == 0 || size.Row == 0 {
		return defaultCellWidth, defaultCellHeight
	}

	return int(size.Xpixel) / int(size.Col), int(size.Ypixel) / int(size.Row)
}

func Place(picture *image.RGBA, cells int) (string, bool) {
	imageID, command, isTransmitted := Transmit(picture, cells)
	if !isTransmitted {
		return "", false
	}

	return command + EncodePlacement(imageID, cells), true
}

func Transmit(picture *image.RGBA, cells int) (int, string, bool) {
	if cells <= 0 || picture == nil || picture.Bounds().Empty() {
		return 0, "", false
	}

	payload, err := encode(picture)
	if err != nil {
		return 0, "", false
	}

	imageID := allocateImageID()
	bounds := picture.Bounds()

	var placement strings.Builder

	for chunk, isLast := range splitChunks(payload) {
		placement.WriteString(openCommand)

		if chunk.isFirst {
			placement.WriteString(strings.Join([]string{
				"a=T",
				"U=1",
				"q=2",
				"f=32",
				"o=z",
				"t=d",
				"i=" + strconv.Itoa(imageID),
				"s=" + strconv.Itoa(bounds.Dx()),
				"v=" + strconv.Itoa(bounds.Dy()),
				"c=" + strconv.Itoa(cells),
				"r=1",
			}, ","))
			placement.WriteString(",")
		}

		placement.WriteString("m=")
		placement.WriteString(formatBool(!isLast))
		placement.WriteString(";")
		placement.WriteString(chunk.text)
		placement.WriteString(closeCommand)
	}

	return imageID, placement.String(), true
}

func EncodePlacement(imageID int, cells int) string {
	if cells <= 0 {
		return ""
	}

	return encodePlacementRow(imageID, cells, 0)
}

func encodeIdentifyingColour(imageID int) string {
	return fmt.Sprintf(
		"\x1b[38;2;%d;%d;%dm", imageID>>16&0xff, imageID>>8&0xff, imageID&0xff,
	)
}

func allocateImageID() int {
	return int(lastImageID.Add(1)-1)%maximumImageID + 1
}

func encode(picture *image.RGBA) (string, error) {
	var buffer bytes.Buffer

	writer := zlib.NewWriter(&buffer)
	bounds := picture.Bounds()

	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		start := picture.PixOffset(bounds.Min.X, y)
		if _, err := writer.Write(picture.Pix[start : start+bounds.Dx()*4]); err != nil {
			return "", err
		}
	}

	if err := writer.Close(); err != nil {
		return "", err
	}

	return base64.StdEncoding.EncodeToString(buffer.Bytes()), nil
}

type chunk struct {
	text    string
	isFirst bool
}

func splitChunks(payload string) func(func(chunk, bool) bool) {
	return func(yield func(chunk, bool) bool) {
		for start := 0; start < len(payload); start += chunkSize {
			end := min(start+chunkSize, len(payload))

			if !yield(chunk{text: payload[start:end], isFirst: start == 0}, end == len(payload)) {
				return
			}
		}
	}
}

func formatBool(isSet bool) string {
	if isSet {
		return "1"
	}

	return "0"
}
