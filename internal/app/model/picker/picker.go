package picker

import (
	"cmp"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/segment/fastMode"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/money"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/table"
	"crdx.org/oh/pkg/ui/width"
)

const (
	markWidth        = 2
	providerColumn   = 12
	nameColumn       = 28
	effortColumn     = 9
	contextColumn    = 7
	inputColumn      = 9
	outputColumn     = 9
	identifierColumn = 28
)

const (
	costGaps            = 6
	rateGaps            = 7
	shortenedIdentifier = 18
)

const providerTitle = "  " + tr.ProviderColumn

const (
	costRequestCount = 100
	costColumn       = 10
	costRoom         = markWidth + providerColumn + nameColumn + effortColumn +
		contextColumn + costColumn + shortenedIdentifier + costGaps*table.Gap
	rateRoom = markWidth + providerColumn + nameColumn + effortColumn + contextColumn +
		costColumn + inputColumn + outputColumn + identifierColumn + rateGaps*table.Gap
)

const (
	mediumCostFrom  = 1.0
	highCostFrom    = 5.0
	extremeCostFrom = 10.0
)

type Effort struct {
	Level  string
	IsFast bool
}

func (self Effort) String() string {
	if self.IsFast {
		return self.Level + " " + fastMode.FastMark
	}

	return self.Level
}

type Model struct {
	Provider            string
	ProviderID          string
	Name                string
	ID                  string
	EffortLevels        []Effort
	Effort              Effort
	ContextWindowTokens int
	Prices              *agent.TokenPrices
	IsIgnored           bool
}

func Choose(
	models []*Model,
	currency money.Currency,
	terminal *os.File,
	alternateScreen *menu.AlternateScreen,
) (*Model, error) {
	chosenIndex, err := alternateScreen.Choose(&modelList{models: models, currency: currency}, terminal)
	if err != nil {
		return nil, err
	}

	return models[chosenIndex], nil
}

func Print(output io.Writer, models []*Model, currency money.Currency, columns int) error {
	rows := modelList{models: models, currency: currency}
	if _, err := fmt.Fprintln(output, style.Column(rows.RenderColumnHeader(columns))); err != nil {
		return err
	}
	for index := range models {
		if _, err := fmt.Fprintln(output, rows.RenderRow(index, false, columns)); err != nil {
			return err
		}
	}
	return nil
}

type sortOrder int

const (
	providerOrder sortOrder = iota
	cheapestFirst
	dearestFirst
)

const (
	sortOrderCount = 3
	sortHelpRoom   = 100
)

type modelList struct {
	models   []*Model
	currency money.Currency
	order    sortOrder
}

func (self *modelList) CycleSort() {
	self.order = (self.order + 1) % sortOrderCount
}

func (self *modelList) Sort(indexes []int) {
	if self.order == providerOrder {
		return
	}

	slices.SortStableFunc(indexes, func(firstIndex, secondIndex int) int {
		first := self.models[firstIndex].Prices
		second := self.models[secondIndex].Prices
		isFirstKnown := first != nil
		isSecondKnown := second != nil
		switch {
		case isFirstKnown && !isSecondKnown:
			return -1
		case !isFirstKnown && isSecondKnown:
			return 1
		case !isFirstKnown:
			return 0
		}

		comparison := cmp.Compare(
			first.EstimateRequestCost(self.models[firstIndex].Effort.IsFast),
			second.EstimateRequestCost(self.models[secondIndex].Effort.IsFast),
		)
		if self.order == dearestFirst {
			return -comparison
		}

		return comparison
	})
}

func (self *modelList) Len() int { return len(self.models) }

func (self *modelList) IsChoosable(int) bool { return true }

func (self *modelList) ListKeyboardHelp(room int) []menu.Shortcut {
	if room < sortHelpRoom {
		return []menu.Shortcut{
			{Key: "s", Description: fmt.Sprintf(tr.ModelSortAction, self.formatSortLabel())},
			{Key: "enter", Description: tr.MenuChooseAction},
			{Key: "q", Description: tr.MenuQuitAction},
		}
	}

	return []menu.Shortcut{
		{Key: "↑↓", Description: tr.MenuMoveAction},
		{Key: "← →", Description: tr.ModelEffortAction},
		{Key: "s", Description: fmt.Sprintf(tr.ModelSortAction, self.formatSortLabel())},
		{Key: "enter", Description: tr.MenuChooseAction},
		{Key: "q", Description: tr.MenuQuitAction},
	}
}

func (self *modelList) GetText(index int) string {
	model := self.models[index]

	return strings.Join([]string{model.Provider, model.ProviderID, model.Name, model.ID}, " ")
}

