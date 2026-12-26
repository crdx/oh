package model

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"crdx.org/oh/internal/modelsdev"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/provider/opencodego"
	"crdx.org/oh/pkg/ui/style"
)

const refreshMessage = "Refreshing the model list..."

const (
	cacheVersion   = 6
	updateTimeout  = 90 * time.Second
	refreshTimeout = 20 * time.Second
)

type modelCache struct {
	Version   int                     `json:"version"`
	CheckedAt time.Time               `json:"checked"`
	Providers map[string]cachedModels `json:"providers"`

	ProvidersWithoutLogin []string `json:"without_login,omitempty"`
}

type cachedModels struct {
	FetchedAt time.Time     `json:"fetched"`
	Source    string        `json:"source"`
	Models    []agent.Model `json:"models"`
}

const (
	sourceEndpoint   = "endpoint"
	sourceRegistry   = "models.dev"
	sourceBoth       = "endpoint+models.dev"
	sourceSimulation = "simulation"
)

func StoreSimulated(path string, providerName string, models []agent.Model) error {
	now := time.Now()

	return saveModelCache(path, modelCache{
		CheckedAt: now,
		Providers: map[string]cachedModels{
			providerName: {FetchedAt: now, Source: sourceSimulation, Models: models},
		},
	})
}

func resolveRegistryAddress(endpoint string) string {
	if endpoint == "" {
		return ""
	}

	address, err := url.Parse(endpoint)
	if err != nil || address.Scheme == "" || address.Host == "" {
		return ""
	}

	wantedNames := listRegistryNames()
	slices.Sort(wantedNames)

	query := url.Values{simulatedRegistryQuery: {strings.Join(wantedNames, ",")}}

	return address.Scheme + "://" + address.Host + simulatedRegistryPath + "?" + query.Encode()
}

const (
	simulatedRegistryPath  = "/models.dev/api.json"
	simulatedRegistryQuery = "providers"
)

func loadModelCache(path string) modelCache {
	empty := modelCache{Version: cacheVersion, Providers: map[string]cachedModels{}}

	data, err := os.ReadFile(path) //nolint:gosec // the path is ours
	if err != nil {
		return empty
	}

	var cache modelCache
	if json.Unmarshal(data, &cache) != nil || cache.Version != cacheVersion {
		return empty
	}

	if cache.Providers == nil {
		cache.Providers = map[string]cachedModels{}
	}

	for providerName, listing := range cache.Providers {
		listing.Models = makeModelsPlain(listing.Models)
		cache.Providers[providerName] = listing
	}

	return cache
}

func makeModelsPlain(models []agent.Model) []agent.Model {
	for i := range models {
		models[i].ID = stripControl(models[i].ID)
		models[i].Name = stripControl(models[i].Name)
	}

	return models
}

func saveModelCache(path string, cache modelCache) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("create state directory: %w", err)
	}

	cache.Version = cacheVersion

	data, err := json.MarshalIndent(cache, "", "  ")
	if err != nil {
		return err
	}

	return os.WriteFile(path, data, 0o600)
}

func supplement(
	providerName string,
	listedModels []agent.Model,
	registeredModels map[string]agent.Model,
) []agent.Model {
	supplementedModels := make([]agent.Model, 0, len(listedModels))

	for _, model := range listedModels {
		if knownModel, isFound := registeredModels[model.ID]; isFound {
			model = supplementModel(providerName, model, knownModel)
		}

		supplementedModels = append(supplementedModels, model)
	}

	return supplementedModels
}

func supplementModel(providerName string, model agent.Model, knownModel agent.Model) agent.Model {
	if providerName == CodexProvider && knownModel.ContextWindowTokens > 0 {
		model.ContextWindowTokens = knownModel.ContextWindowTokens
	}

	return fillFrom(model, knownModel)
}

func fillFrom(model agent.Model, knownModel agent.Model) agent.Model {
	if model.Name == "" {
		model.Name = knownModel.Name
	}
	if len(model.EffortLevels) == 0 {
		model.EffortLevels = slices.Clone(knownModel.EffortLevels)
		model.IsEffortless = model.IsEffortless || (len(model.EffortLevels) == 0 && knownModel.IsEffortless)
	}
	if model.ContextWindowTokens == 0 {
		model.ContextWindowTokens = knownModel.ContextWindowTokens
	}
	if model.MaxOutputTokens == 0 {
		model.MaxOutputTokens = knownModel.MaxOutputTokens
	}
	if model.Prices == nil && knownModel.Prices != nil {
		prices := *knownModel.Prices
		model.Prices = &prices
	}
	if model.Wire == "" {
		model.Wire = knownModel.Wire
	}

	return model
}

