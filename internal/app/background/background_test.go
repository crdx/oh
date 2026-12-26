package background

import (
	"testing"

	"crdx.org/oh/pkg/ui/style"
)

const deviceReply = "\x1b[?62;4c"

func TestABackgroundReplyIsReadAtEveryPrecisionATerminalAnswersIn(t *testing.T) {
	for reply, want := range map[string]style.Background{
		"\x1b]11;rgb:2424/2424/2424\x1b\\":     style.DarkBackground,
		"\x1b]11;rgb:ffff/ffff/ffff\x1b\\":     style.LightBackground,
		"\x1b]11;rgb:fd/f6/e3\x07":             style.LightBackground,
		"\x1b]11;rgb:0/2/3\x1b\\":              style.DarkBackground,
		"\x1b]11;rgb:f/f/f\x07":                style.LightBackground,
		"\x1b]11;rgba:fdfd/f6f6/e3e3/ffff\x07": style.LightBackground,
		"\x1b]11;rgb:FFFF/FFFF/FFFF\x1b\\":     style.LightBackground,
		"\x1b]11;rgb:1e1e/1e1e/2e2e\x1b\\":     style.DarkBackground,
		"\x1b]11;rgb:5050/5050/5050\x1b\\":     style.GreyDarkBackground,
		"\x1b]11;rgb:a0/a0/a0\x07":             style.GreyLightBackground,
	} {
		got := Read([]string{reply, deviceReply})
		if got != want {
			t.Errorf("%q was read as %s, want %s", reply, got, want)
		}
	}
}

func TestATerminalThatOnlyAnswersTheDeviceQueryIsTakenToBeDark(t *testing.T) {
	for _, replies := range [][]string{
		{deviceReply},
		nil,
		{"\x1b]11;?\x1b\\", deviceReply},
		{"\x1b]11;#ffffff\x07", deviceReply},
		{"\x1b]11;rgb:fffff/0/0\x07", deviceReply},
	} {
		if got := Read(replies); got != style.DarkBackground {
			t.Errorf("%q was read as %s, want dark", replies, got)
		}
	}
}
