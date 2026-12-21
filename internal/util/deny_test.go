package util

import "testing"

func TestADenyEntryMustBeAnAbsolutePath(t *testing.T) {
	if err := ValidateDenyEntry("/home/example/auth.json"); err != nil {
		t.Errorf("an absolute path was refused: %v", err)
	}
	for _, entry := range []string{"", "auth.json", "*.env", "relative/auth.json"} {
		if err := ValidateDenyEntry(entry); err == nil {
			t.Errorf("%q was accepted", entry)
		}
	}
}
