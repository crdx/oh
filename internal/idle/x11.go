package idle

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	exchangeLimit        = time.Second
	cookieName           = "MIT-MAGIC-COOKIE-1"
	screenSaverExtension = "MIT-SCREEN-SAVER"
	queryExtensionCode   = 98
	queryInfoCode        = 1
	replyCode            = 1
	familyLocal          = 256
	familyWild           = 65535
	tcpPortBase          = 6000
	setupFixedLength     = 32
	pixmapFormatLength   = 8
	replyLength          = 32
)

var errRefused = errors.New("the X server refused the connection")

type X11 struct {
	mutex     sync.Mutex
	display   string
	authority string
	server    *server
}

type server struct {
	connection net.Conn
	root       uint32
	opcode     byte
}

func NewX11() *X11 {
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return &X11{}
	}

	return newX11(os.Getenv("DISPLAY"), authorityPath())
}

func newX11(display string, authority string) *X11 {
	return &X11{display: display, authority: authority}
}

func authorityPath() string {
	if path := os.Getenv("XAUTHORITY"); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".Xauthority")
}

func (self *X11) IdleTime() (time.Duration, bool) {
	if self.display == "" {
		return 0, false
	}

	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.server == nil {
		server, err := dial(self.display, self.authority)
		if err != nil {
			return 0, false
		}
		self.server = server
	}

	idleTime, err := self.server.idleTime()
	if err != nil {
		_ = self.server.connection.Close()
		self.server = nil
		return 0, false
	}

	return idleTime, true
}

func (self *X11) Close() {
	self.mutex.Lock()
	defer self.mutex.Unlock()

	if self.server != nil {
		_ = self.server.connection.Close()
		self.server = nil
	}
}

type display struct {
	network string
	address string
	host    string
	number  string
}

func parseDisplay(name string) (display, error) {
	host, screen, hasColon := strings.CutLast(name, ":")
	if !hasColon {
		return display{}, fmt.Errorf("display %q has no number", name)
	}
	number, _, _ := strings.Cut(screen, ".")
	value, err := strconv.Atoi(number)
	if err != nil || value < 0 {
		return display{}, fmt.Errorf("display %q has no number", name)
	}

	if host == "" || host == "unix" {
		return display{network: "unix", address: "/tmp/.X11-unix/X" + number, number: number}, nil
	}
	if strings.HasPrefix(host, "/") {
		return display{network: "unix", address: host, number: number}, nil
	}

	return display{
		network: "tcp",
		address: net.JoinHostPort(host, strconv.Itoa(tcpPortBase+value)),
		host:    host,
		number:  number,
	}, nil
}

func dial(name string, authority string) (*server, error) {
	target, err := parseDisplay(name)
	if err != nil {
		return nil, err
	}

	dialer := net.Dialer{Timeout: exchangeLimit}
	connection, err := dialer.DialContext(context.Background(), target.network, target.address)
	if err != nil {
		return nil, err
	}

	result, err := handshake(connection, target, authority)
	if err != nil {
		_ = connection.Close()
		return nil, err
	}

	return result, nil
}

func handshake(connection net.Conn, target display, authority string) (*server, error) {
	if err := connection.SetDeadline(time.Now().Add(exchangeLimit)); err != nil {
		return nil, err
	}

	cookie := readCookie(authority, target)
	var authName []byte
	if cookie != nil {
		authName = []byte(cookieName)
	}

	request := []byte{'l', 0}
	request = binary.LittleEndian.AppendUint16(request, 11)
	request = binary.LittleEndian.AppendUint16(request, 0)
	request = appendLength(request, len(authName))
	request = appendLength(request, len(cookie))
	request = append(request, 0, 0)
	request = appendPadded(request, authName)
	request = appendPadded(request, cookie)
	if _, err := connection.Write(request); err != nil {
		return nil, err
	}

	header := make([]byte, 8)
	if _, err := io.ReadFull(connection, header); err != nil {
		return nil, err
	}
	setup := make([]byte, int(binary.LittleEndian.Uint16(header[6:8]))*4)
	if _, err := io.ReadFull(connection, setup); err != nil {
		return nil, err
	}
	if header[0] != 1 {
		return nil, errRefused
	}

	root, err := rootWindow(setup)
	if err != nil {
		return nil, err
	}

	result := &server{connection: connection, root: root}
	if result.opcode, err = result.extensionOpcode(screenSaverExtension); err != nil {
		return nil, err
	}

	return result, nil
}

