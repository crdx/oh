package tool

import (
	"bufio"
	"context"
	"io"
	"sync"

	"crdx.org/oh/pkg/tool/protocol"
)

type host struct {
	output  io.Writer
	replies chan protocol.Message
	turn    sync.Mutex
}

func (self *host) send(fields map[string]any) error {
	line, err := protocol.Encode(fields)
	if err != nil {
		return err
	}
	_, err = self.output.Write(line)
	return err
}

func (self *host) listen(ctx context.Context, reader *bufio.Reader) {
	for {
		line, err := protocol.ReadLine(reader)
		if err != nil {
			return
		}
		message, err := protocol.Decode(line)
		if err != nil || message.GetType() != protocol.TypeApproval {
			continue
		}
		select {
		case self.replies <- message:
		case <-ctx.Done():
			return
		}
	}
}

func (self *host) approve(ctx context.Context, request Approval) (map[string]string, error) {
	self.turn.Lock()
	defer self.turn.Unlock()

	if err := self.send(request.BuildMessage()); err != nil {
		return nil, err
	}
	select {
	case reply := <-self.replies:
		var values map[string]string
		err := reply.Into(protocol.KeyValues, &values)
		return values, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
