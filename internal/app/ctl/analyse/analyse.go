package analyse

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"crdx.org/duckopt/v2"

	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/ctl/console"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"
)

const Usage = `oh --ctl analyse — analyse stored sessions

Usage:
    $0 --ctl analyse [options] [<session>...]

Options:
    -e, --expand    Expand each provider into its models
    -j, --json      Write the analysis as JSON
    -h, --help      Show this help
`

const journalTranscriptName = "session.jsonl"

type inputOpts struct {
	IsControlling bool     `docopt:"--ctl"`
	Analyse       bool     `docopt:"analyse"`
	Expand        bool     `docopt:"--expand"`
	JSON          bool     `docopt:"--json"`
	Sessions      []string `docopt:"<session>"`
}

type Analysis struct {
	PromptCache      PromptCacheAnalysis `json:"promptCache"`
	Models           ModelAnalysis       `json:"models"`
	Activity         ActivityAnalysis    `json:"activity"`
	Faults           FaultAnalysis       `json:"faults"`
	Tools            ToolAnalysis        `json:"tools"`
	Sessions         []SessionStatistics `json:"sessions,omitempty"`
	SkippedSessions  int                 `json:"skippedSessions"`
	MissingSubagents int                 `json:"missingSubagents,omitempty"`
}

type PromptCacheAnalysis struct {
	Providers []CacheStatistics `json:"providers"`
	Models    []CacheStatistics `json:"models"`
	Total     CacheStatistics   `json:"total"`
}

type ModelAnalysis struct {
	Providers      []ModelStatistics `json:"providers"`
	Models         []ModelStatistics `json:"models"`
	Total          ModelStatistics   `json:"total"`
	UnpricedModels int               `json:"unpricedModels"`
}

type ActivityAnalysis struct {
	Providers []ActivityStatistics `json:"providers"`
	Models    []ActivityStatistics `json:"models"`
	Total     ActivityStatistics   `json:"total"`
}

type FaultAnalysis struct {
	Providers []FaultStatistics `json:"providers"`
	Models    []FaultStatistics `json:"models"`
	Total     FaultStatistics   `json:"total"`
}

type ToolAnalysis struct {
	Tools []ToolStatistics `json:"tools"`
	Total ToolStatistics   `json:"total"`
}

const analysisCacheFormat = 10

type analysisCache struct {
	Format   int                      `json:"format"`
	Sessions map[string]cachedSession `json:"sessions"`
}

type cachedSession struct {
	JournalSize       int64             `json:"journalSize"`
	JournalModifiedAt int64             `json:"journalModifiedAt"`
	Subagents         string            `json:"subagents"`
	IsWhole           bool              `json:"isWhole"`
	Statistics        SessionStatistics `json:"statistics"`
}

type Settings struct {
	SessionsDir    string
	CachePath      string
	ModelCachePath string
	Currency       money.Currency
	Names          []string
	IsByModel      bool
	IsJSON         bool
}

func Run() error {
	options := duckopt.MustBind[inputOpts](Usage, "$0")

	return run(Settings{
		SessionsDir:    location.GetSessionsDir(),
		CachePath:      location.GetAnalysisCachePath(),
		ModelCachePath: location.GetModelCachePath(),
		Currency:       readCurrency(),
		Names:          options.Sessions,
		IsByModel:      options.Expand,
		IsJSON:         options.JSON,
	}, console.BuildStandard())
}

func readCurrency() money.Currency {
	settings, err := config.Load(location.GetConfigFile())
	if err != nil {
		return money.BuildDollar()
	}

	code := strings.ToUpper(strings.TrimSpace(settings.Ui.Currency))
	if code == "" || code == money.DollarCode {
		return money.BuildDollar()
	}

	return money.Load(location.GetExchangeRateCachePath(), code)
}

func run(settings Settings, output console.Output) error {
	selectedNames, err := selectNames(settings.SessionsDir, settings.Names)
	if err != nil {
		return err
	}

	sessions, skippedCount, err := readSessions(settings.SessionsDir, settings.CachePath, selectedNames)
	if err != nil {
		return err
	}

	analysis := aggregate(sessions, readPricebook(settings.ModelCachePath))
	analysis.SkippedSessions = skippedCount

	if settings.IsJSON {
		return writeJSON(analysis, output.Screen)
	}

	return writeText(analysis, presentation{
		currency:     settings.Currency,
		isPerSession: len(settings.Names) > 0,
		isByModel:    settings.IsByModel,
	}, output.Screen)
}

func selectNames(directory string, requestedNames []string) ([]string, error) {
	storedNames, err := session.ListStoredNames(directory)
	if err != nil {
		return nil, err
	}

	if len(requestedNames) == 0 {
		return storedNames, nil
	}

	for _, name := range requestedNames {
		if !slices.Contains(storedNames, name) {
			return nil, fmt.Errorf(tr.NoStoredSessionNamed, name)
		}
		if _, err := session.ReadHeadSummary(directory, name); err != nil {
			return nil, fmt.Errorf(tr.NoStoredSessionNamed, name)
		}
	}

	return requestedNames, nil
}

