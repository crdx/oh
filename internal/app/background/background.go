package background

import (
	"image/color"
	"regexp"
	"strconv"

	"crdx.org/oh/pkg/ui/style"
)

const (
	Query        = "\x1b]11;?\x1b\\"
	ReplyPattern = `\x1b\]11;[^\x07\x1b]*(?:\x07|\x1b\\)`
)

var colourReply = regexp.MustCompile(`^\x1b\]11;rgba?:([0-9a-fA-F]{1,4})/([0-9a-fA-F]{1,4})/([0-9a-fA-F]{1,4})(?:/[0-9a-fA-F]{1,4})?(?:\x07|\x1b\\)$`)

func Read(replies []string) style.Background {
	for _, reply := range replies {
		if colour, isColour := parse(reply); isColour {
			return style.BackgroundOf(colour)
		}
	}

	return style.DarkBackground
}

func parse(reply string) (color.RGBA, bool) {
	match := colourReply.FindStringSubmatch(reply)
	if match == nil {
		return color.RGBA{}, false
	}

	return color.RGBA{R: scaleChannel(match[1]), G: scaleChannel(match[2]), B: scaleChannel(match[3]), A: 0xff}, true
}

func scaleChannel(digits string) uint8 {
	value, _ := strconv.ParseUint(digits, 16, 16)
	maximum := uint64(1)<<(4*len(digits)) - 1

	return uint8((value*0xff + maximum/2) / maximum) //nolint:gosec // a channel scaled to at most 0xff
}
