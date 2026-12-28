package feedback

import (
	"testing"
	"time"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/agent"
)

func TestGoldenAListingAtEveryWidth(t *testing.T) {
	var state State
	state.Show(0, Message{Text: "one line of a listing that is long\nand a second", Status: agent.InfoStatus, IsListing: true}, time.Time{})
	golden.Assert(t, "listing-widths.ansi", golden.DrawAtEveryWidth(40, func(columns int) []string {
		return state.Render(columns, time.Time{})
	}))
}
