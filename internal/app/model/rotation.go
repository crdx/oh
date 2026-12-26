package model

import (
	"errors"
	"fmt"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/roundrobin"
	"crdx.org/oh/internal/state"
)

type Selection struct {
	Provider string
	Model    string
	Effort   string
	IsFast   bool
}

func (self Selection) String() string {
	writtenSelection := self.Provider + "/" + self.Model
	if self.Effort != "" {
		writtenSelection += "@" + self.Effort
	}
	if self.IsFast {
		writtenSelection += "+fast"
	}

	return writtenSelection
}

type OpeningSelection struct {
	Selection       Selection
	AdvanceRotation func() error
}

const roundRobinStateVersion = 1

type roundRobinState struct {
	Version   int       `json:"version"`
	Last      Selection `json:"last"`
	LastIndex int       `json:"last_index"`
}

var ErrNoSelection = errors.New(
	"no model selected: use -m provider/model@effort[+fast] or configure agent.model or agent.round_robin",
)

func ReserveAvailableRoundRobin(
	path string, selections []Selection, isAvailable func(Selection) bool,
) (Selection, error) {
	if len(selections) == 0 {
		return Selection{}, ErrNoSelection
	}
	if len(selections) == 1 {
		return selections[0], nil
	}

	var selectedModel Selection
	err := state.Update(path, roundRobinStateVersion, func(storedState *roundRobinState) error {
		next, err := storedState.chooseNext(selections, isAvailable)
		if err != nil {
			return err
		}
		selectedModel = next.Last
		*storedState = next

		return nil
	})

	return selectedModel, err
}

func PreviewAvailableRoundRobin(
	path string, selections []Selection, isAvailable func(Selection) bool,
) (OpeningSelection, error) {
	if len(selections) == 0 {
		return OpeningSelection{}, ErrNoSelection
	}
	if len(selections) == 1 {
		return OpeningSelection{Selection: selections[0]}, nil
	}

	var previous roundRobinState
	if err := state.Read(path, roundRobinStateVersion, &previous); err != nil {
		return OpeningSelection{}, err
	}
	next, err := previous.chooseNext(selections, isAvailable)
	if err != nil {
		return OpeningSelection{}, err
	}

	return OpeningSelection{
		Selection: next.Last,
		AdvanceRotation: func() error {
			return advanceRotation(path, previous, next)
		},
	}, nil
}

var errRotationAdvanced = errors.New("the model rotation has already advanced")

func advanceRotation(path string, previous roundRobinState, next roundRobinState) error {
	err := state.Update(path, roundRobinStateVersion, func(current *roundRobinState) error {
		if *current != previous {
			return errRotationAdvanced
		}
		*current = next
		return nil
	})
	if errors.Is(err, errRotationAdvanced) {
		return nil
	}
	if err != nil {
		return fmt.Errorf(tr.RotationSaveFailure, err)
	}
	return nil
}

func (self roundRobinState) chooseNext(selections []Selection, isAvailable func(Selection) bool) (roundRobinState, error) {
	if self.Version != 0 && self.Version != roundRobinStateVersion {
		return roundRobinState{}, fmt.Errorf("model round-robin state has version %d, expected %d", self.Version, roundRobinStateVersion)
	}

	index := roundrobin.FindNextIndexWhere(selections, self.Last, self.LastIndex, isAvailable)
	if index < 0 {
		index = roundrobin.FindNextIndex(selections, self.Last, self.LastIndex)
	}
	return roundRobinState{Version: roundRobinStateVersion, Last: selections[index], LastIndex: index}, nil
}

func ParseRoundRobin(
	choices []Choice,
	seenPath string,
	writtenSelections []string,
	defaults Defaults,
) ([]Selection, error) {
	selections := make([]Selection, 0, len(writtenSelections))

	for _, writtenSelection := range writtenSelections {
		selection, err := ParseWrittenSelection(choices, seenPath, writtenSelection, defaults)
		if err != nil {
			return nil, fmt.Errorf("%q: %w", writtenSelection, err)
		}

		selections = append(selections, selection)
	}

	return selections, nil
}
