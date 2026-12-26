package umwelt

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"

	"crdx.org/oh/internal/sim"
)

func TestGoldenOllamaContextFollowsTheLoadedModel(t *testing.T) {
	var allocation atomic.Int64
	endpoint := sim.NewResponder(&sim.Scenario{Model: "fake"}, func(sim.Request) sim.Turn {
		allocation.Store(32_768)
		return sim.Turn{Say: "Ready."}
	})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if strings.HasSuffix(request.URL.Path, "/api/ps") {
			_, _ = fmt.Fprintf(writer, `{"models":[{"name":"fake:latest","context_length":%d}]}`, allocation.Load())
			return
		}
		endpoint.ServeHTTP(writer, request)
	}))
	t.Cleanup(server.Close)
	rig := newInteractiveRigAt(t, endpoint.ListAddresses(server.URL)[sim.Completions])
	meter := regexp.MustCompile(`[0-9?]+% [0-9.K]+/[0-9.KM?]+`)
	readMeter := func(session *interactiveSession, suffix string) string {
		t.Helper()
		session.waitForShown(suffix)
		return meter.FindString(strings.Join(session.screen(), "\n"))
	}
	conversation := rig.start("--yolo", "-m", "ollama/fake")
	cold := readMeter(conversation, "0/?")
	conversation.typeText("hello" + pressEnter)
	conversation.waitForShown("Ready.")
	loaded := readMeter(conversation, "4.1K/33K")
	conversation.quit()

	allocation.Store(262_144)
	resumed := rig.start("-r", rig.storedSessions()[0].Name)
	reloaded := readMeter(resumed, "4.1K/262K")
	resumed.quit()
	compareWithGolden(t, "ollama-context", ".screen", map[string]func() string{
		"1 before load":                      func() string { return cold },
		"2 after reply":                      func() string { return loaded },
		"3 resumed with a larger allocation": func() string { return reloaded },
	})
}
