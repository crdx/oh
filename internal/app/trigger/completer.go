package trigger

import (
	"crdx.org/oh/internal/app/dropdown"
	"crdx.org/oh/pkg/ui/key"
)

const resultPage = 200

type Editor interface {
	GetRunes() []rune
	GetCursor() int
	Replace(start int, end int, text string)
	IsSearching() bool
}

type emptyTabHandler interface {
	GetNoMatchTab(word Word, text string) (string, bool)
}

type Completer struct {
	sources  []Source
	source   Source
	dropdown dropdown.Dropdown
	current  Word
	results  []Result
	limit    int
	total    int
	changes  chan struct{}
}

func New(sources ...Source) *Completer {
	return &Completer{
		sources: sources,
		changes: make(chan struct{}, 1),
	}
}

func (self *Completer) GetChanges() <-chan struct{} {
	return self.changes
}

func (self *Completer) IsOpen() bool {
	return self.dropdown.IsOpen()
}

func (self *Completer) Close() {
	self.close()
}

func (self *Completer) GetSelected() (Result, bool) {
	index, isSelected := self.dropdown.GetSelected()
	if !isSelected {
		return Result{}, false
	}

	return self.results[index], true
}

func (self *Completer) RenderRows(columns int, budget int) []string {
	return self.dropdown.RenderRows(columns, budget)
}

func (self *Completer) Apply(editor Editor, keypress key.Key) bool {
	switch self.dropdown.Apply(keypress) {
	case dropdown.Moved:
		if self.dropdown.IsShortOfOptions() {
			self.limit += resultPage
			options := self.fetch()
			self.dropdown.ExtendOptions(options, self.total)
		}
		return true

	case dropdown.Swallowed:
		self.retryEmptyTab(editor, keypress)
		return true

	case dropdown.Chosen:
		result, _ := self.GetSelected()
		word := self.current
		editor.Replace(word.Start, word.End, BuildReplacement(word, result, editor.GetRunes()))
		if result.IsOpenEnded {
			self.Sync(editor)
		} else {
			self.close()
		}
		return true

	case dropdown.Dismissed:
		self.close()
		return true

	case dropdown.Ignored:
	}

	return false
}

func (self *Completer) Open(editor Editor) bool {
	for _, source := range self.sources {
		if word, isFound := self.find(source, editor); isFound {
			self.openWith(source, word)
			if self.offersOnly(string(editor.GetRunes()[word.Start:word.End])) {
				self.close()
				return false
			}
			return true
		}
	}

	return false
}

func (self *Completer) OpenOnSymbol(editor Editor, keypress key.Key) bool {
	if keypress.Code != key.Rune || keypress.Mod&^key.Shift != 0 {
		return false
	}

	for _, source := range self.sources {
		if source.GetSymbol() != keypress.Value {
			continue
		}
		if word, isFound := self.find(source, editor); isFound && word.Start == editor.GetCursor()-1 {
			self.openWith(source, word)
			return true
		}
	}

	return false
}

func (self *Completer) Sync(editor Editor) {
	if !self.dropdown.IsOpen() {
		return
	}

	word, isFound := self.find(self.source, editor)
	if !isFound || word.Start != self.current.Start {
		self.close()
		return
	}

	isUnchanged := word.Query == self.current.Query && word.IsQuoted == self.current.IsQuoted
	self.current = word
	if isUnchanged {
		return
	}

	self.match()
	if self.offersOnly(string(editor.GetRunes()[word.Start:word.End])) {
		self.close()
	}
}

func (self *Completer) OnSourceChange() {
	if self.dropdown.IsOpen() {
		self.match()
	}
}

func (self *Completer) retryEmptyTab(editor Editor, keypress key.Key) {
	if keypress != (key.Key{Code: key.Rune, Value: '\t'}) || self.total != 0 {
		return
	}
	fallback, isHandled := self.source.(emptyTabHandler)
	if !isHandled {
		return
	}
	word := self.current
	text := string(editor.GetRunes()[word.Start:word.End])
	if replacement, isAvailable := fallback.GetNoMatchTab(word, text); isAvailable {
		editor.Replace(word.Start, word.End, replacement)
		self.Sync(editor)
	}
}

func (self *Completer) offersOnly(text string) bool {
	return self.offersOne() && self.results[0].Text == text
}

func (self *Completer) offersOne() bool {
	return self.total == 1 && len(self.results) == 1
}

func (self *Completer) openWith(source Source, word Word) {
	self.close()
	self.source = source
	self.current = word
	self.dropdown.SetElision(source.GetElision())
	self.dropdown.Open()
	source.Open(self.onChange)
	self.match()
}

func (self *Completer) find(source Source, editor Editor) (Word, bool) {
	if editor.IsSearching() {
		return Word{}, false
	}

	return source.Find(editor.GetRunes(), editor.GetCursor())
}

func (self *Completer) onChange() {
	select {
	case self.changes <- struct{}{}:
	default:
	}
}

func (self *Completer) match() {
	self.limit = resultPage
	options := self.fetch()
	self.dropdown.SetOptions(options, self.total)
}

func (self *Completer) fetch() []dropdown.Option {
	results := self.source.FindResults(self.current, self.limit)

	options := make([]dropdown.Option, len(results.Items))
	for i, result := range results.Items {
		options[i] = dropdown.Option{Label: result.Label, Detail: result.Detail}
	}

	self.results = results.Items
	self.total = results.Total
	self.dropdown.SetPlaceholder(results.Placeholder)

	return options
}

func (self *Completer) close() {
	self.dropdown.Close()
	self.results = nil
}
