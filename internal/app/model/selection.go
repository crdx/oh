package model

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"crdx.org/oh/internal/format"
	"crdx.org/oh/pkg/agent"
)

type Choice struct {
	Provider            string             `json:"provider"`
	ID                  string             `json:"id"`
	Name                string             `json:"name,omitempty"`
	EffortLevels        []string           `json:"efforts,omitempty"`
	ContextWindowTokens int                `json:"context,omitempty"`
	MaxOutputTokens     int                `json:"output,omitempty"`
	Prices              *agent.TokenPrices `json:"prices,omitempty"`
	Wire                agent.Wire         `json:"wire,omitempty"`
}

const freeModelSuffix = "-free"

func (self Choice) IsGoQuotaExempt() bool {
	return self.Provider == OpencodeGoProvider && (self.Prices == nil || !self.Prices.IsKnown()) &&
		(strings.HasSuffix(self.ID, freeModelSuffix) || self.Prices != nil)
}

func IsGoQuotaExempt(choices []Choice, selection Selection) bool {
	choice, found := findAmong(choices, selection.Provider, selection.Model)

	return found && choice.IsGoQuotaExempt()
}

func FindChoice(choices []Choice, seenPath string, providerName string, model string) (Choice, error) {
	if choice, isFound := findAmong(choices, providerName, model); isFound {
		return choice, nil
	}

	seen, err := listSeenChoices(seenPath)
	if err != nil && format.IsOlder(err) {
		return Choice{}, fmt.Errorf("looking for %s/%s among the models seen before: %w", providerName, model, err)
	}
	if choice, isFound := findAmong(seen, providerName, model); isFound {
		return choice, nil
	}

	if !isDrivable(providerName, model) {
		return Choice{}, fmt.Errorf("%s/%s: %s", providerName, model, undrivableReason)
	}

	return Choice{}, fmt.Errorf(
		"nothing is known about %s/%s: run with -u to update the model list", providerName, model,
	)
}

func findAmong(choices []Choice, providerName string, model string) (Choice, bool) {
	index := slices.IndexFunc(choices, func(choice Choice) bool {
		return choice.Provider == providerName && choice.ID == model
	})
	if index < 0 {
		return Choice{}, false
	}

	return choices[index], true
}

func ListChoices(path string) []Choice {
	return listAvailableModelChoices(loadModelCache(path))
}

func ListSignedInChoices(path string, isLoggedIn func(providerName string) bool) []Choice {
	return filterSignedIn(ListChoices(path), isLoggedIn)
}

type PricedModel struct {
	Provider string
	ID       string
	Prices   agent.TokenPrices
}

func ListPrices(path string) []PricedModel {
	cache := loadModelCache(path)

	var pricedModels []PricedModel

	for _, providerName := range ListProviderNames() {
		listing, isFound := cache.Providers[providerName]
		if !isFound {
			continue
		}

		for _, listedModel := range listing.Models {
			if listedModel.ID == "" || listedModel.Prices == nil {
				continue
			}

			pricedModels = append(pricedModels, PricedModel{
				Provider: providerName,
				ID:       listedModel.ID,
				Prices:   *listedModel.Prices,
			})
		}
	}

	return pricedModels
}

func ParseSelection(choices []Choice, writtenSelection string, defaults Defaults) (Selection, error) {
	selectionQuery, isFast, err := splitFastMode(writtenSelection)
	if err != nil {
		return Selection{}, err
	}

	modelQuery, effortQuery, hasEffort := strings.Cut(selectionQuery, "@")
	if modelQuery == "" || (hasEffort && effortQuery == "") {
		return Selection{}, fmt.Errorf(
			"model must be written as provider/model or provider/model@effort[+fast], got %q", writtenSelection,
		)
	}

	choice, err := matchModel(modelQuery, choices)
	if err != nil {
		return Selection{}, err
	}
	if isFast && !SupportsFastMode(choice.Provider) {
		return Selection{}, fmt.Errorf("%s does not support fast mode", choice.Provider)
	}

	effort, err := chooseEffort(choice, effortQuery, hasEffort, defaults)
	if err != nil {
		return Selection{}, err
	}
	if !hasEffort {
		isFast = isFast || defaults.IsFastFor(choice.Provider)
	}

	return Selection{Provider: choice.Provider, Model: choice.ID, Effort: effort, IsFast: isFast}, nil
}

func ParseWrittenSelection(
	choices []Choice,
	seenPath string,
	writtenSelection string,
	defaults Defaults,
) (Selection, error) {
	modelQuery := parseModelQuery(writtenSelection)
	if len(matchModels(modelQuery, choices, isExactly)) > 0 {
		return ParseSelection(choices, writtenSelection, defaults)
	}

	seen, err := listSeenChoices(seenPath)
	if err != nil && format.IsOlder(err) {
		return Selection{}, fmt.Errorf("looking for %s among the models seen before: %w", modelQuery, err)
	}
	if seenMatches := matchModels(modelQuery, seen, isExactly); len(seenMatches) == 1 {
		return ParseSelection(seenMatches, writtenSelection, defaults)
	}

	return ParseSelection(choices, writtenSelection, defaults)
}

