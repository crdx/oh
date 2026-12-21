package main

import (
	"context"
	"fmt"
	"os"

	"crdx.org/oh/tool"
)

type Args struct {
	Subject string `json:"subject"`
}

func main() {
	tool.Run(func(_ context.Context, call tool.Call[Args]) (string, error) {
		_, _ = fmt.Fprintln(os.Stderr, "checking "+call.Args.Subject)
		return "changed " + call.Args.Subject, nil
	})
}
