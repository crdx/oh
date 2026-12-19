package main

import (
	"context"
	"fmt"
	"os"

	"crdx.org/oh/pkg/tool/protocol/jsonl"
)

func main() {
	jsonl.Main(func(ctx context.Context, call *jsonl.Call) (string, error) {
		var arguments struct {
			Subject string `json:"subject"`
			IsAsked bool   `json:"ask"`
		}
		if err := call.Arguments(&arguments); err != nil {
			return "", err
		}
		_, _ = fmt.Fprintln(os.Stderr, "checking "+arguments.Subject)
		if arguments.IsAsked {
			if err := call.Ask(ctx, "Change "+arguments.Subject+"?", "one file"); err != nil {
				return "", err
			}
		}
		return "changed " + arguments.Subject, nil
	})
}
