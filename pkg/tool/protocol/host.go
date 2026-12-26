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
	Refusal    error
	Violation  error
}

type Host struct {
	Draw    func(picture Picture) error
	Approve func(request Approval) (map[string]string, error)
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

type Picture struct {
	Title    string
	Frames   []string
	Interval int
}

func Follow(output io.Reader, input io.Writer, host Host) Outcome {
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
		switch message.GetType() {
		case TypeGoodbye:
			if !outcome.IsFinished {
				outcome.IsFinished = true
				outcome.Text = message.GetString(KeyText)
				outcome.Failure = message.GetString(KeyError)
			}
		case TypeFrame, TypeAnimation:
			if outcome.Violation = drawPicture(message, host.Draw); outcome.Violation != nil {
				return outcome
			}
		case TypeApproval:
			request, err := readApproval(message)
			if err != nil {
				outcome.Violation = fmt.Errorf("%s: %w", TypeApproval, err)
				return outcome
			}
			if outcome.Refusal = answerApproval(input, request, host.Approve); outcome.Refusal != nil {
				return outcome
			}
		}
	}
}

func drawPicture(message Message, draw func(picture Picture) error) error {
	if draw == nil {
		return errors.New(NoRoomForFrames)
	}
	readPicture := readStill
	if message.GetType() == TypeAnimation {
		readPicture = readAnimation
	}
	picture, err := readPicture(message)
	if err != nil {
		return fmt.Errorf("%s: %w", message.GetType(), err)
	}
	picture.Title = message.GetString(KeyTitle)
	return draw(picture)
}

func readStill(message Message) (Picture, error) {
	var text string
	err := message.Into(KeyText, &text)
	return Picture{Frames: []string{text}}, err
}

func readAnimation(message Message) (Picture, error) {
	var picture Picture
	if err := message.Into(KeyFrames, &picture.Frames); err != nil {
		return picture, err
	}
	err := message.Into(KeyInterval, &picture.Interval)
	return picture, err
}
