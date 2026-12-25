package proxy

import (
	"errors"
	"fmt"
	"net"
	"slices"
	"strconv"
	"strings"
)

type Hosts []string

func (self Hosts) Validate() error {
	for _, entry := range self {
		if _, _, err := parseHost(entry); err != nil {
			return fmt.Errorf("%q %w", entry, err)
		}
	}
	return nil
}

func (self Hosts) Allow(host string, port string) bool {
	return slices.ContainsFunc(self, func(entry string) bool {
		name, entryPort, err := parseHost(entry)
		return err == nil && (entryPort == "" || entryPort == port) && matches(name, host)
	})
}

func matches(name string, host string) bool {
	if suffix, isWildcard := strings.CutPrefix(name, "*."); isWildcard {
		return strings.HasSuffix(host, "."+suffix)
	}
	return name == host
}

var errNotHost = errors.New("must name a host, such as example.com, *.example.com or host.oh.internal:8080")

func parseHost(entry string) (string, string, error) {
	name, port := entry, ""
	if splitName, splitPort, err := net.SplitHostPort(entry); err == nil {
		name, port = splitName, splitPort
	}
	name = strings.ToLower(strings.Trim(name, "[]"))

	if bare := strings.TrimPrefix(name, "*."); bare == "" || strings.ContainsAny(bare, "*/ ") {
		return "", "", errNotHost
	}
	if port != "" {
		if number, err := strconv.ParseUint(port, 10, 16); err != nil || number == 0 {
			return "", "", fmt.Errorf("has port %q, which must be from 1 to 65535", port)
		}
	}
	return name, port, nil
}
