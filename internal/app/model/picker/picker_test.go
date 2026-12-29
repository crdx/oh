package picker

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"

	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/golden"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/width"
)

func levels(names ...string) []Effort {
	ladder := make([]Effort, 0, len(names))
	for _, name := range names {
		ladder = append(ladder, Effort{Level: name})
	}

	return ladder
}

func fastLadder(names ...string) []Effort {
	ladder := make([]Effort, 0, len(names)*2)
	for _, name := range names {
		ladder = append(ladder, Effort{Level: name}, Effort{Level: name, IsFast: true})
	}

	return ladder
}

func availableModels() []*Model {
	return []*Model{
		{
			Provider:            "Anthropic",
			ProviderID:          "anthropic",
			Name:                "Sonnet 5",
			ID:                  "claude-sonnet-5",
			EffortLevels:        levels("none", "low", "medium", "high"),
			Effort:              Effort{Level: "medium"},
			ContextWindowTokens: 200000,
			Prices:              &agent.TokenPrices{Input: 3, Output: 15, CacheRead: 0.3, CacheWrite: 3.75},
		},
		{
			Provider:            "Codex",
			ProviderID:          "codex",
			Name:                "Codex 5.3",
			ID:                  "gpt-5.3-codex",
			EffortLevels:        fastLadder("low", "medium", "high", "xhigh"),
			Effort:              Effort{Level: "medium", IsFast: true},
			ContextWindowTokens: 272000,
			Prices:              &agent.TokenPrices{Input: 1.25, Output: 10, CacheRead: 0.125, FastMultiplier: 2},
		},
		{
			Provider:            "OpenCode Go",
			ProviderID:          "opencode-go",
			Name:                "DeepSeek Flash Vision Exp 4",
			ID:                  "deepseek-v4-flash-vision-exp",
			EffortLevels:        levels("low", "medium", "high"),
			Effort:              Effort{Level: "high"},
			ContextWindowTokens: 1000000,
			Prices: &agent.TokenPrices{
				Input: 0.075, Output: 0.3,
				LongPrompt: agent.LongPromptRates{AboveTokens: 100_000, Input: 0.375, Output: 1.5},
			},
		},
		{
			Provider:            "Anthropic",
			ProviderID:          "anthropic",
			Name:                "Opus 5",
			ID:                  "claude-opus-5",
			EffortLevels:        levels("low", "medium", "high"),
			Effort:              Effort{Level: "high"},
			ContextWindowTokens: 200000,
			Prices:              &agent.TokenPrices{Input: 15, Output: 75, CacheRead: 1.5, CacheWrite: 18.75},
		},
		{
			Provider:            "Codex",
			ProviderID:          "codex",
			Name:                "Sol Pro",
			ID:                  "gpt-5.3-sol-pro",
			EffortLevels:        levels("medium", "high"),
			Effort:              Effort{Level: "medium"},
			ContextWindowTokens: 272000,
			Prices:              &agent.TokenPrices{Input: 150, Output: 600},
		},
		{
			Provider:            "OpenCode Go",
			ProviderID:          "opencode-go",
			Name:                "MiniMax M3",
			ID:                  "minimax-m3",
			ContextWindowTokens: 1000000,
			Prices:              &agent.TokenPrices{Input: 0.3, Output: 1.2},
		},
		{
			Provider:            "OpenCode Go",
			ProviderID:          "opencode-go",
			Name:                "Step Preview Free 5",
			ID:                  "step-5-preview-free",
			EffortLevels:        levels("high"),
			Effort:              Effort{Level: "high"},
			ContextWindowTokens: 256000,
			Prices:              &agent.TokenPrices{},
		},
		{
			Provider:            "Ollama",
			ProviderID:          "ollama",
			Name:                "Qwen Coder 3 30B",
			ID:                  "qwen3-coder:30b",
			EffortLevels:        levels("medium"),
			Effort:              Effort{Level: "medium"},
			ContextWindowTokens: 0,
		},
	}
}

