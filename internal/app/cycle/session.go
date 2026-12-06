package cycle

import (
	"slices"

	"crdx.org/oh/internal/app/model"
)

type SessionOptions struct {
	ModelGlob string
	CapFlags  string
	Tools     []string
	IsYolo    bool
}

func NewSessionTransition(options SessionOptions, choices []model.Choice, defaults model.Defaults) (Transition, error) {
	return selectedOptionsTransition(options, choices, defaults)
}

func ForkedSessionTransition(
	options SessionOptions,
	choices []model.Choice,
	defaults model.Defaults,
	sourceSessionName string,
) (Transition, error) {
	transition, err := selectedOptionsTransition(options, choices, defaults)
	if err != nil {
		return Transition{}, err
	}

	transition.SourceSessionName = sourceSessionName
	return transition, nil
}

func selectedOptionsTransition(options SessionOptions, choices []model.Choice, defaults model.Defaults) (Transition, error) {
	transition := Transition{
		Kind:     NewSession,
		CapFlags: options.CapFlags,
		Tools:    slices.Clone(options.Tools),
		IsYolo:   options.IsYolo,
	}
	if options.ModelGlob != "" {
		selection, err := model.ResolveQuery(options.ModelGlob, choices, defaults)
		if err != nil {
			return Transition{}, err
		}
		transition.Selection = selection
	}
	return transition, nil
}