func rootWindow(setup []byte) (uint32, error) {
	if len(setup) < setupFixedLength {
		return 0, errors.New("the X server sent a short setup")
	}
	vendorLength := int(binary.LittleEndian.Uint16(setup[16:18]))
	formatCount := int(setup[21])
	offset := setupFixedLength + padded(vendorLength) + formatCount*pixmapFormatLength
	if len(setup) < offset+4 {
		return 0, errors.New("the X server sent no screen")
	}

	return binary.LittleEndian.Uint32(setup[offset : offset+4]), nil
}

func (self *server) extensionOpcode(name string) (byte, error) {
	request := []byte{queryExtensionCode, 0}
	request = appendLength(request, 2+padded(len(name))/4)
	request = appendLength(request, len(name))
	request = append(request, 0, 0)
	request = appendPadded(request, []byte(name))

	reply, err := self.exchange(request)
	if err != nil {
		return 0, err
	}
	if reply[8] == 0 {
		return 0, fmt.Errorf("the X server lacks the %s extension", name)
	}

	return reply[9], nil
}

func (self *server) idleTime() (time.Duration, error) {
	request := []byte{self.opcode, queryInfoCode}
	request = binary.LittleEndian.AppendUint16(request, 2)
	request = binary.LittleEndian.AppendUint32(request, self.root)

	reply, err := self.exchange(request)
	if err != nil {
		return 0, err
	}

	return time.Duration(binary.LittleEndian.Uint32(reply[16:20])) * time.Millisecond, nil
}

func (self *server) exchange(request []byte) ([]byte, error) {
	if err := self.connection.SetDeadline(time.Now().Add(exchangeLimit)); err != nil {
		return nil, err
	}
	if _, err := self.connection.Write(request); err != nil {
		return nil, err
	}

	for {
		reply := make([]byte, replyLength)
		if _, err := io.ReadFull(self.connection, reply); err != nil {
			return nil, err
		}

		switch reply[0] {
		case 0:
			return nil, fmt.Errorf("the X server sent error %d", reply[1])
		case replyCode:
			extra := int(binary.LittleEndian.Uint32(reply[4:8])) * 4
			if _, err := io.CopyN(io.Discard, self.connection, int64(extra)); err != nil {
				return nil, err
			}
			return reply, nil
		}
	}
}

func readCookie(authority string, target display) []byte {
	if authority == "" {
		return nil
	}
	data, err := os.ReadFile(authority) //nolint:gosec // the X authority file is the one the session names
	if err != nil {
		return nil
	}
	hostname, _ := os.Hostname()

	reader := bytes.NewReader(data)
	for {
		var family uint16
		if binary.Read(reader, binary.BigEndian, &family) != nil {
			return nil
		}
		address, addressErr := readField(reader)
		number, numberErr := readField(reader)
		name, nameErr := readField(reader)
		cookie, cookieErr := readField(reader)
		if err := errors.Join(addressErr, numberErr, nameErr, cookieErr); err != nil {
			return nil
		}
		if string(name) != cookieName || len(number) > 0 && string(number) != target.number {
			continue
		}
		isLocal := family == familyLocal && string(address) == hostname
		if family == familyWild || isLocal || target.network == "tcp" {
			return cookie
		}
	}
}

func readField(reader *bytes.Reader) ([]byte, error) {
	var length uint16
	if err := binary.Read(reader, binary.BigEndian, &length); err != nil {
		return nil, err
	}
	field := make([]byte, length)
	if _, err := io.ReadFull(reader, field); err != nil {
		return nil, err
	}
	return field, nil
}

func padded(length int) int {
	return (length + 3) &^ 3
}

func appendLength(buffer []byte, length int) []byte {
	return binary.LittleEndian.AppendUint16(buffer, uint16(min(max(length, 0), math.MaxUint16)))
}

func appendPadded(buffer []byte, field []byte) []byte {
	buffer = append(buffer, field...)
	return append(buffer, make([]byte, padded(len(field))-len(field))...)
}