func TestEveryModelCanBeChosen(t *testing.T) {
	models := &modelList{models: availableModels()}

	for index := range models.Len() {
		if !models.IsChoosable(index) {
			t.Errorf("expected model %d to be available, got otherwise", index)
		}
	}
}

func TestTheEffortOfAModelIsSetOneStepAtATime(t *testing.T) {
	models := availableModels()
	list := &modelList{models: models}

	list.Adjust(1, 1)
	if models[1].Effort != (Effort{Level: "high"}) {
		t.Errorf("expected the step above a fast effort to be the next level, got %s", models[1].Effort)
	}

	list.Adjust(1, 1)
	if models[1].Effort != (Effort{Level: "high", IsFast: true}) {
		t.Errorf("expected fast mode to sit beside each level, got %s", models[1].Effort)
	}

	for range 9 {
		list.Adjust(1, 1)
	}
	if models[1].Effort != (Effort{Level: "xhigh", IsFast: true}) {
		t.Errorf("expected the effort to stop at the highest, got %s", models[1].Effort)
	}

	for range 9 {
		list.Adjust(1, -1)
	}
	if models[1].Effort != (Effort{Level: "low"}) {
		t.Errorf("expected the effort to stop at the lowest, got %s", models[1].Effort)
	}

	if models[0].Effort != (Effort{Level: "medium"}) {
		t.Errorf("expected the other models to keep their effort, got %s", models[0].Effort)
	}
}

func TestAnEffortTheModelDoesNotOfferIsLeftAlone(t *testing.T) {
	models := []*Model{{EffortLevels: levels("low", "high"), Effort: Effort{Level: "medium"}}}
	(&modelList{models: models}).Adjust(0, 1)

	if models[0].Effort != (Effort{Level: "medium"}) {
		t.Errorf("expected the effort to be left alone, got %s", models[0].Effort)
	}
}

func TestAModelTakingNoEffortHasNoEffortToSet(t *testing.T) {
	models := []*Model{{ID: "minimax-m3"}}

	for _, direction := range []int{1, -1} {
		(&modelList{models: models}).Adjust(0, direction)

		if models[0].Effort != (Effort{}) {
			t.Errorf("expected no effort to be set, got %q", models[0].Effort)
		}
	}
}

func TestAFastEffortIsWrittenWithTheFastMark(t *testing.T) {
	if got := (Effort{Level: "high"}).String(); got != "high" {
		t.Errorf("got %q", got)
	}

	if got := (Effort{Level: "none", IsFast: true}).String(); got != "none ⚡" {
		t.Errorf("got %q", got)
	}
}

func TestAContextWindowIsWrittenTheWayEveryTokenCountIs(t *testing.T) {
	cases := map[int]string{
		0:       "—",
		512:     "1K",
		64000:   "64K",
		272000:  "272K",
		1048576: "1M",
	}

	for count, want := range cases {
		if got := formatContextWindow(count); got != want {
			t.Errorf("formatContextWindow(%d) = %q, want %q", count, got, want)
		}
	}
}

func TestGoldenTheRowsOfTheModelPickerMatchTheGolden(t *testing.T) {
	models := &modelList{models: availableModels()}

	var output strings.Builder

	for i, room := range []int{150, 100, 80, 46} {
		if i > 0 {
			_, _ = fmt.Fprintln(&output)
		}
		_, _ = fmt.Fprintf(&output, "--- %d columns ---\n", room)
		_, _ = fmt.Fprintln(&output, models.RenderColumnHeader(room))
		for index, model := range models.models {
			_, _ = fmt.Fprintln(&output, renderModelRow(model, models.currency, index == 1, room))
		}
	}

	_, _ = fmt.Fprintf(&output, "\n--- %d columns in pounds ---\n", 150)
	pounds := money.In("GBP", 0.8)
	for index, model := range models.models {
		_, _ = fmt.Fprintln(&output, renderModelRow(model, pounds, index == 1, 150))
	}

	golden.Assert(t, "rows.golden", output.String())
}

