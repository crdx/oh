package jsonl

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
)

type Handler func(ctx context.Context, call *Call) (string, error)

type Call struct {
	Message Message
	link    *link
}

func Main(handler Handler) {
	if err := serveUntilSignalled(handler); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func serveUntilSignalled(handler Handler) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	defer stop()
	return Serve(ctx, os.Stdin, os.Stdout, handler)
}

func Serve(ctx context.Context, input io.Reader, output io.Writer, handler Handler) error {
	reader := bufio.NewReaderSize(input, 64<<10)
	line, err := readLine(reader)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New(NoStart)
		}
		return err
	}
	first, err := Decode(line)
	if err != nil {
		return fmt.Errorf(Unreadable, line)
	}
	if first.Type() != TypeStart {
		return fmt.Errorf(NotAStart, first.Type())
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	link := &link{output: output, requests: map[string]chan Message{}}
	go link.listen(reader, cancel)

	text, err := handler(ctx, &Call{Message: first, link: link})
	fields := map[string]any{KeyType: TypeFinish, KeyText: text}
	if err != nil {
		fields[KeyError] = err.Error()
	}
	return link.send(fields)
}

func (self *Call) Arguments(target any) error {
	return self.Message.Into(KeyArguments, target)
}

func (self *Call) Form(ctx context.Context, form Form) (map[string]string, error) {
	reply, err := self.Request(ctx, TypeForm, map[string]any{KeyTitle: form.Title, KeyFields: form.Fields})
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	if reply.Has(KeyValues) {
		if err := reply.Into(KeyValues, &values); err != nil {
			return nil, err
		}
	}
	return values, nil
}

func (self *Call) Ask(ctx context.Context, question string, detail string) error {
	_, err := self.Form(ctx, Form{Title: question, Fields: []Field{{Kind: FieldText, Value: detail}}})
	return err
}

func (self *Call) Request(ctx context.Context, kind string, fields map[string]any) (Message, error) {
	id, replies := self.link.open()
	defer self.link.close(id)

	message := make(map[string]any, len(fields)+2)
	maps.Copy(message, fields)
	message[KeyType] = kind
	message[KeyID] = id
	if err := self.link.send(message); err != nil {
		return nil, err
	}

	select {
	case reply, isOpen := <-replies:
		if !isOpen {
			return nil, errors.New(Unanswered)
		}
		if failure := reply.String(KeyError); failure != "" {
			return reply, errors.New(failure)
		}
		return reply, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

type link struct {
	sendLock    sync.Mutex
	output      io.Writer
	requestLock sync.Mutex
	requests    map[string]chan Message
	next        int
	isOver      bool
}

func (self *link) send(fields map[string]any) error {
	line, err := Encode(fields)
	if err != nil {
		return err
	}
	self.sendLock.Lock()
	defer self.sendLock.Unlock()
	_, err = self.output.Write(line)
	return err
}

func (self *link) open() (string, chan Message) {
	self.requestLock.Lock()
	defer self.requestLock.Unlock()
	self.next++
	id := strconv.Itoa(self.next)
	replies := make(chan Message, 1)
	if self.isOver {
		close(replies)
		return id, replies
	}
	self.requests[id] = replies
	return id, replies
}

func (self *link) close(id string) {
	self.requestLock.Lock()
	defer self.requestLock.Unlock()
	delete(self.requests, id)
}

func (self *link) listen(reader *bufio.Reader, cancel context.CancelFunc) {
	defer self.end()
	defer cancel()
	for {
		line, err := readLine(reader)
		if err != nil {
			return
		}
		if message, err := Decode(line); err == nil && message.Type() == TypeReply {
			self.deliver(message)
		}
	}
}

func (self *link) deliver(reply Message) {
	self.requestLock.Lock()
	defer self.requestLock.Unlock()
	if replies, isWaiting := self.requests[reply.ID()]; isWaiting {
		replies <- reply
		delete(self.requests, reply.ID())
	}
}

func (self *link) end() {
	self.requestLock.Lock()
	defer self.requestLock.Unlock()
	self.isOver = true
	for id, replies := range self.requests {
		close(replies)
		delete(self.requests, id)
	}
}
