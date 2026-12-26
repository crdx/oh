package bashlayout_test

import (
	"strings"
	"testing"

	"mvdan.cc/sh/v3/syntax"

	"crdx.org/oh/pkg/bashlayout"
)

func FuzzALayoutMeansWhatTheModelSent(fuzzer *testing.F) {
	for _, seed := range []string{
		"",
		"cd /tmp && curl example.com",
		"a && b || c && d",
		"a|b&&c",
		"echo one; echo two && echo three",
		"serve & sleep 1",
		"cat <<EOF > note && echo done\nbody\nEOF",
		"if true; then\n      echo yes # say so\nfi",
		"a &&\n  b &&\n    c",
		"a && # comment\nb",
		"{ a; } && { b; }",
		"(a && b) || c",
	} {
		fuzzer.Add(seed, 0)
		fuzzer.Add(seed, 30)
	}

	fuzzer.Fuzz(func(t *testing.T, command string, columns int) {
		if strings.ContainsRune(command, '\r') {
			return
		}
		sent, err := canonical(strings.TrimSpace(command))
		if err != nil {
			return
		}

		drawn := strings.Join(bashlayout.LayOutLines(command, columns), "\n")
		drawnMeaning, err := canonical(drawn)
		if err != nil {
			t.Fatalf("LayOut(%q) drew something no shell would take: %v", command, err)
		}
		if sent != drawnMeaning {
			t.Errorf("LayOut(%q) drew %q, want it to mean %q", command, drawn, sent)
		}
	})
}

func canonical(command string) (string, error) {
	parsed, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(command), "")
	if err != nil {
		return "", err
	}

	var out strings.Builder
	if err := syntax.NewPrinter(syntax.SingleLine(true)).Print(&out, parsed); err != nil {
		return "", err
	}

	return out.String(), nil
}
