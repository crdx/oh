package umwelt

import (
	"crdx.org/oh/internal/app/commands"
	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/pkg/ui/key"
)

const (
	shortcutHelpOrigin = "shortcut help"
	panelLetter        = 'o'
)

type dialogShortcut struct {
	letter  rune
	command string
}

var dialogShortcuts = []dialogShortcut{
	{letter: 's', command: "/" + commands.SubagentsCommandName},
	{letter: 't', command: "/" + commands.ToolsCommandName},
}

func (self *App) findDialogShortcut(keypress key.Key) (string, func()) {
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

func (self *App) controlPanel(keypress key.Key) bool {
	switch {
	case keypress.Mod != key.Alt:
		return false
	case keypress.Code == key.Left:
		return self.layers.StepPanelFrame(-1)
	case keypress.Code == key.Right:
		return self.layers.StepPanelFrame(1)
	case keypress.Code == key.Up:
		return self.layers.StepPanelDrawing(-1)
	case keypress.Code == key.Down:
		return self.layers.StepPanelDrawing(1)
	case keypress.Code == key.Escape:
		return self.layers.ResetPanel()
	default:
		return false
	}
}

func (self *App) handleOverlayShortcut(inputLine *edit.Input, keypress key.Key) bool {
	if isControlKey(keypress, panelLetter) && !inputLine.IsPasting() {
		self.layers.TogglePanel()
		return true
	}
	if !inputLine.IsPasting() && self.controlPanel(keypress) {
		return true
	}
	origin, open := self.findDialogShortcut(keypress)
	if open == nil || inputLine.IsPasting() {
		return false
	}
	isOpen := self.layers.IsFrom(origin)
	self.layers.Close(self.screen)
	if !isOpen {
		open()
	}
	return true
}
