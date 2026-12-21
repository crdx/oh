package fetch

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestARefusalNamesTheAddressAndWhatItIs(t *testing.T) {
	err := refuseReservedAddress("tcp", "169.254.169.254:80", nil)
	if err == nil {
		t.Fatal("expected the metadata address to be refused")
	}
	for _, want := range []string{"169.254.169.254", "link-local"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("expected the refusal to mention %q, got %v", want, err)
		}
	}

	if err := refuseReservedAddress("tcp", "93.184.216.34:443", nil); err != nil {
		t.Errorf("expected a public address to be allowed, got %v", err)
	}
}

func TestFetchWillNotReachALoopbackService(t *testing.T) {
	service := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		_, _ = writer.Write([]byte("<html><body>an internal secret</body></html>"))
	}))
	defer service.Close()

	output, err := fetchPage(t.Context(), defaultClient(), service.URL)
	if err == nil {
		t.Fatalf("expected the fetch to be refused, got %q", output.rawHTML)
	}
	if !strings.Contains(err.Error(), "reaches only the public internet") {
		t.Errorf("expected the refusal to say why, got %v", err)
	}
	if strings.Contains(string(output.rawHTML), "an internal secret") {
		t.Errorf("the loopback service was read: %q", output.rawHTML)
	}
}

func TestEveryConnectionIsJudgedRatherThanTheFirstRequest(t *testing.T) {
	transport := publicTransport()
	if transport.DialContext == nil {
		t.Fatal("the transport dials without the guard")
	}
	if transport.Proxy != nil {
		t.Fatal("the transport can bypass the guard through a proxy")
	}
}
