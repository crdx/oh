package harness

import (
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/ui/key"
)

const shortcutHelpOrigin = "shortcut help"

type dialogShortcut struct {
	letter  rune
	command string
}

var dialogShortcuts = []dialogShortcut{
	{letter: 'o', command: "/" + commands.SubagentsCommandName},
	{letter: 't', command: "/" + commands.TasksCommandName},
}

func (self *App) dialogShortcut(keypress key.Key) (string, func()) {
	if isShortcutHelpKey(keypress) {
		return shortcutHelpOrigin, self.openShortcutHelp
	}
	for _, shortcut := range dialogShortcuts {
		if isControlKey(keypress, shortcut.letter) {
			return shortcut.command, func() { self.handleCommand(shortcut.command) }
		}
	}
	return "", nil
}

func (self *App) handleDialogShortcut(inputLine *edit.Input, keypress key.Key) bool {
	origin, open := self.dialogShortcut(keypress)
	if open == nil || inputLine.IsPasting() {
		return false
	}
	isOpen := self.dialog.isFrom(origin)
	if self.dialog != nil {
		self.dialog = nil
		self.screen.CloseModal()
	}
	if !isOpen {
		open()
	}
	return true
}