func withFallback(registeredModels map[string]agent.Model, fallbackModels map[string]agent.Model) map[string]agent.Model {
	describingModels := maps.Clone(fallbackModels)
	if describingModels == nil {
		describingModels = make(map[string]agent.Model, len(registeredModels))
	}

	maps.Copy(describingModels, registeredModels)

	return describingModels
}

func fromRegistry(registeredModels map[string]agent.Model) []agent.Model {
	models := make([]agent.Model, 0, len(registeredModels))
	for _, model := range registeredModels {
		models = append(models, model)
	}

	slices.SortFunc(models, func(first agent.Model, second agent.Model) int {
		return cmp.Compare(first.ID, second.ID)
	})

	return models
}

var modelIterationPattern = regexp.MustCompile(`[0-9]+(?:[.-][0-9]+)*`)

type modelFamily struct {
	Prefix string
	Suffix string
}

type modelIteration struct {
	Numbers  []int
	Snapshot int
}

func (self modelIteration) precedes(other modelIteration) bool {
	if order := slices.Compare(self.Numbers, other.Numbers); order != 0 {
		return order < 0
	}

	return self.Snapshot < other.Snapshot
}

func getModelIteration(id string) (modelFamily, modelIteration, bool) {
	location := modelIterationPattern.FindStringIndex(id)
	if location == nil {
		return modelFamily{}, modelIteration{}, false
	}

	family := modelFamily{
		Prefix: strings.TrimRight(id[:location[0]], "-."),
		Suffix: strings.TrimLeft(id[location[1]:], "-."),
	}

	var iteration modelIteration

	for part := range strings.FieldsFuncSeq(id[location[0]:location[1]], func(character rune) bool {
		return character == '.' || character == '-'
	}) {
		number, _ := strconv.Atoi(part)
		if util.IsDatedSnapshot(part) {
			iteration.Snapshot = number
			continue
		}

		iteration.Numbers = append(iteration.Numbers, number)
	}

	return family, iteration, true
}

type latestIteration struct {
	ID        string
	Iteration modelIteration
}

func findLatestModelIterations(models []agent.Model) map[modelFamily]latestIteration {
	latest := make(map[modelFamily]latestIteration)

	for _, model := range models {
		family, iteration, hasIteration := getModelIteration(model.ID)
		if !hasIteration {
			continue
		}

		knownLatest, hasKnown := latest[family]
		if !hasKnown || knownLatest.Iteration.precedes(iteration) {
			latest[family] = latestIteration{ID: model.ID, Iteration: iteration}
		}
	}

	return latest
}

func findSupersedingModel(latest map[modelFamily]latestIteration, id string) (string, bool) {
	family, iteration, hasIteration := getModelIteration(id)
	if !hasIteration {
		return "", false
	}

	knownLatest, hasKnown := latest[family]
	if !hasKnown || !iteration.precedes(knownLatest.Iteration) {
		return "", false
	}

	return knownLatest.ID, true
}

const undrivableReason = "unsupported request shape"

type ignoredModel struct {
	Name   string
	Reason string
}

func listUsableModels(providerName string, models []agent.Model) []agent.Model {
	usable := make([]agent.Model, 0, len(models))

	for _, model := range models {
		if isDrivable(providerName, model.ID) && findUnselectableReason(providerName, model) == "" {
			usable = append(usable, model)
		}
	}

	return usable
}

func splitRecordableModels(providerName string, models []agent.Model) ([]agent.Model, []ignoredModel) {
	latest := findLatestModelIterations(listUsableModels(providerName, models))

	recordable := make([]agent.Model, 0, len(models))

	var ignoredModels []ignoredModel

	for _, model := range models {
		supersedingID, isSuperseded := findSupersedingModel(latest, model.ID)

		switch {
		case isSuperseded:
			ignoredModels = append(ignoredModels, buildIgnoredModel(model, "superseded by "+supersedingID))
		case !isDrivable(providerName, model.ID):
			ignoredModels = append(ignoredModels, buildIgnoredModel(model, undrivableReason))
		default:
			recordable = append(recordable, model)
		}
	}

	return recordable, ignoredModels
}

func findUnselectableReason(providerName string, model agent.Model) string {
	switch {
	case model.ID == "":
		return "unknown id"
	case len(model.EffortLevels) == 0 && !isEffortlessDrivable(providerName, model):
		return "unknown effort level"
	case model.MaxOutputTokens <= 0:
		return "unknown output limit"
	case !isWireKnown(providerName, model):
		return "unknown wire protocol"
	default:
		return ""
	}
}

func isWireKnown(providerName string, model agent.Model) bool {
	return providerName != OpencodeGoProvider || opencodego.Speaks(model.Wire)
}

const unnamedModelName = "(unnamed)"

func getModelName(model agent.Model) string {
	switch {
	case model.ID != "":
		return model.ID
	case model.Name != "":
		return model.Name
	default:
		return unnamedModelName
	}
}

