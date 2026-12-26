package strutil

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func ListOptionNames(usage string) []string {
	var options []string

	for line := range strings.SplitSeq(usage, "\n") {
		for field := range strings.FieldsSeq(line) {
			name := strings.TrimSuffix(field, ",")
			if !strings.HasPrefix(name, "-") || name == "-" {
				break
			}
			options = append(options, name)
		}
	}

	slices.Sort(options)

	return options
}

func Capitalise(text string) string {
	characters := []rune(text)
	if len(characters) > 0 {
		characters[0] = unicode.ToUpper(characters[0])
	}
	return string(characters)
}

func Uncapitalise(text string) string {
	characters := []rune(text)
	if len(characters) > 0 {
		characters[0] = unicode.ToLower(characters[0])
	}
	return string(characters)
}

func CapitaliseSentence(text string) string {
	firstWord, _, _ := strings.Cut(text, " ")
	firstWord, _, _ = strings.Cut(firstWord, "\n")

	if firstWord == "" || isNameLike(firstWord) {
		return text
	}

	return Capitalise(text)
}

func isNameLike(word string) bool {
	return strings.ContainsAny(word, `./:\_`) || strings.ContainsFunc(word, unicode.IsDigit)
}

func OrDash(text string) string {
	if text == "" {
		return "—"
	}

	return text
}

func GetFirstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(line)
}

func MatchesQuery(text string, query string) bool {
	text = strings.ToLower(text)

	for word := range strings.FieldsSeq(strings.ToLower(query)) {
		if !strings.Contains(text, word) {
			return false
		}
	}

	return true
}

func Flatten(text string) string {
	return strings.Join(strings.Fields(strip(text)), " ")
}

func MakeLinesPrintable(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = MakePrintable(line)
	}

	return strings.Join(lines, "\n")
}

func MakePrintable(text string) string {
	var out strings.Builder

	text = escapeSequence.ReplaceAllString(text, "")

	out.Grow(len(text))

	for _, character := range text {
		if !unicode.IsSpace(character) && !unicode.IsControl(character) {
			out.WriteRune(character)
			continue
		}

		out.WriteByte(' ')
	}

	return out.String()
}

const (
	controlSequence = `\[[0-?]*[ -/]*[@-~]?`
	commandString   = `\][^\a\x1b]*(?:\a|\x1b\\)?`
	otherSequence   = `[ -/]*[0-~]?`
)

var escapeSequence = regexp.MustCompile(
	`\x1b(?:` + controlSequence + `|` + commandString + `|` + otherSequence + `)`,
)

func StripControl(text string) string {
	return strings.Map(withoutControl, escapeSequence.ReplaceAllString(text, ""))
}

func MeasureControlFree(text string, from int) int {
	at := from
	for at < len(text) {
		character, size := utf8.DecodeRuneInString(text[at:])
		if character == utf8.RuneError && size <= 1 || withoutControl(character) != character {
			return at
		}
		at += size
	}

	return at
}

func withoutControl(character rune) rune {
	if character == '\n' || character == '\t' || !unicode.IsControl(character) {
		return character
	}

	return -1
}

func strip(text string) string {
	return strings.Map(stripRune, escapeSequence.ReplaceAllString(text, ""))
}

func stripRune(character rune) rune {
	switch {
	case unicode.IsSpace(character):
		return ' '
	case unicode.IsControl(character):
		return -1
	default:
		return character
	}
}

func SplitLines(text string) []string {
	if text == "" {
		return nil
	}

	lines := strings.Split(text, "\n")
	if strings.HasSuffix(text, "\n") {
		lines = lines[:len(lines)-1]
	}

	return lines
}

func ShowEscapes(stream string) string {
	var out strings.Builder

	for _, character := range stream {
		switch {
		case character == '\n':
			out.WriteByte('\n')
		case character == '\\':
			out.WriteString(`\\`)
		case character == '\x1b':
			out.WriteString(`\e`)
		case character == '\r':
			out.WriteString(`\r`)
		case character == '\t':
			out.WriteString(`\t`)
		case character < ' ' || character == 0x7f:
			fmt.Fprintf(&out, `\x%02X`, character)
		default:
			out.WriteRune(character)
		}
	}

	return out.String()
}

func RestoreEscapes(text string) string {
	var out strings.Builder

	for at := 0; at < len(text); at++ {
		if text[at] != '\\' || at+1 >= len(text) {
			out.WriteByte(text[at])
			continue
		}

		switch text[at+1] {
		case '\\':
			out.WriteByte('\\')
			at++
		case 'e':
			out.WriteByte('\x1b')
			at++
		case 'r':
			out.WriteByte('\r')
			at++
		case 't':
			out.WriteByte('\t')
			at++
		case 'x':
			if value, err := strconv.ParseUint(text[at+2:min(at+4, len(text))], 16, 8); err == nil && at+4 <= len(text) {
				out.WriteByte(byte(value))
				at += 3
				continue
			}
			out.WriteByte('\\')
		default:
			out.WriteByte('\\')
		}
	}

	return out.String()
}

func ParseTextItems(values []any) ([]string, int) {
	texts := make([]string, len(values))
	for i, value := range values {
		text, isText := value.(string)
		if !isText {
			return nil, i + 1
		}
		texts[i] = text
	}
	return texts, 0
}

func JoinNonEmpty(parts ...string) string {
	nonEmptyParts := make([]string, 0, len(parts))

	for _, part := range parts {
		if part != "" {
			nonEmptyParts = append(nonEmptyParts, part)
		}
	}

	return strings.Join(nonEmptyParts, " ")
}
