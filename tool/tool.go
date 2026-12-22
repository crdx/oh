package tool

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	"crdx.org/oh/pkg/tool/protocol"
)

type Handler[A any] func(ctx context.Context, call Call[A]) (string, error)

type Call[A any] struct {
	Args A
}

func Run[A any](handler Handler[A]) {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, os.Interrupt)
	err := Serve(ctx, os.Stdin, os.Stdout, handler)
	stop()
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func Serve[A any](ctx context.Context, input io.Reader, output io.Writer, handler Handler[A]) error {
	reader := bufio.NewReaderSize(input, 64<<10)
	line, err := protocol.ReadLine(reader)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return errors.New(nothingSent)
		}
		return err
	}
	hello, err := protocol.Decode(line)
	if err != nil {
		return fmt.Errorf(protocol.Unreadable, protocol.Excerpt(line))
	}
	if hello.Type() != protocol.TypeHello {
		return fmt.Errorf(notAHello, hello.Type())
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, reader)
		cancel()
	}()

	var call Call[A]
	text, err := "", hello.Into(protocol.KeyArguments, &call.Args)
	if err == nil {
		text, err = handler(ctx, call)
	}
	fields := map[string]any{protocol.KeyType: protocol.TypeGoodbye, protocol.KeyText: text}
	if err != nil {
		fields[protocol.KeyError] = err.Error()
	}
	finish, err := protocol.Encode(fields)
	if err != nil {
		return err
	}
	_, err = output.Write(finish)
	return err
}
