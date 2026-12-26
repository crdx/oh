package tr

type ShortcutSection struct {
	Heading   string
	Shortcuts []Shortcut
}

type Shortcut struct {
	Keys    string
	Actions []ShortcutAction
}

type ShortcutAction struct {
	Context string
	Text    string
}

func buildKey(keys string, text string) Shortcut {
	return Shortcut{Keys: keys, Actions: []ShortcutAction{{Text: text}}}
}

func when(keys string, context string, text string) Shortcut {
	if context == "" {
		return Shortcut{}
	}
	return Shortcut{Keys: keys, Actions: []ShortcutAction{{Context: context, Text: text}}}
}

func buildSection(heading string, entries ...Shortcut) ShortcutSection {
	result := ShortcutSection{Heading: heading}
	positions := make(map[string]int)
	for _, entry := range entries {
		if entry.Keys == "" {
			continue
		}
		if index, exists := positions[entry.Keys]; exists {
			shortcut := &result.Shortcuts[index]
			shortcut.Actions = append(shortcut.Actions, entry.Actions...)
			continue
		}
		positions[entry.Keys] = len(result.Shortcuts)
		result.Shortcuts = append(result.Shortcuts, entry)
	}
	return result
}
