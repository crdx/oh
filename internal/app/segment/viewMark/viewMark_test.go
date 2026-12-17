package viewMark_test

import (
	"testing"

	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/segment/viewMark"
)

func render(t *testing.T, isViewCycled bool) string {
	t.Helper()

	instance, err := viewMark.New(func() bool { return isViewCycled })(nil)
	if err != nil {
		t.Fatal(err)
	}
	return instance.Render(segment.Context{})
}

func TestTheDefaultViewDrawsNothing(t *testing.T) {
	if got := render(t, false); got != "" {
		t.Errorf("got %q, want no segment", got)
	}
}

func TestAnotherViewDrawsTheMark(t *testing.T) {
	if got := render(t, true); got != "💬" {
		t.Errorf("got %q, want the mark alone", got)
	}
}

func TestNoSourceDrawsNothing(t *testing.T) {
	instance, err := viewMark.New(nil)(nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := instance.Render(segment.Context{}); got != "" {
		t.Errorf("got %q, want no segment", got)
	}
}