func TestGoldenTheStaticModelListMatchesThePicker(t *testing.T) {
	var plain strings.Builder
	for index, columns := range []int{0, 100, 46} {
		if index > 0 {
			_, _ = fmt.Fprintln(&plain)
		}
		_, _ = fmt.Fprintf(&plain, "--- %d columns ---\n", columns)
		var listing strings.Builder
		restore := style.Init(&listing)
		err := Print(&listing, availableModels(), money.BuildDollar(), columns)
		restore()
		if err != nil {
			t.Fatal(err)
		}
		plain.WriteString(listing.String())
	}
	golden.Assert(t, "static-list.golden", plain.String())

	var coloured strings.Builder
	for index, columns := range []int{150, 100, 46} {
		if index > 0 {
			_, _ = fmt.Fprintln(&coloured)
		}
		_, _ = fmt.Fprintf(&coloured, "--- %d columns ---\n", columns)
		var listing strings.Builder
		if err := Print(&listing, availableModels(), money.BuildDollar(), columns); err != nil {
			t.Fatal(err)
		}
		coloured.WriteString(listing.String())
	}
	golden.Assert(t, "static-list.ansi", coloured.String())
}

func TestCostSortingUsesUnroundedEstimatesAndLeavesUnknownPricesLast(t *testing.T) {
	rows := &modelList{models: []*Model{
		{Prices: &agent.TokenPrices{Input: 1, Output: 10, CacheRead: 0.5}},
		{Prices: &agent.TokenPrices{Input: 2, Output: 10, CacheRead: 0.1}},
		{},
		{Prices: &agent.TokenPrices{}},
		{Prices: &agent.TokenPrices{Input: 0.002}},
		{Prices: &agent.TokenPrices{Input: 0.001}},
		{Prices: &agent.TokenPrices{Input: 2, Output: 10, CacheRead: 0.1}},
	}}
	for _, want := range [][]int{
		{3, 5, 4, 1, 6, 0, 2},
		{0, 1, 6, 4, 5, 3, 2},
		{0, 1, 2, 3, 4, 5, 6},
	} {
		rows.CycleSort()
		indexes := []int{0, 1, 2, 3, 4, 5, 6}
		rows.Sort(indexes)
		if !slices.Equal(indexes, want) {
			t.Errorf("order %d: got %v, want %v", rows.order, indexes, want)
		}
	}
}

func TestTheStaticListKeepsTheProviderOrder(t *testing.T) {
	models := availableModels()
	var listing strings.Builder
	if err := Print(&listing, models, money.BuildDollar(), 0); err != nil {
		t.Fatal(err)
	}
	previous := -1
	for _, model := range models {
		position := strings.Index(listing.String(), model.ID)
		if position <= previous {
			t.Fatalf("%s is out of the provider order:\n%s", model.ID, listing.String())
		}
		previous = position
	}
}

func TestGoldenEveryCostSortOrderFitsThePicker(t *testing.T) {
	var output strings.Builder
	for _, room := range []int{150, 100, 80} {
		for _, query := range []string{"", "opencode", "no matching model"} {
			rows := &modelList{models: availableModels()}
			for range sortOrderCount {
				fmt.Fprintf(&output, "=== %d columns, %s, filter %q ===\n", room, rows.formatSortLabel(), query)
				output.WriteString(strutil.ShowEscapes(menu.Paint(rows, room, 12, 0, query)))
				output.WriteByte('\n')
				rows.CycleSort()
			}
		}
	}
	golden.Assert(t, "sort.ansi", output.String())
}

func TestGoldenTheCostColumnAppearsOnlyWhenItFits(t *testing.T) {
	var output strings.Builder
	for _, room := range []int{costRoom - 1, costRoom, rateRoom - 1, rateRoom} {
		fmt.Fprintf(&output, "--- %d columns ---\n", room)
		if err := Print(&output, availableModels(), money.BuildDollar(), room); err != nil {
			t.Fatal(err)
		}
	}
	golden.Assert(t, "cost-widths.ansi", output.String())
}

func TestTheStaticModelListReportsWriterFailures(t *testing.T) {
	if err := Print(failingWriter{}, availableModels(), money.BuildDollar(), 0); err == nil {
		t.Error("expected a writer failure")
	}
}

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("writer failed")
}

