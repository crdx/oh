package protocol

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
)

type Outcome struct {
	IsFinished bool
	Text       string
	Failure    string
	Violation  error
}

type Hello struct {
	Arguments map[string]any
	Width     int
	Height    int
}

func SendHello(input io.Writer, hello Hello) error {
	if hello.Arguments == nil {
		hello.Arguments = map[string]any{}
	}
	fields := map[string]any{KeyType: TypeHello, KeyArguments: hello.Arguments}
	if hello.Width > 0 && hello.Height > 0 {
		fields[KeyWidth] = hello.Width
		fields[KeyHeight] = hello.Height
	}
	line, err := Encode(fields)
	if err != nil {
		return err
	}
	_, err = input.Write(line)
	return err
}

type Frame struct {
	Title string
	Text  string
}

func Follow(output io.Reader, draw func(frame Frame) error) Outcome {
	var outcome Outcome
	reader := bufio.NewReaderSize(output, 64<<10)
	for {
		line, err := ReadLine(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) {
				outcome.Violation = err
			}
			return outcome
		}
		message, err := Decode(line)
		if err != nil {
			outcome.Violation = fmt.Errorf(NotAMessage, Excerpt(line))
			return outcome
		}
		switch message.Type() {
		case TypeGoodbye:
			if !outcome.IsFinished {
				outcome.IsFinished = true
				outcome.Text = message.String(KeyText)
				outcome.Failure = message.String(KeyError)
			}
		case TypeFrame:
			if outcome.Violation = drawFrame(message, draw); outcome.Violation != nil {
				return outcome
			}
		}
	}
}

func drawFrame(message Message, draw func(frame Frame) error) error {
	if draw == nil {
		return errors.New(NoRoomForFrames)
	}
	frame := Frame{Title: message.String(KeyTitle)}
	if err := message.Into(KeyText, &frame.Text); err != nil {
		return fmt.Errorf("%s: %w", TypeFrame, err)
	}
	return draw(frame)
}