func buildIgnoredModel(model agent.Model, reason string) ignoredModel {
	return ignoredModel{Name: getModelName(model), Reason: reason}
}

const (
	addedChange   = "added"
	removedChange = "removed"
)

type modelChange struct {
	Name   string
	Change string
	Reason string
}

func isEffortlessDrivable(providerName string, model agent.Model) bool {
	return model.IsEffortless && providerName == OpencodeGoProvider
}

func listModelChanges(providerName string, storedModels []agent.Model, models []agent.Model) []modelChange {
	var changes []modelChange

	for _, model := range models {
		if !holdsModel(storedModels, model.ID) {
			changes = append(changes, modelChange{
				Name:   getModelName(model),
				Change: addedChange,
				Reason: findUnselectableReason(providerName, model),
			})
		}
	}

	for _, model := range storedModels {
		if !holdsModel(models, model.ID) {
			changes = append(changes, modelChange{Name: getModelName(model), Change: removedChange})
		}
	}

	return changes
}

func holdsModel(models []agent.Model, id string) bool {
	return slices.ContainsFunc(models, func(model agent.Model) bool {
		return model.ID == id
	})
}

func listUnselectableModels(providerName string, models []agent.Model) []ignoredModel {
	var ignoredModels []ignoredModel

	for _, model := range models {
		if reason := findUnselectableReason(providerName, model); reason != "" {
			ignoredModels = append(ignoredModels, buildIgnoredModel(model, reason))
		}
	}

	return ignoredModels
}

func buildChoices(providerName string, models []agent.Model) []Choice {
	choices := make([]Choice, 0, len(models))

	for _, model := range models {
		if findUnselectableReason(providerName, model) != "" || !isDrivable(providerName, model.ID) {
			continue
		}

		choices = append(choices, Choice{
			Provider:            providerName,
			ID:                  model.ID,
			Name:                model.Name,
			EffortLevels:        model.EffortLevels,
			ContextWindowTokens: model.ContextWindowTokens,
			MaxOutputTokens:     model.MaxOutputTokens,
			Prices:              model.Prices,
			Wire:                model.Wire,
		})
	}

	return choices
}

func listAvailableModelChoices(cache modelCache) []Choice {
	var available []Choice

	for _, providerName := range ListProviderNames() {
		if listing, isFound := cache.Providers[providerName]; isFound {
			available = append(available, buildChoices(providerName, listing.Models)...)
		}
	}

	return available
}

type ProviderLister func(context.Context, string) ([]agent.Model, error)

type NoLoginError struct {
	Err error
}

func (self NoLoginError) Error() string {
	return self.Err.Error()
}

func (self NoLoginError) Unwrap() error {
	return self.Err
}

type Lineup struct {
	Choices          []Choice
	HasChangedModels bool
}

func Ensure(
	output io.Writer,
	endpoint string,
	path string,
	seenPath string,
	listProviderModels ProviderLister,
	isLoggedIn func(providerName string) bool,
) (Lineup, error) {
	cache := loadModelCache(path)
	if isCacheCurrent(cache, time.Now()) && !hasLoggedInSince(cache, isLoggedIn) {
		return Lineup{Choices: listAvailableModelChoices(cache)}, nil
	}

	_, _ = fmt.Fprintln(output, style.Subtle(refreshMessage))

	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()

	var reportedText bytes.Buffer

	reports, err := updateModels(ctx, &reportedText, endpoint, path, seenPath, listProviderModels, false)
	if err == nil {
		hasChangedModels := writeChangedModels(output, reports)

		return Lineup{Choices: ListChoices(path), HasChangedModels: hasChangedModels}, nil
	}

	_, _ = io.Copy(output, &reportedText)

	if len(cache.Providers) == 0 {
		return Lineup{}, err
	}

	_, _ = fmt.Fprintln(output, style.Change("model list not refreshed: %s", err))

	cache.CheckedAt = time.Now()

	return Lineup{Choices: listAvailableModelChoices(cache)}, saveModelCache(path, cache)
}

func hasLoggedInSince(cache modelCache, isLoggedIn func(providerName string) bool) bool {
	return slices.ContainsFunc(cache.ProvidersWithoutLogin, isLoggedIn)
}

func isCacheCurrent(cache modelCache, now time.Time) bool {
	if len(cache.Providers) == 0 || cache.CheckedAt.IsZero() {
		return false
	}

	checkedAt := cache.CheckedAt.In(now.Location())

	return !checkedAt.After(now) && checkedAt.Year() == now.Year() && checkedAt.YearDay() == now.YearDay()
}

