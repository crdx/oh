package tooltest

import (
	"context"
	"io"
	"sync"

	"crdx.org/oh/pkg/tool/protocol"
	"crdx.org/oh/tool"
)

type Result struct {
	protocol.Outcome

	Failure error
}

func Run[A any](ctx context.Context, handler tool.Handler[A], arguments map[string]any) Result {
	return RunWith(ctx, handler, arguments, protocol.Host{})
}

func RunWith[A any](
	ctx context.Context,
	handler tool.Handler[A],
	arguments map[string]any,
	host protocol.Host,
) Result {
	toTool, fromHost := io.Pipe()
	toHost, fromTool := io.Pipe()

	var result Result
	var group sync.WaitGroup
	group.Go(func() {
		defer func() { _ = fromHost.Close() }()
		_ = protocol.SendHello(fromHost, protocol.Hello{Arguments: arguments})
		result.Outcome = protocol.Follow(toHost, fromHost, host)
		if result.Violation != nil || result.Refusal != nil {
			_ = fromHost.Close()
			_, _ = io.Copy(io.Discard, toHost)
		}
	})

	result.Failure = tool.Serve(ctx, toTool, fromTool, handler)
	_ = fromTool.Close()
	group.Wait()
	return result
}
