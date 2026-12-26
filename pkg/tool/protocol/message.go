package protocol

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

const (
	TypeHello     = "hello"
	TypeGoodbye   = "goodbye"
	TypeFrame     = "frame"
	TypeAnimation = "animation"
	TypeApproval  = "approval"
)

const (
	KeyType      = "type"
	KeyArguments = "arguments"
	KeyTitle     = "title"
	KeyText      = "text"
	KeyFrames    = "frames"
	KeyInterval  = "interval"
	KeyError     = "error"
	KeyWidth     = "width"
	KeyHeight    = "height"
	KeyQuestion  = "question"
	KeyFields    = "fields"
	KeyValues    = "values"
)

const (
	maximumLineBytes = 64 << 20
	excerptBytes     = 64
)

var ErrNotAnObject = errors.New("not a JSON object")

type Message map[string]json.RawMessage

func Decode(line []byte) (Message, error) {
	line = bytes.TrimSpace(line)
	if len(line) == 0 || line[0] != '{' {
		return nil, ErrNotAnObject
	}
	var message Message
	if err := json.Unmarshal(line, &message); err != nil {
		return nil, err
	}
	return message, nil
}

func Encode(fields map[string]any) ([]byte, error) {
	line, err := json.Marshal(fields)
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

func (self Message) GetType() string { return self.GetString(KeyType) }

func (self Message) GetString(key string) string {
	var text string
	_ = json.Unmarshal(self[key], &text)
	return text
}

func (self Message) Into(key string, target any) error {
	raw, isPresent := self[key]
	if !isPresent {
		return fmt.Errorf(Missing, key)
	}
	return json.Unmarshal(raw, target)
}

func Excerpt(line []byte) []byte {
	if len(line) <= excerptBytes {
		return line
	}
	return append(bytes.ToValidUTF8(line[:excerptBytes], nil), Ellipsis...)
}

func ReadLine(reader *bufio.Reader) ([]byte, error) {
	var line []byte
	for {
		chunk, isPrefix, err := reader.ReadLine()
		if err != nil {
			if errors.Is(err, io.EOF) && len(line) > 0 {
				return line, nil
			}
			return nil, err
		}
		line = append(line, chunk...)
		if len(line) > maximumLineBytes {
			return nil, fmt.Errorf(Unreadable, Excerpt(line))
		}
		if !isPrefix {
			return line, nil
		}
	}
}
