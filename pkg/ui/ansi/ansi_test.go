package ansi

import "testing"

func TestMovesNameTheirDistance(t *testing.T) {
	for _, test := range []struct {
		got  string
		want string
	}{
		{MoveUp(1), "\x1b[1A"},
		{MoveUp(12), "\x1b[12A"},
		{MoveDown(3), "\x1b[3B"},
		{MoveRight(40), "\x1b[40C"},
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
