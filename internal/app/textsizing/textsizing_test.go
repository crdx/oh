package textsizing

import (
	"testing"
)

func TestOnlyBothPartsOfTheTextSizingProtocolCountAsSupport(t *testing.T) {
	for name, test := range map[string]struct {
		reply       string
		isSupported bool
	}{
		"both":          {"\x1b[4;1R\x1b[4;3R\x1b[4;5R", true},
		"leading noise": {"noise\x1b[4;1Rmore\x1b[4;3R\x1b[4;5R", true},
		"neither":       {"\x1b[4;1R\x1b[4;1R\x1b[4;1R", false},
		"width only":    {"\x1b[4;1R\x1b[4;3R\x1b[4;4R", false},
		"scale only":    {"\x1b[4;1R\x1b[4;1R\x1b[4;3R", false},
		"changed row":   {"\x1b[4;1R\x1b[5;3R\x1b[5;5R", false},
		"incomplete":    {"\x1b[4;1R\x1b[4;3R", false},
		"malformed":     {"\x1b[nopeR\x1b[4;3R\x1b[4;5R", false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := IsSupported([]string{test.reply}); got != test.isSupported {
				t.Errorf("IsSupported(%q) = %t, want %t", test.reply, got, test.isSupported)
			}
		})
	}
}

func FuzzReplies(fuzzer *testing.F) {
	for _, reply := range []string{
		"",
		"\x1b[4;1R\x1b[4;3R\x1b[4;5R",
		"\x1b[999999999999999999;1R",
		"noise\x1b[1;2R",
	} {
		fuzzer.Add(reply)
	}

	fuzzer.Fuzz(func(t *testing.T, reply string) {
		_ = IsSupported([]string{reply})
	})
}