func TestGoldenWhatTheModelPickerPaintsMatchesTheGolden(t *testing.T) {
	frames := []struct {
		name   string
		room   int
		height int
		cursor int
		query  string
	}{
		{name: "a wide terminal, with the columns kept to the left", room: 150, height: 24, cursor: 0},
		{name: "a terminal the columns fill exactly", room: 80, height: 24, cursor: 1},
		{name: "no room for every row, so the list is scrolled to the cursor", room: 80, height: 3, cursor: 2},
		{name: "a narrow terminal, with the columns clipped", room: 46, height: 24, cursor: 0},
		{name: "a filter narrowing the list to one provider", room: 80, height: 24, cursor: 0, query: "opencode"},
		{name: "a filter no model answers to", room: 80, height: 24, cursor: 0, query: "gemini"},
	}

	var output strings.Builder

	for _, frame := range frames {
		fmt.Fprintf(&output, "=== %s ===\n%s\n", frame.name, strutil.ShowEscapes(
			menu.Paint(
				&modelList{models: availableModels()},
				frame.room,
				frame.height,
				frame.cursor,
				frame.query,
			),
		))
	}

	golden.Assert(t, "painted.ansi", output.String())
}

func TestTheCostColumnFitsSmallEstimatesInEveryCurrency(t *testing.T) {
	for _, currency := range []money.Currency{money.BuildDollar(), money.In("CHF", 1)} {
		prices := &agent.TokenPrices{Input: 0.001}
		if got := width.Of(formatEstimatedCost(prices, false, currency)); got > costColumn {
			t.Errorf("the estimate needs %d cells, but the column holds %d", got, costColumn)
		}
	}
}

func TestCostColoursUseFixedDollarBoundaries(t *testing.T) {
	for _, test := range []struct {
		dollars float64
		want    style.Style
	}{
		{dollars: 0, want: style.LowPrice},
		{dollars: math.Nextafter(1, 0), want: style.LowPrice},
		{dollars: 1, want: style.MediumPrice},
		{dollars: math.Nextafter(5, 0), want: style.MediumPrice},
		{dollars: 5, want: style.HighPrice},
		{dollars: math.Nextafter(10, 0), want: style.HighPrice},
		{dollars: 10, want: style.WtfPrice},
		{dollars: 100, want: style.WtfPrice},
	} {
		if got := chooseCostStyle(test.dollars)("cost"); got != test.want("cost") {
			t.Errorf("cost %v: got %q, want %q", test.dollars, got, test.want("cost"))
		}
	}
}

func TestCurrencyConversionNeverChangesTheCostColour(t *testing.T) {
	prices := &agent.TokenPrices{Input: 1, Output: 1, CacheRead: 0.1, CacheWrite: 1}
	dollars := prices.EstimateRequestCost(false) * costRequestCount
	for _, currency := range []money.Currency{
		money.BuildDollar(),
		money.In("GBP", 0.1),
		money.In("JPY", 200),
	} {
		want := style.MediumPrice(currency.FormatPrice(dollars))
		if got := formatEstimatedCost(prices, false, currency); got != want {
			t.Errorf("currency %s: got %q, want %q", currency.Code, got, want)
		}
	}
}

func TestAnUnknownCostIsADashRatherThanAnEstimate(t *testing.T) {
	if got := formatEstimatedCost(nil, false, money.BuildDollar()); got != style.Subtle(unknownQuantity) {
		t.Errorf("got %q, want a dash", got)
	}
}

func TestFreeModelsShowAGreenDashInEveryCurrency(t *testing.T) {
	prices := &agent.TokenPrices{}
	for _, currency := range []money.Currency{
		money.BuildDollar(),
		money.In("GBP", 0.8),
		money.In("JPY", 200),
	} {
		if got := formatEstimatedCost(prices, false, currency); got != style.LowPrice("—") {
			t.Errorf("currency %s: got %q, want a green em dash", currency.Code, got)
		}
	}
}

