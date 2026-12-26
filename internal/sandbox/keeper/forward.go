package keeper

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"slices"
	"strconv"
	"time"

	"crdx.org/oh/internal/sandbox/loopback"
)

func (self *Keeper) OpenForward(ctx context.Context, host string, port uint16) error {
	if self.isClosed.Load() {
		return ErrClosed
	}

	self.forwardsMutex.Lock()
	defer self.forwardsMutex.Unlock()

	if _, isForwarded := self.forwards[port]; isForwarded {
		return fmt.Errorf("port %d is already forwarded", port)
	}

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(ctx, "tcp", net.JoinHostPort(host, formatPort(port)))
	if err != nil {
		return fmt.Errorf("could not listen on %s port %d: %w", host, port, err)
	}

	if self.forwards == nil {
		self.forwards = make(map[uint16]*bridge)
	}
	self.forwards[port] = newBridge(ctx, listener, func(ctx context.Context) (net.Conn, error) {
		return self.dialForward(ctx, port)
	})

	return nil
}

func (self *Keeper) CloseForward(port uint16) error {
	self.forwardsMutex.Lock()
	crossing, isForwarded := self.forwards[port]
	delete(self.forwards, port)
	self.forwardsMutex.Unlock()

	if !isForwarded {
		return fmt.Errorf("port %d is not forwarded", port)
	}

	return crossing.Close()
}

func (self *Keeper) closeForwards() {
	self.forwardsMutex.Lock()
	crossings := slices.Collect(maps.Values(self.forwards))
	clear(self.forwards)
	self.forwardsMutex.Unlock()

	for _, crossing := range crossings {
		_ = crossing.Close()
	}
}

func (self *Keeper) dialForward(ctx context.Context, port uint16) (net.Conn, error) {
	file, err := self.fetch(ctx, request{Kind: requestForwardDial, Port: port})
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	return net.FileConn(file)
}

const listenTimeout = 10 * time.Second

func (self *Keeper) Listen(ctx context.Context) (net.Listener, error) {
	ctx, cancel := context.WithTimeout(ctx, listenTimeout)
	defer cancel()

	file, err := self.fetch(ctx, request{Kind: requestListen})
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	return net.FileListener(file)
}

func (self *Keeper) fetch(ctx context.Context, instruction request) (*os.File, error) {
	if self.isClosed.Load() {
		return nil, ErrClosed
	}

	instruction.Token = self.nextID.Add(1)
	answers := make(chan arrival, 1)

	self.answersMutex.Lock()
	self.answers[instruction.Token] = answers
	self.answersMutex.Unlock()
	defer self.forget(instruction.Token)

	if err := self.ask(instruction, nil); err != nil {
		return nil, err
	}

	select {
	case packet, isOpen := <-answers:
		return readHandover(packet, isOpen)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func readHandover(packet arrival, isOpen bool) (*os.File, error) {
	if !isOpen {
		return nil, ErrClosed
	}
	if packet.handover == nil {
		if packet.answer.Failure != "" {
			return nil, errors.New(packet.answer.Failure)
		}
		return nil, errors.New("the keeper passed nothing")
	}

	return packet.handover, nil
}

func (self *service) listen(instruction request) {
	if err := self.raiseLoopback(); err != nil {
		self.refuse(instruction, err)
		return
	}

	var listenConfig net.ListenConfig
	listener, err := listenConfig.Listen(context.Background(), "tcp4", "127.0.0.1:0")
	if err != nil {
		self.refuse(instruction, err)
		return
	}
	defer func() { _ = listener.Close() }()

	tcp, isTCP := listener.(*net.TCPListener)
	if !isTCP {
		self.refuse(instruction, errors.New("the sandbox listener is not TCP"))
		return
	}

	self.handOver(instruction, tcp)
}

func (self *service) raiseLoopback() error {
	self.loopbackOnce.Do(func() { self.loopbackErr = loopback.MoveUp() })
	return self.loopbackErr
}

func (self *service) dialForward(instruction request) {
	if err := self.raiseLoopback(); err != nil {
		self.refuse(instruction, err)
		return
	}

	connection, err := dialLoopback(context.Background(), instruction.Port)
	if err != nil {
		self.refuse(instruction, err)
		return
	}
	defer func() { _ = connection.Close() }()

	tcp, isTCP := connection.(*net.TCPConn)
	if !isTCP {
		self.refuse(instruction, errors.New("the sandbox connection is not TCP"))
		return
	}

	self.handOver(instruction, tcp)
}

func (self *service) handOver(instruction request, socket interface{ File() (*os.File, error) }) {
	file, err := socket.File()
	if err != nil {
		self.refuse(instruction, err)
		return
	}
	defer func() { _ = file.Close() }()

	_ = self.sendFile(reply{Kind: replyHandedOver, Token: instruction.Token}, file)
}

func (self *service) refuse(instruction request, err error) {
	_ = self.send(reply{Kind: replyRefused, Token: instruction.Token, Failure: err.Error()})
}

func formatPort(port uint16) string {
	return strconv.Itoa(int(port))
}

const loopbackDialTimeout = 5 * time.Second

func dialLoopback(ctx context.Context, port uint16) (net.Conn, error) {
	writtenPort := strconv.Itoa(int(port))
	var failures []error
	for _, target := range []struct {
		network string
		host    string
	}{
		{network: "tcp4", host: "127.0.0.1"},
		{network: "tcp6", host: "::1"},
	} {
		dialer := net.Dialer{Timeout: loopbackDialTimeout}
		connection, err := dialer.DialContext(
			ctx, target.network, net.JoinHostPort(target.host, writtenPort),
		)
		if err == nil {
			return connection, nil
		}
		failures = append(failures, err)
	}
	return nil, errors.Join(failures...)
}
