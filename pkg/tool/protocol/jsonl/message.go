package jsonl

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"crdx.org/oh/pkg/tool/protocol"
)

const (
	TypeStart  = "start"
	TypeReply  = "reply"
	TypeForm   = "form"
	TypeFinish = "finish"
)

const (
	KeyType      = "type"
	KeyID        = "id"
	KeyArguments = "arguments"
	KeyTitle     = "title"
	KeyFields    = "fields"
	KeyValues    = "values"
	KeyText      = "text"
	KeyError     = "error"
)

const (
	FieldText   = protocol.FieldText
	FieldInput  = protocol.FieldInput
	FieldEditor = protocol.FieldEditor
)

type (
	Form  = protocol.Form
	Field = protocol.FormField
)

const maximumLineBytes = 64 << 20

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

func (self Message) Type() string { return self.String(KeyType) }

func (self Message) ID() string { return self.String(KeyID) }

func (self Message) Has(key string) bool {
	_, isPresent := self[key]
	return isPresent
}

func (self Message) String(key string) string {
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

func readLine(reader *bufio.Reader) ([]byte, error) {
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
			return nil, fmt.Errorf(Unreadable, line[:64])
		}
		if !isPrefix {
			return line, nil
		}
	}
}
