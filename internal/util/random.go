package util

import (
	"crypto/rand"
	"encoding/hex"
)

func NewToken() string {
	buffer := make([]byte, 32)
	_, _ = rand.Read(buffer)

	return hex.EncodeToString(buffer)
}