func (self *modelList) Adjust(index int, direction int) {
	model := self.models[index]

	at := slices.Index(model.EffortLevels, model.Effort)
	if at < 0 {
		return
	}

	if wantedIndex := at + direction; wantedIndex >= 0 && wantedIndex < len(model.EffortLevels) {
		model.Effort = model.EffortLevels[wantedIndex]
	}
}

func (self *modelList) RenderColumnHeader(room int) string {
	return buildModelTable(self.order).RenderHeader(room)
}

func (self *modelList) RenderRow(index int, isChosen bool, room int) string {
	model := self.models[index]
	if model.IsIgnored {
		return style.Subtle.Over(renderModelRow(model, self.currency, isChosen, room))
	}

	return style.Answer.Over(renderModelRow(model, self.currency, isChosen, room))
}

func (self *modelList) formatSortLabel() string {
	switch self.order {
	case cheapestFirst:
		return tr.CheapestFirstOrder
	case dearestFirst:
		return tr.DearestFirstOrder
	case providerOrder:
		return tr.ProviderOrder
	}
	return tr.ProviderOrder
}

func buildModelTable(order sortOrder) *table.Table {
	title := tr.CostColumn
	switch order {
	case cheapestFirst:
		title += " ↑"
	case dearestFirst:
		title += " ↓"
	case providerOrder:
	}

	return table.New(
		table.Column{Title: providerTitle, Width: fitTitle(providerTitle, markWidth+providerColumn)},
		table.Column{Title: tr.ModelColumn, Width: fitTitle(tr.ModelColumn, nameColumn)},
		table.Column{Title: tr.EffortColumn, Width: fitTitle(tr.EffortColumn, effortColumn)},
		table.Column{Title: tr.ContextColumn, Width: fitTitle(tr.ContextColumn, contextColumn), Align: table.Right},
		table.Column{Title: title, Width: fitTitle(title, costColumn), Align: table.Right, MinRoom: costRoom},
		table.Column{Title: tr.InputColumn, Width: fitTitle(tr.InputColumn, inputColumn), Align: table.Right, MinRoom: rateRoom},
		table.Column{Title: tr.OutputColumn, Width: fitTitle(tr.OutputColumn, outputColumn), Align: table.Right, MinRoom: rateRoom},
		table.Column{Title: tr.IdentifierColumn, Width: fitTitle(tr.IdentifierColumn, identifierColumn), Style: style.Subtle},
	)
}

func fitTitle(title string, minimum int) int {
	return max(minimum, width.Of(title))
}

func renderModelRow(model *Model, currency money.Currency, isChosen bool, room int) string {
	return buildModelTable(providerOrder).RenderRow([]string{
		menu.RenderMark(isChosen) + " " + model.Provider,
		model.Name,
		strutil.OrDash(model.Effort.String()),
		formatContextWindow(model.ContextWindowTokens),
		formatEstimatedCost(model.Prices, model.Effort.IsFast, currency),
		formatPrice(model.Prices, model.Effort.IsFast, currency, getInputRate),
		formatPrice(model.Prices, model.Effort.IsFast, currency, getOutputRate),
		model.ID,
	}, room)
}

const unknownQuantity = "—"

func formatContextWindow(tokens int) string {
	if tokens <= 0 {
		return unknownQuantity
	}

	return util.FormatWholeThousands(tokens)
}

func formatEstimatedCost(prices *agent.TokenPrices, isFast bool, currency money.Currency) string {
	if prices == nil {
		return style.Subtle(unknownQuantity)
	}

	dollars := prices.EstimateRequestCost(isFast) * costRequestCount
	if dollars == 0 {
		return style.LowPrice(unknownQuantity)
	}

	return chooseCostStyle(dollars)(currency.FormatPrice(dollars))
}

func chooseCostStyle(dollars float64) style.Style {
	switch {
	case dollars >= extremeCostFrom:
		return style.WtfPrice
	case dollars >= highCostFrom:
		return style.HighPrice
	case dollars >= mediumCostFrom:
		return style.MediumPrice
	default:
		return style.LowPrice
	}
}

func getInputRate(rates agent.TokenRates) float64 {
	return rates.Input
}

func getOutputRate(rates agent.TokenRates) float64 {
	return rates.Output
}

func formatPrice(
	prices *agent.TokenPrices,
	isFast bool,
	currency money.Currency,
	rate func(agent.TokenRates) float64,
) string {
	if prices == nil {
		return unknownQuantity
	}

	return currency.FormatPrice(rate(prices.ForRequest(0, isFast)))
}
