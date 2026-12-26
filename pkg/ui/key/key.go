package key

import (
	"bufio"
	"errors"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"

	"golang.org/x/sys/unix"
)

type Code int

const (
	Rune Code = iota
	Enter
	Backspace
	Delete
	Left
	Right
	Up
	Down
	Home
	End
	PageUp
	PageDown
	Escape
	Paste
	Clipboard
	FocusIn
	FocusOut
	Unknown
)

type Modifier int

const (
	Shift Modifier = 1 << iota
	Alt
	Ctrl
)

func (self Modifier) Has(mask Modifier) bool {
	return self&mask == mask
}

type Key struct {
	Code      Code
	Value     rune
	Mod       Modifier
	Text      string
	Clipboard *ClipboardReport
}

func (self Key) IsCancel() bool {
	return self.Code == Escape || self.Code == Rune && self.Mod == Ctrl && self.Value == 'c'
}

func (self Key) IsStop() bool {
	return self.Code == Escape || self.Code == Rune && self.Mod.Has(Ctrl) && self.Value == 'd'
}

type Decoder struct {
	reader                *bufio.Reader
	hasEscapeContinuation func() bool
}

func NewDecoder(reader *bufio.Reader) *Decoder {
	return newDecoder(reader, nil)
}

func NewTerminalDecoder(reader *bufio.Reader, terminal *os.File) *Decoder {
	return newDecoder(reader, func() bool {
		return hasTerminalInput(terminal, escapeSequenceTimeout)
	})
}

func newDecoder(reader *bufio.Reader, hasEscapeContinuation func() bool) *Decoder {
	return &Decoder{reader: reader, hasEscapeContinuation: hasEscapeContinuation}
}

const (
	escapeByte            = '\x1b'
	bellByte              = '\x07'
	delByte               = '\x7f'
	controlSlashByte      = '\x1f'
	escapeSequenceTimeout = 100 * time.Millisecond
)

func hasTerminalInput(terminal *os.File, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)

	for {
		remainingTime := time.Until(deadline)
		if remainingTime <= 0 {
			return false
		}

		descriptors := []unix.PollFd{{
			Fd:     int32(terminal.Fd()), //nolint:gosec // Unix file descriptors fit PollFd
			Events: unix.POLLIN,
		}}
		ready, err := unix.Poll(descriptors, max(1, int(remainingTime.Milliseconds())))
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if err != nil || ready == 0 {
			return false
		}

		return descriptors[0].Revents&unix.POLLIN != 0
	}
}

const (
	Enable  = "\x1b[>1u\x1b[?2004h\x1b[?1004h\x1b[?5522h"
	Disable = "\x1b[?5522l\x1b[?1004l\x1b[?2004l\x1b[<u"
)

func (self *Decoder) ReadNext() (Key, error) {
	first, _, err := self.reader.ReadRune()
	if err != nil {
		return Key{}, err
	}

	if first == escapeByte {
		return self.readEscape()
	}

	if first == '\r' {
		self.swallow('\n')

		return Key{Code: Enter}, nil
	}

	return decodePlain(first), nil
}

func (self *Decoder) swallow(value rune) {
	if self.reader.Buffered() == 0 {
		return
	}

	if next, err := self.reader.Peek(1); err == nil && rune(next[0]) == value {
		_, _ = self.reader.Discard(1)
	}
}

func decodePlain(value rune) Key {
	switch {
	case value == '\t':
		return Key{Code: Rune, Value: '\t'}
	case value == '\b' || value == delByte:
		return Key{Code: Backspace}
	case value == controlSlashByte:
		return Key{Code: Rune, Value: '/', Mod: Ctrl}
	case value >= 1 && value <= 26:
		return Key{Code: Rune, Value: value + 'a' - 1, Mod: Ctrl}
	case value < ' ':
		return Key{Code: Unknown}
	}

	return Key{Code: Rune, Value: value}
}

func (self *Decoder) readEscape() (Key, error) {
	if !self.doesEscapeContinue() {
		return Key{Code: Escape}, nil
	}

	next, _, err := self.reader.ReadRune()
	if err != nil {
		return Key{}, err
	}

	switch next {
	case '[':
		return self.readParameters()
	case 'O':
		return self.readApplicationCursor()
	case ']':
		return self.readOSCommand()
	}

	return self.decodeAlt(next), nil
}

const maxCommandBytes = 1 << 16

func (self *Decoder) readOSCommand() (Key, error) {
	var command strings.Builder
	isOverlong := false

	for {
		next, _, err := self.reader.ReadRune()
		if err != nil {
			return Key{}, err
		}

		if next == bellByte {
			break
		}

		if next == escapeByte {
			terminator, _, err := self.reader.ReadRune()
			if err != nil {
				return Key{}, err
			}
			if terminator == '\\' {
				break
			}
			return Key{Code: Unknown}, nil
		}

		if command.Len() >= maxCommandBytes {
			isOverlong = true
			continue
		}

		command.WriteRune(next)
	}

	if isOverlong {
		return Key{Code: Unknown}, nil
	}

	if keypress, isClipboard := parseClipboardReport(command.String()); isClipboard {
		return keypress, nil
	}

	return Key{Code: Unknown}, nil
}

