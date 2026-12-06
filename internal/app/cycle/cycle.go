package cycle

import "crdx.org/oh/internal/app/model"

type TransitionKind int

const (
	Quit TransitionKind = iota
	NewSession
)

type Transition struct {
	Kind              TransitionKind
	Selection         model.Selection
	CapFlags          string
	Tools             []string
	IsYolo            bool
	SourceSessionName string
}

type Session struct {
	Name         string
	ID           string
	Directory    string
	WorkspaceDir string
	Provider     string
	Model        string
	Effort       string
}
