package util

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
)

func FormatJSONScalar(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}

	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}

	var number json.Number
	if json.Unmarshal(raw, &number) == nil {
		return number.String()
	}

	var isTrue bool
	if json.Unmarshal(raw, &isTrue) == nil {
		return strconv.FormatBool(isTrue)
	}

	return ""
}

func IsIncompleteJSON(data []byte) bool {
	var value json.RawMessage
	err := json.NewDecoder(bytes.NewReader(data)).Decode(&value)
	return errors.Is(err, io.ErrUnexpectedEOF)
}
