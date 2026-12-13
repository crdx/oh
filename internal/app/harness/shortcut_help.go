package harness

import (
	"strings"

	"crdx.org/oh/internal/app/edit"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/key"
	"crdx.org/oh/internal/app/modal"
	"crdx.org/oh/internal/app/style"
	"crdx.org/oh/internal/app/tr"
)

func isShortcutHelpKey(keypress key.Key) bool {
	if keypress.Code != key.Rune || !keypress.Mod.Has(key.Ctrl) || keypress.Mod.Has(key.Alt) {
		return false
	}
	return keypress.Value == '/' || keypress.Value == '?' || keypress.Value == '_'
}

func (self *App) handleShortcutHelp(inputLine *edit.Input, keypress key.Key) bool {
	if inputLine.IsPasting() || !isShortcutHelpKey(keypress) {
		return false
	}
	inputLine.BreakKeySequence()
	self.applyUndo(inputLine, keypress)
	self.dialog = modal.New(modal.Content{
		Title:    tr.ShortcutHelpTitle,
		CloseOn:  isShortcutHelpKey,
		Sections: self.keyboardShortcuts(),
	})
	return true
}

func (self *App) keyboardShortcuts() []modal.Section {
	var customKeys string
	if self.mode != nil {
		customKeys = strings.Join(strings.Split(self.mode.Groups().Flags, ""), ", ")
	}
	reference := tr.KeyboardShortcuts(self.experimental.IsEnabled(experimental.EnterInterrupts), customKeys)
	sections := make([]modal.Section, len(reference))
	for i, group := range reference {
		section := &sections[i]
		section.Heading = group.Heading
		for _, shortcut := range group.Shortcuts {
			label := style.Normal(shortcut.Keys)
			for _, action := range shortcut.Actions {
				detail := style.Subtle(action.Text)
				if action.Context != "" {
					detail = style.Subject(action.Context+":") + " " + detail
				}
				section.Add(label, detail)
				label = ""
			}
		}
	}
	return sections
}
