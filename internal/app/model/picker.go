package model

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/model/picker"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/tty"
)

var ErrNotLoggedIn = errors.New(tr.NotLoggedInAnywhere)

func List(
	output io.Writer,
	path string,
	ignoredChoices []Choice,
	currency money.Currency,
	isLoggedIn func(providerName string) bool,
	defaults Defaults,
	columns int,
) error {
	choices, err := listSelectableChoices(path, isLoggedIn)
	if err != nil {
		return err
	}

	models := offerModels(choices, defaults)
	for _, model := range offerModels(filterSignedIn(ignoredChoices, isLoggedIn), defaults) {
		model.IsIgnored = true
		models = append(models, model)
	}

	return picker.Print(output, models, currency, columns)
}

func ListNames(
	output io.Writer,
	path string,
	ignoredChoices []Choice,
	isLoggedIn func(providerName string) bool,
) error {
	choices, err := listSelectableChoices(path, isLoggedIn)
	if err != nil {
		return err
	}

	for _, choice := range append(choices, filterSignedIn(ignoredChoices, isLoggedIn)...) {
		if _, err := fmt.Fprintf(output, "%s/%s\n", choice.Provider, choice.ID); err != nil {
			return err
		}
	}
	return nil
}

func ListIgnoredChoices(path string, seenPath string) ([]Choice, error) {
	seen, err := listSeenChoices(seenPath)
	if err != nil {
		return nil, fmt.Errorf("read the models seen before: %w", err)
	}

	choices := ListChoices(path)

	return slices.DeleteFunc(seen, func(seenChoice Choice) bool {
		_, isListed := findAmong(choices, seenChoice.Provider, seenChoice.ID)
		return isListed
	}), nil
}

func listSelectableChoices(path string, isLoggedIn func(providerName string) bool) ([]Choice, error) {
	choices := ListChoices(path)
	if len(choices) == 0 {
		return nil, errors.New("no models are known: run with -u to fetch the model list")
	}

	if choices = filterSignedIn(choices, isLoggedIn); len(choices) == 0 {
		return nil, ErrNotLoggedIn
	}

	return choices, nil
}

func Choose(
	path string,
	currency money.Currency,
	isLoggedIn func(providerName string) bool,
	terminal *os.File,
	defaults Defaults,
	alternateScreen *menu.AlternateScreen,
) (Selection, error) {
	choices, err := listSelectableChoices(path, isLoggedIn)
	if err != nil {
		return Selection{}, err
	}

	chosenModel, err := picker.Choose(offerModels(choices, defaults), currency, terminal, alternateScreen)
	if err != nil {
		return Selection{}, err
	}

	return Selection{
		Provider: chosenModel.ProviderID,
		Model:    chosenModel.ID,
		Effort:   chosenModel.Effort.Level,
		IsFast:   chosenModel.Effort.IsFast,
	}, nil
}

func ChooseWhenNoneSelected(
	reason error,
	terminal *os.File,
	screen io.Writer,
	choose func() (Selection, error),
) (Selection, error) {
	if !errors.Is(reason, ErrNoSelection) || !tty.Is(terminal) || !tty.Is(screen) {
		return Selection{}, reason
	}

	return choose()
}

func filterSignedIn(choices []Choice, isLoggedIn func(providerName string) bool) []Choice {
	available := make([]Choice, 0, len(choices))

	for _, choice := range choices {
		if isLoggedIn(choice.Provider) {
			available = append(available, choice)
		}
	}

	return available
}

func offerModels(choices []Choice, defaults Defaults) []*picker.Model {
	models := make([]*picker.Model, 0, len(choices))

	for _, choice := range choices {
		efforts := orderEfforts(choice.EffortLevels)
		effort := defaults.ChooseEffort(efforts)
		if effort == "" && len(efforts) > 0 {
			effort = efforts[0]
		}

		prices := choice.Prices
		if prices == nil && choice.IsGoQuotaExempt() {
			prices = &agent.TokenPrices{}
		}

		models = append(models, &picker.Model{
			Provider:            GetProviderName(choice.Provider),
			ProviderID:          choice.Provider,
			Name:                strings.Join(BuildDisplayName(choice.ID), " "),
			ID:                  choice.ID,
			EffortLevels:        buildEffortLadder(efforts, SupportsFastMode(choice.Provider)),
			Effort:              picker.Effort{Level: effort, IsFast: defaults.IsFastFor(choice.Provider)},
			ContextWindowTokens: choice.ContextWindowTokens,
			Prices:              prices,
		})
	}

	return models
}

func buildEffortLadder(efforts []string, isFastOffered bool) []picker.Effort {
	ladder := make([]picker.Effort, 0, len(efforts)*2)

	for _, effort := range efforts {
		ladder = append(ladder, picker.Effort{Level: effort})

		if isFastOffered {
			ladder = append(ladder, picker.Effort{Level: effort, IsFast: true})
		}
	}

	return ladder
}

func orderEfforts(efforts []string) []string {
	orderedEfforts := slices.Clone(efforts)

	slices.SortStableFunc(orderedEfforts, func(first string, second string) int {
		return slices.Index(EffortOrder, first) - slices.Index(EffortOrder, second)
	})

	return orderedEfforts
}
