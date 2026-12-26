package tool

import (
	"bytes"
	"context"
	"fmt"
	"sync"
	"unicode/utf8"
)

const outputBufferBytes = 256 << 10

type OutputBuffer struct {
	mutex        sync.Mutex
	contents     []byte
	droppedBytes int
	onLine       func()
}

func NewOutputBuffer(onLine func()) *OutputBuffer {
	return &OutputBuffer{onLine: onLine}
}

func (self *OutputBuffer) Write(data []byte) (int, error) {
	self.mutex.Lock()
	self.append(data)
	onLine := self.onLine
	self.mutex.Unlock()

	if onLine != nil && bytes.ContainsRune(data, '\n') {
		onLine()
	}
	return len(data), nil
}

func (self *OutputBuffer) Reset() {
	self.mutex.Lock()
	self.contents = self.contents[:0]
	self.droppedBytes = 0
	onLine := self.onLine
	self.mutex.Unlock()

	if onLine != nil {
		onLine()
	}
}

func (self *OutputBuffer) String() string {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return string(self.contents[self.countPrefixBytes():])
}

func (self *OutputBuffer) CountDroppedBytes() int {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	return self.droppedBytes + self.countPrefixBytes()
}

type outputKey struct{}

func WithOutput(ctx context.Context, output *OutputBuffer) context.Context {
	return context.WithValue(ctx, outputKey{}, output)
}

func GetLiveOutput(ctx context.Context) *OutputBuffer {
	output, _ := ctx.Value(outputKey{}).(*OutputBuffer)
	return output
}

func (self *OutputBuffer) Report() string {
	self.mutex.Lock()
	defer self.mutex.Unlock()
	prefixBytes := self.countPrefixBytes()
	text := string(self.contents[prefixBytes:])
	if droppedBytes := self.droppedBytes + prefixBytes; droppedBytes > 0 {
		text = fmt.Sprintf("[omitted %d earlier output bytes]\n", droppedBytes) + text
	}
	return text
}

func (self *OutputBuffer) append(data []byte) {
	if len(data) >= outputBufferBytes {
		self.droppedBytes += len(self.contents) + len(data) - outputBufferBytes
		if cap(self.contents) < outputBufferBytes {
			self.contents = make([]byte, outputBufferBytes)
		} else {
			self.contents = self.contents[:outputBufferBytes]
		}
		copy(self.contents, data[len(data)-outputBufferBytes:])
		return
	}

	if excess := len(self.contents) + len(data) - outputBufferBytes; excess > 0 {
		copy(self.contents, self.contents[excess:])
		self.contents = self.contents[:len(self.contents)-excess]
		self.droppedBytes += excess
	}

	requiredBytes := len(self.contents) + len(data)
	if cap(self.contents) < requiredBytes {
		capacity := min(max(2*cap(self.contents), requiredBytes), outputBufferBytes)
		contents := make([]byte, len(self.contents), capacity)
		copy(contents, self.contents)
		self.contents = contents
	}
	self.contents = append(self.contents, data...)
}

func (self *OutputBuffer) countPrefixBytes() int {
	if self.droppedBytes == 0 {
		return 0
	}
	count := 0
	for count < len(self.contents) && !utf8.RuneStart(self.contents[count]) {
		count++
	}
	return count
}
