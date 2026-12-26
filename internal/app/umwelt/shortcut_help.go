package umwelt

import (
	"strings"

	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/ui/document"
	"crdx.org/oh/pkg/ui/key"
	"crdx.org/oh/pkg/ui/style"
)

func isShortcutHelpKey(keypress key.Key) bool {
	if keypress.Code != key.Rune || !keypress.Mod.Has(key.Ctrl) || keypress.Mod.Has(key.Alt) {
		return false
	}
	return keypress.Value == '/' || keypress.Value == '?' || keypress.Value == '_'
}

func (self *App) openShortcutHelp() {
	self.layers.Open(document.New(document.Content{
		Title: tr.ShortcutHelpTitle,
		Body:  document.BuildSections(self.buildKeyboardShortcuts()...),
	}), shortcutHelpOrigin)
}

func (self *App) buildKeyboardShortcuts() []document.Section {
	var customKeys string
	if self.mode != nil {
		customKeys = strings.Join(strings.Split(self.mode.GetGroups().Flags, ""), ", ")
	}
	reference := tr.ListKeyboardShortcuts(self.experimental.IsEnabled(experimental.EnterInterrupts), customKeys)
	sections := make([]document.Section, len(reference))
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