func Update(
	output io.Writer,
	endpoint string,
	path string,
	seenPath string,
	listProviderModels ProviderLister,
	isShowingIgnored bool,
) error {
	ctx, cancel := context.WithTimeout(context.Background(), updateTimeout)
	defer cancel()

	_, err := updateModels(ctx, output, endpoint, path, seenPath, listProviderModels, isShowingIgnored)

	return err
}

func updateModels(
	ctx context.Context,
	output io.Writer,
	endpoint string,
	path string,
	seenPath string,
	listProviderModels ProviderLister,
	isShowingIgnored bool,
) ([]providerReport, error) {
	registry, err := modelsdev.Fetch(ctx, resolveRegistryAddress(endpoint), nil)
	if err != nil {
		_, _ = fmt.Fprintln(output, style.Failure("models.dev: %s", err))
		registry = modelsdev.Registry{}
	}

	cache := loadModelCache(path)
	cache.ProvidersWithoutLogin = nil

	writeHeadings(output)

	var describedCount int

	reports := make([]providerReport, 0, len(ListProviderNames()))
	listedByProvider := make(map[string][]agent.Model, len(ListProviderNames()))

	for _, providerName := range ListProviderNames() {
		registryName, registryFallbackName := registryNamesOf(providerName)
		registeredModels := registry.GetProvider(registryName)
		fallbackModels := registry.GetProvider(registryFallbackName)
		storedListing, isStored := cache.Providers[providerName]

		listedModels, source, why, listingError := describeProviderModels(
			ctx,
			providerName,
			registeredModels,
			fallbackModels,
			listProviderModels,
		)
		if errors.As(listingError, new(NoLoginError)) {
			cache.ProvidersWithoutLogin = append(cache.ProvidersWithoutLogin, providerName)
			delete(cache.Providers, providerName)
		}
		listedModels = makeModelsPlain(listedModels)
		listedByProvider[providerName] = listedModels

		models, ignoredModels := splitRecordableModels(providerName, listedModels)
		ignoredModels = append(ignoredModels, listUnselectableModels(providerName, models)...)

		report := providerReport{
			Provider:        providerName,
			Source:          source,
			ListedCount:     len(listedModels),
			SelectableCount: countPickable(providerName, models),
			IgnoredModels:   ignoredModels,
		}

		if len(models) == 0 {
			report.Why = formatNothingRecordedReason(why, ignoredModels)
		} else {
			report.IsRecorded = true
			report.Why = why
			if isStored {
				report.ChangedModels = listModelChanges(providerName, storedListing.Models, models)
			}
			cache.Providers[providerName] = cachedModels{
				FetchedAt: time.Now(),
				Source:    source,
				Models:    models,
			}
			describedCount++
		}

		reports = append(reports, report)
		writeProviderReport(output, report)
	}

	if err := recordSeenModels(seenPath, listedByProvider); err != nil {
		return reports, fmt.Errorf("record the models seen: %w", err)
	}

	writeChangedModels(output, reports)

	if isShowingIgnored {
		writeIgnoredModels(output, reports)
	}

	if describedCount == 0 {
		return reports, errors.New("no provider could be described")
	}

	cache.CheckedAt = time.Now()

	if err := saveModelCache(path, cache); err != nil {
		return reports, err
	}

	_, _ = fmt.Fprintln(output)
	_, _ = fmt.Fprintln(output, style.Subtle("Stored model list in ")+style.Normal(path))

	if !isShowingIgnored {
		writeIgnoredHint(output, reports)
	}

	return reports, nil
}

func countPickable(providerName string, models []agent.Model) int {
	var count int
	for _, model := range models {
		if findUnselectableReason(providerName, model) == "" {
			count++
		}
	}

	return count
}

func formatNothingRecordedReason(why string, ignoredModels []ignoredModel) string {
	if why != "" {
		return why
	}

	if len(ignoredModels) == 1 {
		return "the one model it offers is ignored"
	}

	return fmt.Sprintf("all %d models it offers are ignored", len(ignoredModels))
}

func describeProviderModels(
	ctx context.Context,
	providerName string,
	registeredModels map[string]agent.Model,
	fallbackModels map[string]agent.Model,
	listProviderModels ProviderLister,
) ([]agent.Model, string, string, error) {
	listedModels, err := listProviderModels(ctx, providerName)

	why := "the endpoint lists no models"
	if err != nil {
		why = err.Error()
	}

	if len(listedModels) > 0 {
		describingModels := withFallback(registeredModels, fallbackModels)
		if len(describingModels) == 0 {
			return listedModels, sourceEndpoint, "", nil
		}

		return supplement(providerName, listedModels, describingModels), sourceBoth, "", nil
	}

	if len(registeredModels) > 0 && !errors.As(err, new(NoLoginError)) {
		return fromRegistry(registeredModels), sourceRegistry, why, err
	}

	return nil, "", why, err
}
