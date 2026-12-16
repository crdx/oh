package idle

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

const (
	fakeRoot       = 0x1234
	fakeOpcode     = 140
	fakeIdleMillis = 42_000
	fakeEventCode  = 22
)

var fakeCookie = []byte("0123456789abcdef")

type fakeServer struct {
	t       *testing.T
	display string
	cookies chan []byte
}

func startFakeServer(t *testing.T) *fakeServer {
	t.Helper()

	socket := filepath.Join(t.TempDir(), "X0")
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "unix", socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })

	server := &fakeServer{t: t, display: socket + ":0", cookies: make(chan []byte, 8)}
	go func() {
		for {
			connection, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(connection)
		}
	}()

	return server
}

func (self *fakeServer) serve(connection net.Conn) {
	defer func() { _ = connection.Close() }()

	header := make([]byte, 12)
	if _, err := io.ReadFull(connection, header); err != nil {
		return
	}
	name := make([]byte, padded(int(binary.LittleEndian.Uint16(header[6:8]))))
	cookie := make([]byte, padded(int(binary.LittleEndian.Uint16(header[8:10]))))
	if _, err := io.ReadFull(connection, name); err != nil {
		return
	}
	if _, err := io.ReadFull(connection, cookie); err != nil {
		return
	}
	cookie = cookie[:binary.LittleEndian.Uint16(header[8:10])]
	self.cookies <- cookie
	if !bytes.Equal(cookie, fakeCookie) {
		_, _ = connection.Write(make([]byte, 8))
		return
	}

	setup := slices.Concat(
		make([]byte, setupFixedLength),
		[]byte("fake"),
		make([]byte, pixmapFormatLength),
		binary.LittleEndian.AppendUint32(nil, fakeRoot),
		make([]byte, 36),
	)
	binary.LittleEndian.PutUint16(setup[16:18], 4)
	setup[21] = 1
	reply := []byte{1, 0, 11, 0, 0, 0}
	reply = binary.LittleEndian.AppendUint16(reply, uint16(min(len(setup)/4, math.MaxUint16)))
	if _, err := connection.Write(append(reply, setup...)); err != nil {
		return
	}

	for {
		request := make([]byte, 4)
		if _, err := io.ReadFull(connection, request); err != nil {
			return
		}
		body := make([]byte, int(binary.LittleEndian.Uint16(request[2:4]))*4-4)
		if _, err := io.ReadFull(connection, body); err != nil {
			return
		}

		switch request[0] {
		case queryExtensionCode:
			nameLength := binary.LittleEndian.Uint16(body[0:2])
			answer := make([]byte, replyLength)
			answer[0] = replyCode
			if string(body[4:4+nameLength]) == screenSaverExtension {
				answer[8] = 1
				answer[9] = fakeOpcode
			}
			_, _ = connection.Write(answer)
		case fakeOpcode:
			if request[1] != queryInfoCode || binary.LittleEndian.Uint32(body[0:4]) != fakeRoot {
				self.t.Errorf("got request %v %v, want a query of the root window", request, body)
				return
			}
			event := make([]byte, replyLength)
			event[0] = fakeEventCode
			answer := make([]byte, replyLength)
			answer[0] = replyCode
			binary.LittleEndian.PutUint32(answer[4:8], 1)
			binary.LittleEndian.PutUint32(answer[16:20], fakeIdleMillis)
			_, _ = connection.Write(slices.Concat(event, answer, make([]byte, 4)))
		}
	}
}

func writeAuthority(t *testing.T, number string, cookie []byte) string {
	t.Helper()

	var entry []byte
	entry = binary.BigEndian.AppendUint16(entry, familyLocal)
	for _, field := range [][]byte{[]byte("elsewhere"), []byte(number), []byte(cookieName), []byte("wrong cookie")} {
		entry = binary.BigEndian.AppendUint16(entry, uint16(min(len(field), math.MaxUint16)))
		entry = append(entry, field...)
	}
	entry = binary.BigEndian.AppendUint16(entry, familyWild)
	for _, field := range [][]byte{nil, []byte(number), []byte(cookieName), cookie} {
		entry = binary.BigEndian.AppendUint16(entry, uint16(min(len(field), math.MaxUint16)))
		entry = append(entry, field...)
	}

	path := filepath.Join(t.TempDir(), "Xauthority")
	if err := os.WriteFile(path, entry, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheIdleTimeComesFromTheScreenSaverExtension(t *testing.T) {
	server := startFakeServer(t)
	source := newX11(server.display, writeAuthority(t, "0", fakeCookie))
	t.Cleanup(source.Close)

	for range 2 {
		idleTime, isKnown := source.IdleTime()
		if !isKnown || idleTime != fakeIdleMillis*time.Millisecond {
			t.Fatalf("got %s (%t), want %s", idleTime, isKnown, fakeIdleMillis*time.Millisecond)
		}
	}
	if got := <-server.cookies; !bytes.Equal(got, fakeCookie) {
		t.Errorf("sent cookie %q, want %q", got, fakeCookie)
	}
	select {
	case <-server.cookies:
		t.Error("a second query opened a second connection")
	default:
	}
}

func TestARefusedConnectionLeavesTheIdleTimeUnknown(t *testing.T) {
	server := startFakeServer(t)
	source := newX11(server.display, writeAuthority(t, "1", fakeCookie))
	t.Cleanup(source.Close)

	if idleTime, isKnown := source.IdleTime(); isKnown {
		t.Errorf("got %s from a refused connection, want it unknown", idleTime)
	}
	if got := <-server.cookies; len(got) != 0 {
		t.Errorf("sent cookie %q for another display, want none", got)
	}
}

func TestNoDisplayLeavesTheIdleTimeUnknown(t *testing.T) {
	for _, name := range []string{"", filepath.Join(t.TempDir(), "absent") + ":0", "nonsense"} {
		if idleTime, isKnown := newX11(name, "").IdleTime(); isKnown {
			t.Errorf("display %q gave %s, want the idle time unknown", name, idleTime)
		}
	}
}

func TestADisplayNamesItsSocket(t *testing.T) {
	for name, want := range map[string]display{
		":0":             {network: "unix", address: "/tmp/.X11-unix/X0", number: "0"},
		":1.0":           {network: "unix", address: "/tmp/.X11-unix/X1", number: "1"},
		"unix:2":         {network: "unix", address: "/tmp/.X11-unix/X2", number: "2"},
		"/run/socket:0":  {network: "unix", address: "/run/socket", number: "0"},
		"localhost:10.0": {network: "tcp", address: "localhost:6010", host: "localhost", number: "10"},
	} {
		got, err := parseDisplay(name)
		if err != nil || got != want {
			t.Errorf("display %q gave %+v (%v), want %+v", name, got, err, want)
		}
	}
	for _, name := range []string{"nonsense", ":", ":x", ":-1"} {
		if _, err := parseDisplay(name); err == nil {
			t.Errorf("display %q parsed, want an error", name)
		}
	}
}