func TestFreeModelsKeepZeroInTheTokenPriceColumns(t *testing.T) {
	prices := &agent.TokenPrices{}
	pounds := money.In("GBP", 0.8)
	for name, got := range map[string]string{
		"input":  formatPrice(prices, false, pounds, getInputRate),
		"output": formatPrice(prices, false, pounds, getOutputRate),
	} {
		if style.Strip(got) != "£0.00" {
			t.Errorf("%s: got %q, want £0.00", name, got)
		}
	}
}

func TestEveryModelPriceColumnStopsAtTwoDecimalPlaces(t *testing.T) {
	prices := &agent.TokenPrices{Input: 0.01, Output: 0.02, CacheRead: 0.001}
	pounds := money.In("GBP", 0.8)
	if got := style.Strip(formatEstimatedCost(prices, false, pounds)); got != "£0.02" {
		t.Errorf("estimated cost: got %q, want £0.02", got)
	}
	if got := formatPrice(prices, false, pounds, getInputRate); got != "<£0.01" {
		t.Errorf("input: got %q, want <£0.01", got)
	}
	if got := formatPrice(prices, false, pounds, getOutputRate); got != "£0.02" {
		t.Errorf("output: got %q, want £0.02", got)
	}

	prices.Input = 1.25
	if got := formatPrice(prices, false, money.BuildDollar(), getInputRate); got != "$1.25" {
		t.Errorf("input: got %q, want $1.25", got)
	}
}

func TestCheapModelsHaveDistinctHundredRequestEstimates(t *testing.T) {
	for _, test := range []struct {
		prices agent.TokenPrices
		want   string
	}{
		{prices: agent.TokenPrices{Input: 0.01, Output: 0.02, CacheRead: 0.001}, want: "£0.02"},
		{prices: agent.TokenPrices{Input: 0.02, Output: 0.04, CacheRead: 0.002}, want: "£0.03"},
	} {
		if got := style.Strip(formatEstimatedCost(&test.prices, false, money.In("GBP", 0.8))); got != test.want {
			t.Errorf("got %q, want %q", got, test.want)
		}
	}
}

func TestFastModeRaisesEveryPriceInTheRow(t *testing.T) {
	prices := &agent.TokenPrices{Input: 1.25, Output: 10, CacheRead: 0.125, FastMultiplier: 2}
	dollars := money.BuildDollar()
	for _, test := range []struct {
		isFast                    bool
		wantCost, wantIn, wantOut string
	}{
		{isFast: false, wantCost: "$3.01", wantIn: "$1.25", wantOut: "$10.00"},
		{isFast: true, wantCost: "$6.03", wantIn: "$2.50", wantOut: "$20.00"},
	} {
		cost := style.Strip(formatEstimatedCost(prices, test.isFast, dollars))
		input := formatPrice(prices, test.isFast, dollars, getInputRate)
		output := formatPrice(prices, test.isFast, dollars, getOutputRate)
		if cost != test.wantCost || input != test.wantIn || output != test.wantOut {
			t.Errorf("fast %t: got %s, %s and %s, want %s, %s and %s",
				test.isFast, cost, input, output, test.wantCost, test.wantIn, test.wantOut)
		}
	}
}

func TestTheEstimateIsChargedAsALongPromptWhereItsPromptIsOne(t *testing.T) {
	prices := &agent.TokenPrices{
		Input: 1, Output: 5,
		LongPrompt: agent.LongPromptRates{AboveTokens: 100_000, Input: 5, Output: 25},
	}
	short := &agent.TokenPrices{Input: 1, Output: 5}
	if got, want := prices.EstimateRequestCost(false), 5*short.EstimateRequestCost(false); math.Abs(got-want) > 1e-12 {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestTheCostColumnEstimatesOneHundredRequestsInTheChosenCurrency(t *testing.T) {
	prices := &agent.TokenPrices{Input: 1.25, Output: 10, CacheRead: 0.125}
	if got := style.Strip(formatEstimatedCost(prices, false, money.BuildDollar())); got != "$3.01" {
		t.Errorf("got %q", got)
	}
	if got := style.Strip(formatEstimatedCost(prices, false, money.In("GBP", 0.8))); got != "£2.41" {
		t.Errorf("got %q", got)
	}
}
