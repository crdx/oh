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

func SendHello(input io.Writer, arguments map[string]any) error {
	if arguments == nil {
		arguments = map[string]any{}
	}
	line, err := Encode(map[string]any{KeyType: TypeHello, KeyArguments: arguments})
	if err != nil {
		return err
	}
	_, err = input.Write(line)
	return err
}

func Follow(output io.Reader) Outcome {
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
		if message.Type() == TypeGoodbye && !outcome.IsFinished {
			outcome.IsFinished = true
			outcome.Text = message.String(KeyText)
			outcome.Failure = message.String(KeyError)
		}
	}
}
