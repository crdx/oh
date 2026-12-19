package harness

import (
	"bytes"
	"path/filepath"
	"testing"
	"time"

	"crdx.org/oh/internal/req"
)

func TestRequestTimeoutsAreReadFromTheToggles(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	writeLiveConfig(t, path, "[experimental]\nresponse_timeout = \"1m\"\nstream_idle_timeout = \"2m\"\n")
	self := testConversation(t, &bytes.Buffer{})
	prepareLiveConfig(t, self, path)
	if got := streamTimeoutsFrom(self.experimental); got != (req.StreamTimeouts{Response: time.Minute, Idle: 2 * time.Minute}) {
		t.Fatalf("configured timeouts are %+v", got)
	}
	writeLiveConfig(t, path, "")
	prepareLiveConfig(t, self, path)
	if got := streamTimeoutsFrom(self.experimental); got != (req.StreamTimeouts{Response: 10 * time.Minute, Idle: 10 * time.Minute}) {
		t.Errorf("default timeouts are %+v", got)
	}
}