type analysisJob struct {
	name             string
	cachedStatistics cachedSession
	hasCached        bool
}

type sessionAnalysis struct {
	name             string
	statistics       SessionStatistics
	cachedStatistics cachedSession
	err              error
	hasCached        bool
	isWhole          bool
	ignore           bool
}

func readSessions(directory string, cachePath string, names []string) ([]SessionStatistics, int, error) {
	cache := readAnalysisCache(cachePath)
	jobs := make(chan analysisJob, len(names))
	results := make(chan sessionAnalysis)
	var workers sync.WaitGroup

	for _, name := range names {
		cachedStatistics, hasCached := cache.Sessions[name]
		jobs <- analysisJob{name: name, cachedStatistics: cachedStatistics, hasCached: hasCached}
	}
	close(jobs)

	for range min(runtime.GOMAXPROCS(0), len(names)) {
		workers.Go(func() {
			for job := range jobs {
				result := analyseSessionWithCache(directory, job.name, job.cachedStatistics, job.hasCached)
				result.name = job.name
				results <- result
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()

	sessions := make([]SessionStatistics, 0, len(names))
	skippedCount := 0
	isCacheChanged := false
	var firstError error
	for result := range results {
		if result.err != nil {
			if firstError == nil {
				firstError = result.err
			}
			continue
		}
		if result.ignore {
			continue
		}
		if result.hasCached {
			cache.Sessions[result.name] = result.cachedStatistics
			isCacheChanged = true
		}
		if !result.isWhole {
			skippedCount++
			continue
		}
		statistics := result.statistics
		statistics.Name = result.name
		sessions = append(sessions, statistics)
	}
	if firstError != nil {
		return nil, 0, firstError
	}
	if isCacheChanged {
		_ = writeAnalysisCache(cachePath, cache)
	}

	slices.SortFunc(sessions, func(first SessionStatistics, second SessionStatistics) int {
		return strings.Compare(first.Name, second.Name)
	})

	return sessions, skippedCount, nil
}

func aggregate(sessions []SessionStatistics, prices pricebook) Analysis {
	cacheByProvider := map[string]*CacheStatistics{}
	cacheByModel := map[string]*CacheStatistics{}
	activityByProvider := map[string]*ActivityStatistics{}
	activityByModel := map[string]*ActivityStatistics{}
	faultsByProvider := map[string]*FaultStatistics{}
	faultsByModel := map[string]*FaultStatistics{}
	spendByProvider := map[string]*ModelStatistics{}
	modelsByName := map[string]*ModelStatistics{}
	toolsByName := map[string]*ToolStatistics{}

	analysis := Analysis{Sessions: sessions}

	include := func(statistics *SessionStatistics) {
		statistics.Spend, statistics.IsPriced = prices.charge(*statistics)

		if statistics.Cache.Requests > 0 {
			gather(cacheByProvider, statistics.Provider, statistics.Cache, func(into *CacheStatistics) {
				into.Provider = statistics.Provider
			})
			gather(cacheByModel, formatPriceKey(statistics.Provider, statistics.Model), statistics.Cache,
				func(into *CacheStatistics) {
					into.Provider = statistics.Provider
					into.Model = statistics.Model
				})
		}
		if statistics.Activity != (ActivityStatistics{}) {
			gather(activityByProvider, statistics.Provider, statistics.Activity, func(into *ActivityStatistics) {
				into.Provider = statistics.Provider
			})
			gather(activityByModel, formatPriceKey(statistics.Provider, statistics.Model), statistics.Activity,
				func(into *ActivityStatistics) {
					into.Provider = statistics.Provider
					into.Model = statistics.Model
				})
		}
		if statistics.Faults != (FaultStatistics{}) {
			gather(faultsByProvider, statistics.Provider, statistics.Faults, func(into *FaultStatistics) {
				into.Provider = statistics.Provider
			})
			gather(faultsByModel, formatPriceKey(statistics.Provider, statistics.Model), statistics.Faults,
				func(into *FaultStatistics) {
					into.Provider = statistics.Provider
					into.Model = statistics.Model
				})
		}

		modelStatistics := buildModelStatistics(*statistics)
		gather(spendByProvider, statistics.Provider, modelStatistics, func(into *ModelStatistics) {
			into.Provider = modelStatistics.Provider
		})
		gather(modelsByName, formatPriceKey(statistics.Provider, statistics.Model), modelStatistics,
			func(into *ModelStatistics) {
				into.Provider = modelStatistics.Provider
				into.Model = modelStatistics.Model
			})

		for _, toolStatistics := range statistics.Tools {
			gather(toolsByName, toolStatistics.Name, toolStatistics, func(into *ToolStatistics) {
				into.Name = toolStatistics.Name
			})
		}
	}

	for index := range sessions {
		statistics := &sessions[index]
		include(statistics)
		for childIndex := range statistics.Subagents {
			include(&statistics.Subagents[childIndex])
		}
		analysis.MissingSubagents += statistics.MissingSubagents
	}

	analysis.PromptCache.Providers = collect(cacheByProvider, func(first CacheStatistics, second CacheStatistics) int {
		return strings.Compare(first.Provider, second.Provider)
	})
	analysis.PromptCache.Models = collect(cacheByModel, func(first CacheStatistics, second CacheStatistics) int {
		return strings.Compare(formatPriceKey(first.Provider, first.Model), formatPriceKey(second.Provider, second.Model))
	})
	analysis.Activity.Providers = collect(
		activityByProvider,
		func(first ActivityStatistics, second ActivityStatistics) int {
			return strings.Compare(first.Provider, second.Provider)
		},
	)
	analysis.Activity.Models = collect(
		activityByModel,
		func(first ActivityStatistics, second ActivityStatistics) int {
			return strings.Compare(formatPriceKey(first.Provider, first.Model), formatPriceKey(second.Provider, second.Model))
		},
	)
	analysis.Faults.Providers = collect(faultsByProvider, func(first FaultStatistics, second FaultStatistics) int {
		return strings.Compare(first.Provider, second.Provider)
	})
	analysis.Faults.Models = collect(faultsByModel, func(first FaultStatistics, second FaultStatistics) int {
		return strings.Compare(formatPriceKey(first.Provider, first.Model), formatPriceKey(second.Provider, second.Model))
	})
	analysis.Models.Providers = collect(spendByProvider, func(first ModelStatistics, second ModelStatistics) int {
		return strings.Compare(first.Provider, second.Provider)
	})
	analysis.Models.Models = collect(modelsByName, func(first ModelStatistics, second ModelStatistics) int {
		return strings.Compare(formatPriceKey(first.Provider, first.Model), formatPriceKey(second.Provider, second.Model))
	})
	analysis.Tools.Tools = collect(toolsByName, func(first ToolStatistics, second ToolStatistics) int {
		if first.Calls != second.Calls {
			return second.Calls - first.Calls
		}
		return strings.Compare(first.Name, second.Name)
	})

	for _, statistics := range analysis.PromptCache.Providers {
		analysis.PromptCache.Total.add(statistics)
	}
	for _, statistics := range analysis.Activity.Providers {
		analysis.Activity.Total.add(statistics)
	}
	for _, statistics := range analysis.Faults.Providers {
		analysis.Faults.Total.add(statistics)
	}
	for _, statistics := range analysis.Models.Models {
		analysis.Models.Total.add(statistics)
		if !statistics.IsPriced {
			analysis.Models.UnpricedModels++
		}
	}
	for _, statistics := range analysis.Tools.Tools {
		analysis.Tools.Total.add(statistics)
	}

	return analysis
}

type summable[Statistics any] interface {
	*Statistics
	add(statisticsToAdd Statistics)
}

func gather[Statistics any, Sum summable[Statistics]](
	groups map[string]Sum,
	key string,
	statistics Statistics,
	name func(Sum),
) {
	sum, isKnown := groups[key]
	if !isKnown {
		sum = Sum(new(Statistics))
		name(sum)
		groups[key] = sum
	}

	sum.add(statistics)
}

func collect[Statistics any](
	groups map[string]*Statistics,
	compare func(Statistics, Statistics) int,
) []Statistics {
	collection := make([]Statistics, 0, len(groups))
	for _, statistics := range groups {
		collection = append(collection, *statistics)
	}
	slices.SortFunc(collection, compare)

	return collection
}

func buildModelStatistics(statistics SessionStatistics) ModelStatistics {
	return ModelStatistics{
		Provider:      statistics.Provider,
		Model:         statistics.Model,
		Sessions:      statistics.Activity.Sessions,
		Requests:      statistics.Cache.Requests,
		InputTokens:   statistics.Cache.InputTokens,
		CachedTokens:  statistics.Cache.CachedTokens,
		WrittenTokens: statistics.Cache.WrittenTokens,
		OutputTokens:  statistics.Cache.OutputTokens,
		Spend:         statistics.Spend,
		IsPriced:      statistics.IsPriced,
	}
}

type pricebook map[string]agent.TokenPrices

func formatPriceKey(providerName string, modelName string) string {
	return providerName + "/" + modelName
}

func readPricebook(path string) pricebook {
	prices := pricebook{}
	if path == "" {
		return prices
	}

	for _, pricedModel := range model.ListPrices(path) {
		prices[formatPriceKey(pricedModel.Provider, pricedModel.ID)] = pricedModel.Prices
	}

	return prices
}

func (self pricebook) charge(statistics SessionStatistics) (float64, bool) {
	prices, isPriced := self[formatPriceKey(statistics.Provider, statistics.Model)]
	if !isPriced {
		return 0, false
	}

	return metrics.Spend(prices, agent.Usage{
		InputTokens:  int(statistics.Cache.InputTokens),
		OutputTokens: int(statistics.Cache.OutputTokens),
		Cache: &agent.CacheUsage{
			ReadTokens:      int(statistics.Cache.CachedTokens),
			WriteTokens:     int(statistics.Cache.WrittenTokens),
			HourWriteTokens: int(statistics.Cache.HourWrittenTokens),
		},
	}), true
}

type sessionFiles struct {
	journalSize       int64
	journalModifiedAt int64
	subagents         string
}

func openSession(directory string, name string) (sessionFiles, error) {
	sessionRoot, err := os.OpenRoot(session.BuildDir(directory, name))
	if err != nil {
		return sessionFiles{}, err
	}
	defer func() { _ = sessionRoot.Close() }()

	journalInfo, err := sessionRoot.Stat(journalTranscriptName)
	if err != nil {
		return sessionFiles{}, err
	}

	return sessionFiles{
		journalSize:       journalInfo.Size(),
		journalModifiedAt: journalInfo.ModTime().UnixNano(),
		subagents:         fingerprintSubagents(sessionRoot),
	}, nil
}

func fingerprintSubagents(sessionRoot *os.Root) string {
	entries, err := fs.ReadDir(sessionRoot.FS(), session.ChildrenDirectoryName)
	if err != nil {
		return ""
	}
	var fingerprint strings.Builder
	for _, entry := range entries {
		info, err := sessionRoot.Stat(filepath.Join(session.ChildrenDirectoryName, entry.Name(), journalTranscriptName))
		if err != nil {
			continue
		}
		fmt.Fprintf(&fingerprint, "%s:%d:%d;", entry.Name(), info.Size(), info.ModTime().UnixNano())
	}
	return fingerprint.String()
}

func analyseSessionWithCache(
	directory string,
	name string,
	cachedStatistics cachedSession,
	hasCached bool,
) sessionAnalysis {
	files, err := openSession(directory, name)
	if err != nil {
		if _, headError := session.ReadHeadSummary(directory, name); headError != nil {
			return sessionAnalysis{ignore: true}
		}
		return sessionAnalysis{err: fmt.Errorf("%s: %w", fmt.Sprintf(tr.FileReadFailure, name), err)}
	}

	if hasCached && cachedStatistics.matches(files) {
		return sessionAnalysis{statistics: cachedStatistics.Statistics, isWhole: cachedStatistics.IsWhole}
	}
	if _, err := session.ReadHeadSummary(directory, name); err != nil {
		return sessionAnalysis{ignore: true}
	}

	statistics, isWhole, err := analyseFamily(directory, name)
	if err != nil {
		return sessionAnalysis{err: err}
	}

	return buildCachedAnalysis(statistics, isWhole, files)
}

func (self cachedSession) matches(files sessionFiles) bool {
	return self.JournalSize == files.journalSize &&
		self.JournalModifiedAt == files.journalModifiedAt &&
		self.Subagents == files.subagents
}

func buildCachedAnalysis(statistics SessionStatistics, isWhole bool, files sessionFiles) sessionAnalysis {
	return sessionAnalysis{
		statistics: statistics,
		isWhole:    isWhole,
		cachedStatistics: cachedSession{
			JournalSize:       files.journalSize,
			JournalModifiedAt: files.journalModifiedAt,
			Subagents:         files.subagents,
			IsWhole:           isWhole,
			Statistics:        statistics,
		},
		hasCached: true,
	}
}

func readAnalysisCache(path string) analysisCache {
	freshCache := analysisCache{Format: analysisCacheFormat, Sessions: map[string]cachedSession{}}
	if path == "" {
		return freshCache
	}

	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return freshCache
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.Base(path))
	if err != nil {
		return freshCache
	}

	var readCache analysisCache
	if json.Unmarshal(data, &readCache) != nil || readCache.Format != analysisCacheFormat || readCache.Sessions == nil {
		return freshCache
	}
	return readCache
}

func writeAnalysisCache(path string, cache analysisCache) error {
	if path == "" {
		return nil
	}
	data, err := json.Marshal(cache)
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	name := filepath.Base(path)
	temporaryName := fmt.Sprintf("%s.%d.tmp", name, os.Getpid())
	if err := root.WriteFile(temporaryName, data, 0o600); err != nil {
		return err
	}
	defer func() { _ = root.Remove(temporaryName) }()
	return root.Rename(temporaryName, name)
}
