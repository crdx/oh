package umwelt

import (
	"crdx.org/oh/internal/app/dropdown"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/feedback"
	"crdx.org/oh/internal/app/input"
	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/key"
)

func (self *App) triggerChanges() <-chan struct{} {
	if self.completer == nil {
		return nil
	}

	return self.completer.GetChanges()
}

func (self *App) onTriggerChange() {
	if self.completer != nil {
		self.completer.OnSourceChange()
	}
}

func (self *App) applyToCompleter(inputLine *edit.Input, keypress key.Key) bool {
	if self.completer == nil || inputLine.IsPasting() || inputLine.IsPrefixPending() {
		return false
	}
	if self.expandSnippetInline(inputLine, keypress) {
		return true
	}

	if !self.completer.IsOpen() {
		if keypress != tabKey {
			return false
		}
		if self.completer.Open(inputLine) {
			return true
		}
		_, isCommand := self.commands.FindCommandName(inputLine.GetText())
		return isCommand
	}

	return self.completer.Apply(inputLine, keypress)
}

func (self *App) expandSnippetInline(inputLine *edit.Input, keypress key.Key) bool {
	runes := inputLine.GetRunes()
	if keypress != tabKey || inputLine.GetCursor() != len(runes) || len(runes) < 2 || runes[0] != '/' || runes[1] != '/' {
		return false
	}

	invocation, isFound := self.commands.Find(inputLine.GetText())
	if !isFound {
		return false
	}
	expansion, isExpandable, err := invocation.Expand()
	if !isExpandable {
		return false
	}
	if err != nil {
		self.showFeedback(feedback.Command, feedback.Message{
			Text:   slash.FormatError(invocation, err),
			Status: agent.ErrorStatus,
		})
		return true
	}

	inputLine.Replace(0, len(runes), expansion)
	self.completer.Close()
	return true
}

func (self *App) completeTyped(inputLine *edit.Input, keypress key.Key) {
	if self.completer != nil && !inputLine.IsPasting() {
		self.completer.OpenOnSymbol(inputLine, keypress)
	}
}

var tabKey = key.Key{Code: key.Rune, Value: '\t'}

func (self *App) syncCompleter(inputLine *edit.Input) {
	if self.completer != nil {
		self.completer.Sync(inputLine)
	}
}

func (self *App) renderDropdownRows(block input.Block, columns int) []string {
	if self.completer == nil || !self.completer.IsOpen() {
		return nil
	}

	room, isBounded := self.screen.MeasureFooterRoom()
	if !isBounded {
		return self.completer.RenderRows(columns, dropdown.MaxRows)
	}

	rows, _, _ := block.RenderRows(columns)

	return self.completer.RenderRows(columns, room-len(rows))
}
