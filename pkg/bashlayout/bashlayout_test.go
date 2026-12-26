package bashlayout_test

import (
	"slices"
	"testing"

	"crdx.org/oh/pkg/bashlayout"
)

func TestALayoutPutsEachStepOnItsOwnLine(t *testing.T) {
	for name, test := range map[string]struct {
		command string
		want    []string
	}{
		"nothing": {
			command: " \n",
			want:    nil,
		},
		"one command": {
			command: "just  build",
			want:    []string{"just build"},
		},
		"a chain": {
			command: "cd docs && just build || just clean",
			want:    []string{"cd docs &&", "  just build ||", "  just clean"},
		},
		"a chain already broken": {
			command: "cd docs &&\njust build",
			want:    []string{"cd docs &&", "  just build"},
		},
		"several statements": {
			command: "echo one; echo two && echo three",
			want:    []string{"echo one", "echo two &&", "  echo three"},
		},
		"a background statement keeps its ampersand": {
			command: "serve & sleep 1",
			want:    []string{"serve &", "sleep 1"},
		},
		"a loop keeps its body": {
			command: "for f in *.go; do gofmt -w $f; done",
			want:    []string{"for f in *.go; do gofmt -w $f; done"},
		},
		"a script is indented afresh and keeps its comments": {
			command: "if true; then\n      echo yes # say so\nfi",
			want:    []string{"if true; then", "  echo yes # say so", "fi"},
		},
		"a heredoc keeps its body": {
			command: "\ncd docs\r\ncat <<EOF > note.txt\n  body\nEOF\n",
			want:    []string{"cd docs", "cat << EOF > note.txt", "  body", "EOF"},
		},
		"a chain beside a heredoc stays whole": {
			command: "cat <<EOF > note.txt && echo done\nbody\nEOF",
			want:    []string{"cat << EOF > note.txt && echo done", "body", "EOF"},
		},
		"nothing that parses": {
			command: "curl example.com && ",
			want:    []string{"curl example.com &&"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := bashlayout.LayOutLines(test.command, 0); !slices.Equal(got, test.want) {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}

func TestALongPipelineBreaksAfterEachPipe(t *testing.T) {
	for name, test := range map[string]struct {
		command string
		columns int
		want    []string
	}{
		"a pipeline that fits": {
			command: "ls | head",
			columns: 40,
			want:    []string{"ls | head"},
		},
		"a pipeline too long": {
			command: "journalctl --since today | grep -E 'error|warning' | sort -u",
			columns: 40,
			want:    []string{"journalctl --since today |", "  grep -E 'error|warning' |", "  sort -u"},
		},
		"a long pipeline in a chain": {
			command: "cd /var/log && journalctl --since today | grep -E 'error|warning' | sort -u && echo done",
			columns: 40,
			want: []string{
				"cd /var/log &&",
				"  journalctl --since today |",
				"    grep -E 'error|warning' |",
				"    sort -u &&",
				"  echo done",
			},
		},
		"a short pipeline in a chain stays whole": {
			command: "cd /var/log && ls | head && echo done",
			columns: 40,
			want:    []string{"cd /var/log &&", "  ls | head &&", "  echo done"},
		},
		"no width breaks no pipe": {
			command: "journalctl --since today | grep -E 'error|warning' | sort -u",
			columns: 0,
			want:    []string{"journalctl --since today | grep -E 'error|warning' | sort -u"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := bashlayout.LayOutLines(test.command, test.columns); !slices.Equal(got, test.want) {
				t.Errorf("got %q, want %q", got, test.want)
			}
		})
	}
}