func parseModelQuery(writtenSelection string) string {
	selectionQuery, _, _ := strings.Cut(writtenSelection, "+")
	modelQuery, _, _ := strings.Cut(selectionQuery, "@")

	return modelQuery
}

func ResolveQuery(query string, choices []Choice, defaults Defaults) (Selection, error) {
	selectionQuery, isFast, err := splitFastMode(query)
	if err != nil {
		return Selection{}, err
	}

	modelQuery, effortQuery, hasEffort := strings.Cut(selectionQuery, "@")
	if modelQuery == "" || (hasEffort && effortQuery == "") {
		return Selection{}, fmt.Errorf("model must be written as model or model@effort[+fast], got %q", query)
	}

	choice, err := onlyMatch(modelQuery, RankChoices(modelQuery, choices))
	if err != nil {
		return Selection{}, err
	}
	if isFast && !SupportsFastMode(choice.Provider) {
		return Selection{}, fmt.Errorf("%s does not support fast mode", choice.Provider)
	}

	effort, err := chooseEffort(choice, effortQuery, hasEffort, defaults)
	if err != nil {
		return Selection{}, err
	}
	if !hasEffort {
		isFast = isFast || defaults.IsFastFor(choice.Provider)
	}

	return Selection{Provider: choice.Provider, Model: choice.ID, Effort: effort, IsFast: isFast}, nil
}

func chooseEffort(choice Choice, effortQuery string, hasEffort bool, defaults Defaults) (string, error) {
	switch {
	case choice.IsEffortless():
		if hasEffort {
			return "", fmt.Errorf("model %s takes no effort level", choice.ID)
		}

		return "", nil
	case hasEffort:
		return matchEffort(effortQuery, choice)
	}

	effort := defaults.ChooseEffort(choice.EffortLevels)
	if effort == "" {
		return "", fmt.Errorf("model %s has no recognised effort levels", choice.ID)
	}

	return effort, nil
}

func (self Choice) IsEffortless() bool {
	return len(self.EffortLevels) == 0
}

func splitFastMode(writtenSelection string) (string, bool, error) {
	selectionQuery, mode, hasMode := strings.Cut(writtenSelection, "+")
	if !hasMode {
		return selectionQuery, false, nil
	}
	if mode != "fast" {
		return "", false, fmt.Errorf("model mode must be fast, got %q", mode)
	}

	return selectionQuery, true, nil
}

func SupportsFastMode(providerName string) bool {
	return providerName == CodexProvider
}

var EffortOrder = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"}

var (
	highestEffort = EffortOrder[len(EffortOrder)-1]
	effortFloor   = "high"
)

type Effort string

func (self *Effort) UnmarshalText(text []byte) error {
	level := ResolveEffort(strings.TrimSpace(string(text)))
	if !slices.Contains(EffortOrder, level) {
		return fmt.Errorf("effort must be one of: %s", strings.Join(EffortOrder, ", "))
	}

	*self = Effort(level)
	return nil
}

type Defaults struct {
	Effort Effort
	IsFast bool
}

func (self Defaults) ChooseEffort(available []string) string {
	wantedEffort := string(self.Effort)
	if wantedEffort == "" {
		wantedEffort = highestEffort
	}

	if allowedEfforts := listEffortsAtOrAbove(effortFloor, available); len(allowedEfforts) > 0 {
		if slices.Index(EffortOrder, wantedEffort) < slices.Index(EffortOrder, effortFloor) {
			wantedEffort = effortFloor
		}

		available = allowedEfforts
	}

	return FindNearestEffort(wantedEffort, available)
}

func listEffortsAtOrAbove(level string, available []string) []string {
	var levels []string

	for _, candidate := range available {
		if slices.Index(EffortOrder, candidate) >= slices.Index(EffortOrder, level) {
			levels = append(levels, candidate)
		}
	}

	return levels
}

func (self Defaults) IsFastFor(providerName string) bool {
	return self.IsFast && SupportsFastMode(providerName)
}

func FindNearestEffort(current string, available []string) string {
	currentIndex := slices.Index(EffortOrder, current)

	for distance := range EffortOrder {
		higherIndex := currentIndex + distance
		if higherIndex >= 0 && higherIndex < len(EffortOrder) && slices.Contains(available, EffortOrder[higherIndex]) {
			return EffortOrder[higherIndex]
		}

		lowerIndex := currentIndex - distance
		if distance > 0 && lowerIndex >= 0 && slices.Contains(available, EffortOrder[lowerIndex]) {
			return EffortOrder[lowerIndex]
		}
	}

	return ""
}

func matchEffort(query string, choice Choice) (string, error) {
	levels := MatchEfforts(query, choice.EffortLevels)

	switch len(levels) {
	case 0:
		return "", fmt.Errorf("effort %q does not match any of: %s", query, strings.Join(choice.EffortLevels, ", "))
	case 1:
		return levels[0], nil
	default:
		return "", fmt.Errorf("effort %q is ambiguous; matches: %s", query, strings.Join(levels, ", "))
	}
}

