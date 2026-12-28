package approval

import (
	"slices"
	"testing"
)

func TestOnlyAddressesAtTheDestinationAreFound(t *testing.T) {
	for name, test := range map[string]struct {
		command string
		host    string
		port    string
		want    []string
	}{
		"in the order they are written, once each": {
			command: "curl https://example.com/two https://example.com/one https://example.com/two",
			want:    []string{"https://example.com/two", "https://example.com/one"},
		},
		"inside quotes and scripts": {
			command: "python3 - <<'EOF'\nget('https://example.com/a?b=c')\nEOF",
			want:    []string{"https://example.com/a?b=c"},
		},
		"not another host":              {command: "curl https://example.net https://example.com.evil.test"},
		"not a host posing as this one": {command: "curl https://example.com@evil.test/"},
		"with a name":                   {command: "curl https://me@example.com/", want: []string{"https://me@example.com/"}},
		"in any case":                   {command: "curl HTTPS://Example.COM/", want: []string{"HTTPS://Example.COM/"}},
		"not another port":              {command: "curl http://example.com https://example.com:8443"},
		"at a written port":             {command: "curl http://example.com:443/", want: []string{"http://example.com:443/"}},
		"at the port of plain http":     {command: "curl http://example.com https://example.com", port: "80", want: []string{"http://example.com"}},
		"at a numeric address":          {command: "curl http://[::1]:8080/", host: "::1", port: "8080", want: []string{"http://[::1]:8080/"}},
		"of an unknown scheme":          {command: "git clone gopher://example.com/"},
		"none that cannot be parsed":    {command: "curl https://example.com/%zz"},
	} {
		t.Run(name, func(t *testing.T) {
			host, port := test.host, test.port
			if host == "" {
				host = "example.com"
			}
			if port == "" {
				port = "443"
			}
			if got := findAddresses(test.command, host, port); !slices.Equal(got, test.want) {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
