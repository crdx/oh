package menu

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/golden"
	"crdx.org/oh/pkg/ui/key"
)

func TestGoldenAMenuAtEveryWidth(t *testing.T) {
	row := "thick-poodle    add support for reasoning traces"
	draw := func(widest int, height int, prepare func(self *state), render func(self *state, columns int) []string) string {
		return golden.DrawAtEveryWidth(widest, func(columns int) []string {
			self := listState(paintedRows(), 1)
			prepare(self)
			self.measure = func() (int, int) { return columns, height }
			return render(self, columns)
		})
	}
	drawScreen := func(prepare func(self *state)) string {
		return draw(80, 4, prepare, func(self *state, _ int) []string { return strings.Split(self.render(), "\r\n") })
	}
	drawPrompt := func(prepare func(self *state)) string {
		return draw(60, 4, prepare, func(self *state, columns int) []string { return []string{self.renderPromptLine(columns)} })
	}
	drawPreview := func(openable bool, change func(*previewState)) string {
		prepare := func(self *state) {
			self.list = &previewableList{fakeList: *paintedRows(), read: map[string][]string{row: {"› have a look at that", "a row of the preview that is not wrapped"}}}
			self.askToPreview(key.Key{Code: key.Enter})
			self.preview.isOpenable = openable
			change(&self.preview)
		}
		return draw(60, 8, prepare, func(self *state, _ int) []string {
			rows := strings.Split(self.render(), "\r\n")
			return slices.DeleteFunc(rows, func(row string) bool { return strings.Contains(row, "──") })
		})
	}
	unchanged := func(*previewState) {}

	golden.Assert(t, "widths.ansi", strings.Join([]string{
		"=== the list ===\n", drawScreen(func(*state) {}),
		"=== filtering ===\n", drawPrompt(func(self *state) { self.isFiltering, self.query = true, "reasoning" }),
		"=== asking to remove ===\n", drawPrompt(func(self *state) {
			self.removalState = removalState{index: 1, work: Removal{Prompt: "Remove thick-poodle and its conversation? (y/n)"}}
		}),
		"=== removing ===\n", drawPrompt(func(self *state) {
			self.removalState = removalState{index: 1, isWorking: true, work: Removal{Progress: "Removing the chosen session…"}}
		}),
		"=== removal failed ===\n", drawPrompt(func(self *state) {
			self.removalState = removalState{index: -1, failure: "the session is already open elsewhere"}
		}),
		"=== a preview that can be opened ===\n", drawPreview(true, unchanged),
		"=== a preview of a running session ===\n", drawPreview(false, unchanged),
		"=== a preview that is not available ===\n", drawPreview(false, func(preview *previewState) {
			preview.unavailableLabel, preview.unavailableMessage = "✗ unavailable", "This session cannot be opened from here"
		}),
		"=== a preview that could not be read ===\n", drawPreview(true, func(preview *previewState) {
			preview.read = func(int) ([]string, error) { return nil, errors.New("the conversation could not be read") }
		}),
	}, ""))
}
