package ansi

import "testing"

func TestMovesNameTheirDistance(t *testing.T) {
	for _, test := range []struct {
		got  string
		want string
	}{
		{Up(1), "\x1b[1A"},
		{Up(12), "\x1b[12A"},
		{Down(3), "\x1b[3B"},
		{Right(40), "\x1b[40C"},
	} {
		if test.got != test.want {
			t.Errorf("got %q, want %q", test.got, test.want)
		}
	}
}

func TestAFrameIsDrawnAsOneSynchronisedUpdate(t *testing.T) {
	if got := Frame("body"); got != BeginFrame+"body"+EndFrame {
		t.Errorf("got %q", got)
	}
	if got := Frame(""); got != BeginFrame+EndFrame {
		t.Errorf("an empty frame was %q", got)
	}
}