func (self *Decoder) doesEscapeContinue() bool {
	return self.reader.Buffered() > 0 ||
		self.hasEscapeContinuation != nil && self.hasEscapeContinuation()
}

func (self *Decoder) decodeAlt(value rune) Key {
	if value == '\r' {
		self.swallow('\n')
		return Key{Code: Enter, Mod: Alt}
	}

	keypress := decodePlain(value)
	if keypress.Code != Unknown {
		keypress.Mod |= Alt
	}

	return keypress
}

func (self *Decoder) readApplicationCursor() (Key, error) {
	final, _, err := self.reader.ReadRune()
	if err != nil {
		return Key{}, err
	}

	if final == 'M' {
		return Key{Code: Enter}, nil
	}

	code, isFound := letters[final]
	if !isFound {
		return Key{Code: Unknown}, nil
	}

	return Key{Code: code}, nil
}

func (self *Decoder) readParameters() (Key, error) {
	var parameters strings.Builder

	for {
		next, _, err := self.reader.ReadRune()
		if err != nil {
			return Key{}, err
		}

		if next >= ' ' && next <= '?' {
			parameters.WriteRune(next)
			continue
		}

		if next == '~' && parameters.String() == pasteStart {
			return self.readPaste()
		}

		return decodeCSI(parameters.String(), next), nil
	}
}

const (
	pasteStart = "200"
	pasteEnd   = "\x1b[201~"
)

func (self *Decoder) readPaste() (Key, error) {
	var text strings.Builder
	for !strings.HasSuffix(text.String(), pasteEnd) {
		next, _, err := self.reader.ReadRune()
		if err != nil {
			return Key{}, err
		}
		text.WriteRune(next)
	}

	return Key{Code: Paste, Text: strings.TrimSuffix(text.String(), pasteEnd)}, nil
}

func decodeCSI(parameters string, final rune) Key {
	switch final {
	case 'u':
		return decodeUnicodeKey(parameters)
	case '~':
		return decodeTilde(parameters)
	case 'I':
		return Key{Code: FocusIn}
	case 'O':
		return Key{Code: FocusOut}
	case 'Z':
		return Key{Code: Rune, Value: '\t', Mod: Shift}
	}

	code, isFound := letters[final]
	if !isFound {
		return Key{Code: Unknown}
	}

	return Key{Code: code, Mod: parseModifiers(parameters)}
}

var letters = map[rune]Code{
	'A': Up,
	'B': Down,
	'C': Right,
	'D': Left,
	'F': End,
	'H': Home,
}

var codepoints = map[int]Code{
	13:    Enter,
	27:    Escape,
	127:   Backspace,
	57414: Enter,
	57417: Left,
	57418: Right,
	57419: Up,
	57420: Down,
	57421: PageUp,
	57422: PageDown,
	57423: Home,
	57424: End,
	57426: Delete,
}

const lockModifiers Modifier = 64 | 128

const (
	functionalKeyFirst = 57344
	functionalKeyLast  = 63743
)

var keypadText = map[int]rune{
	57399: '0',
	57400: '1',
	57401: '2',
	57402: '3',
	57403: '4',
	57404: '5',
	57405: '6',
	57406: '7',
	57407: '8',
	57408: '9',
	57409: '.',
	57410: '/',
	57411: '*',
	57412: '-',
	57413: '+',
	57415: '=',
	57416: ',',
}

func decodeUnicodeKey(parameters string) Key {
	number, found := parseField(parameters, 0)
	if !found {
		return Key{Code: Unknown}
	}

	modifier := parseModifiers(parameters)

	if code, isFound := codepoints[number]; isFound {
		return Key{Code: code, Mod: modifier}
	}

	if value, isKeypadText := keypadText[number]; isKeypadText {
		return Key{Code: Rune, Value: value, Mod: modifier}
	}

	if number < 0 || number > unicode.MaxRune ||
		number >= functionalKeyFirst && number <= functionalKeyLast {
		return Key{Code: Unknown}
	}

	return Key{Code: Rune, Value: rune(number), Mod: modifier}
}

func decodeTilde(parameters string) Key {
	number, _ := parseField(parameters, 0)

	switch number {
	case 1:
		return Key{Code: Home, Mod: parseModifiers(parameters)}
	case 3:
		return Key{Code: Delete, Mod: parseModifiers(parameters)}
	case 4:
		return Key{Code: End, Mod: parseModifiers(parameters)}
	case 5:
		return Key{Code: PageUp, Mod: parseModifiers(parameters)}
	case 6:
		return Key{Code: PageDown, Mod: parseModifiers(parameters)}
	case 7:
		return Key{Code: Home, Mod: parseModifiers(parameters)}
	case 8:
		return Key{Code: End, Mod: parseModifiers(parameters)}
	}

	return Key{Code: Unknown}
}

func parseModifiers(parameters string) Modifier {
	encodedModifier, found := parseField(parameters, 1)
	if !found || encodedModifier < 1 {
		return 0
	}

	return Modifier(encodedModifier-1) &^ lockModifiers
}

func parseField(parameters string, index int) (int, bool) {
	fields := strings.Split(parameters, ";")
	if index >= len(fields) {
		return 0, false
	}

	head, _, _ := strings.Cut(fields[index], ":")

	value, err := strconv.Atoi(head)
	if err != nil {
		return 0, false
	}

	return value, true
}
