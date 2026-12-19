package jsonl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

type Host struct {
	Form       func(ctx context.Context, form Form) (map[string]string, error)
	IsApproved bool
	Pause      func(isPaused bool)
}

type Outcome struct {
	IsFinished bool
	Text       string
	Failure    string
	Refusal    error
	Violation  error
}

type Conversation struct {
	host     Host
	input    io.Writer
	sendLock sync.Mutex
}

func (self Host) Begin(input io.Writer, arguments map[string]any) (*Conversation, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	conversation := &Conversation{host: self, input: input}
	return conversation, conversation.send(map[string]any{KeyType: TypeStart, KeyArguments: arguments})
}

func (self *Conversation) Follow(ctx context.Context, output io.Reader) Outcome {
	var outcome Outcome
	reader := bufio.NewReaderSize(output, 64<<10)
	for {
		line, err := readLine(reader)
		if err != nil {
			if !errors.Is(err, io.EOF) && !errors.Is(err, os.ErrClosed) && !errors.Is(err, io.ErrClosedPipe) {
				outcome.Violation = err
			}
			return outcome
		}
		message, err := Decode(line)
		if err != nil {
			outcome.Violation = fmt.Errorf(NotAMessage, line)
			return outcome
		}
		switch {
		case message.Type() == TypeFinish:
			if !outcome.IsFinished {
				outcome.IsFinished = true
				outcome.Text = message.String(KeyText)
				outcome.Failure = message.String(KeyError)
			}
		case message.Type() == TypeForm && message.ID() != "":
			values, err := self.form(ctx, message)
			if err != nil {
				outcome.Refusal = err
				return outcome
			}
			_ = self.send(map[string]any{KeyType: TypeReply, KeyID: message.ID(), KeyValues: values})
		case message.ID() != "":
			_ = self.send(map[string]any{KeyType: TypeReply, KeyID: message.ID(), KeyError: fmt.Sprintf(Unsupported, message.Type())})
		}
	}
}

func (self *Conversation) form(ctx context.Context, message Message) (map[string]string, error) {
	form := Form{Title: message.String(KeyTitle)}
	if message.Has(KeyFields) {
		if err := message.Into(KeyFields, &form.Fields); err != nil {
			return nil, err
		}
	}
	if self.host.IsApproved {
		return form.Values(), nil
	}
	if self.host.Form == nil {
		return nil, errors.New(NobodyToAsk)
	}
	if self.host.Pause != nil {
		self.host.Pause(true)
		defer self.host.Pause(false)
	}
	return self.host.Form(ctx, form)
}

func (self *Conversation) send(fields map[string]any) error {
	line, err := Encode(fields)
	if err != nil {
		return err
	}
	self.sendLock.Lock()
	defer self.sendLock.Unlock()
	_, err = self.input.Write(line)
	return err
}
