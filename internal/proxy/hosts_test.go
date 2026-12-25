package proxy

import (
	"strings"
	"testing"
)

func TestHostsAllowWhatTheyName(t *testing.T) {
	hosts := Hosts{"github.com", "*.golang.org", "localhost:5432", "[::1]:8080", "Example.COM"}

	for destination, want := range map[string]bool{
		"github.com:443":       true,
		"api.github.com:443":   false,
		"proxy.golang.org:443": true,
		"golang.org:443":       false,
		"localhost:5432":       true,
		"localhost:22":         false,
		"::1:8080":             true,
		"example.com:80":       true,
	} {
		index := strings.LastIndex(destination, ":")
		if got := hosts.Allow(destination[:index], destination[index+1:]); got != want {
			t.Errorf("%s allowed %t, want %t", destination, got, want)
		}
	}
}

func TestHostsRefuseWhatNamesNoHost(t *testing.T) {
	if err := (Hosts{"github.com", "*.golang.org", "localhost:5432", "::1"}).Validate(); err != nil {
		t.Errorf("got %v, want every host accepted", err)
	}
	for _, entry := range []string{"", "*.", "*", "git*hub.com", "example.com/path", "example.com:0", "example.com:http", "example.com:70000"} {
		if err := (Hosts{entry}).Validate(); err == nil {
			t.Errorf("%q was accepted", entry)
		}
	}
}
