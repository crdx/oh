package textwriter

import "testing"

func TestWhitespaceBetweenFragmentsCollapsesToOneSpace(t *testing.T) {
	var self Writer
	self.WriteText("  one   two ")
	self.WriteText("   three")

	if got := self.String(); got != "one two three" {
		t.Errorf("got %q", got)
	}
}

func TestAHeldSpaceIsDroppedWhenNothingFollowsIt(t *testing.T) {
	var self Writer
	self.WriteText("one")
	self.WriteText("   ")
	self.WriteNewlines(1)

	if got := self.String(); got != "one\n" {
		t.Errorf("got %q", got)
	}
}

func TestRawMarkupJoinsWhatCameBeforeIt(t *testing.T) {
	var self Writer
	self.WriteText("one ")
	self.WriteRaw("**")
	self.WriteText("two")
	self.WriteRaw("**")

	if got := self.String(); got != "one **two**" {
		t.Errorf("got %q", got)
	}
}

func TestNewlinesCountTheOnesAlreadyWritten(t *testing.T) {
	var self Writer
	self.WriteText("one")
	self.WriteNewlines(2)
	self.WriteNewlines(2)
	self.WriteText("two")

	if got := self.String(); got != "one\n\ntwo" {
		t.Errorf("got %q", got)
	}
}

func TestNothingIsWrittenBeforeTheFirstFragment(t *testing.T) {
	var self Writer
	self.WriteText("   ")
	self.WriteText(" one")
	self.WriteRaw("")

	if got := self.String(); got != "one" {
		t.Errorf("got %q", got)
	}
}