var effortAliases = []struct {
	name  string
	level string
}{
	{name: "off", level: "none"},
}

func MatchEfforts(query string, efforts []string) []string {
	names := slices.Clone(efforts)

	for _, alias := range effortAliases {
		if slices.Contains(efforts, alias.level) {
			names = append(names, alias.name)
		}
	}

	var levels []string

	for _, name := range matchPrefixes(query, names) {
		if level := ResolveEffort(name); !slices.Contains(levels, level) {
			levels = append(levels, level)
		}
	}

	return levels
}

func MatchSelections(word string, choices []Choice) []string {
	var selections []string
	VisitMatchingSelections(word, choices, func(selection string, _ Choice) {
		selections = append(selections, selection)
	})
	return selections
}

func VisitMatchingSelections(word string, choices []Choice, visit func(string, Choice)) {
	selectionQuery, modeQuery, hasMode := strings.Cut(word, "+")
	modelQuery, effortQuery, isQualified := strings.Cut(selectionQuery, "@")

	for _, choice := range listChoicesForSelection(modelQuery, choices) {
		if choice.IsEffortless() {
			if !isQualified && !hasMode {
				visit(choice.Provider+"/"+choice.ID, choice)
			}
			continue
		}

		efforts := choice.EffortLevels
		if isQualified {
			efforts = MatchEfforts(effortQuery, choice.EffortLevels)
		}

		for _, effort := range efforts {
			selection := choice.Provider + "/" + choice.ID + "@" + effort
			if hasMode {
				if SupportsFastMode(choice.Provider) && isFastModePrefix(modeQuery) {
					visit(selection+"+fast", choice)
				}
				continue
			}
			visit(selection, choice)
		}
	}
}

func listChoicesForSelection(query string, choices []Choice) []Choice {
	if rankedChoices := RankChoices(query, choices); len(rankedChoices) > 0 || strings.Contains(query, "/") {
		return rankedChoices
	}

	query = strings.ToLower(query)
	var matches []Choice
	for _, choice := range choices {
		if strings.HasPrefix(strings.ToLower(choice.Provider), query) {
			matches = append(matches, choice)
		}
	}
	return matches
}

func isFastModePrefix(query string) bool {
	_, isFound := strings.CutPrefix("fast", query)
	return isFound
}

func ResolveEffort(name string) string {
	for _, alias := range effortAliases {
		if alias.name == strings.ToLower(name) {
			return alias.level
		}
	}

	return name
}

type matcher func(candidate string, query string) bool

func isExactly(candidate string, query string) bool {
	return candidate == query
}

var matchTiers = []matcher{
	isExactly,
	strings.HasPrefix,
	strings.Contains,
	holdsInOrder,
}

func matchModel(query string, choices []Choice) (Choice, error) {
	if len(choices) == 0 {
		return Choice{}, errors.New("no models are known: run with -u to fetch the model list")
	}

	return onlyMatch(query, RankChoices(query, choices))
}

func onlyMatch(query string, matches []Choice) (Choice, error) {
	switch len(matches) {
	case 0:
		return Choice{}, fmt.Errorf("model %q does not match any known model", query)
	case 1:
		return matches[0], nil
	default:
		names := make([]string, len(matches))
		for i, choice := range matches {
			names[i] = choice.Provider + "/" + choice.ID
		}
		return Choice{}, fmt.Errorf("model %q is ambiguous; matches: %s", query, strings.Join(names, ", "))
	}
}

func RankChoices(query string, choices []Choice) []Choice {
	return rankChoices(query, choices, matchTiers)
}

func rankChoices(query string, choices []Choice, tiers []matcher) []Choice {
	for _, matchTier := range tiers {
		if matches := matchModels(query, choices, matchTier); len(matches) > 0 {
			return matches
		}
	}

	return nil
}

func matchModels(query string, choices []Choice, matchTier matcher) []Choice {
	query = strings.ToLower(query)
	namesProvider := strings.Contains(query, "/")

	var matches []Choice

	for _, choice := range choices {
		candidate := strings.ToLower(choice.ID)
		if namesProvider {
			candidate = strings.ToLower(choice.Provider + "/" + choice.ID)
		}

		if matchTier(candidate, query) {
			matches = append(matches, choice)
		}
	}

	return matches
}

func matchPrefixes(query string, candidates []string) []string {
	query = strings.ToLower(query)
	var matches []string
	for _, candidate := range candidates {
		if strings.HasPrefix(strings.ToLower(candidate), query) {
			matches = append(matches, candidate)
		}
	}
	return matches
}

func holdsInOrder(candidate string, query string) bool {
	wantedRunes := []rune(query)

	var matchedCount int

	for _, letter := range candidate {
		if matchedCount < len(wantedRunes) && letter == wantedRunes[matchedCount] {
			matchedCount++
		}
	}

	return matchedCount == len(wantedRunes)
}
