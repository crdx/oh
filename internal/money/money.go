package money

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

const (
	DollarCode   = "USD"
	dollarSymbol = "$"

	belowMark      = "<"
	smallAmount    = 0.01
	smallestAmount = 0.0001
	moneyPlaces    = 2
	fractionPlaces = 4

	wholeAmount    = 1000
	groupSeparator = ','
	groupDigits    = 3
)

var symbols = map[string]string{
	"AUD": "A$",
	"BRL": "R$",
	"CAD": "C$",
	"CHF": "CHF ",
	"CNY": "CN¥",
	"CZK": "Kč",
	"DKK": "kr",
	"EUR": "€",
	"GBP": "£",
	"HKD": "HK$",
	"ILS": "₪",
	"INR": "₹",
	"JPY": "¥",
	"KRW": "₩",
	"MXN": "Mex$",
	"NOK": "kr",
	"NZD": "NZ$",
	"PLN": "zł",
	"SEK": "kr",
	"SGD": "S$",
	"TRY": "₺",
	"USD": dollarSymbol,
	"ZAR": "R",
}

type Currency struct {
	Code   string
	Symbol string
	Rate   float64
}

func BuildDollar() Currency {
	return Currency{Code: DollarCode, Symbol: dollarSymbol, Rate: 1}
}

func In(code string, rate float64) Currency {
	if code == "" || code == DollarCode || rate <= 0 {
		return BuildDollar()
	}

	symbol, isNamed := symbols[code]
	if !isNamed {
		symbol = code + " "
	}

	return Currency{Code: code, Symbol: symbol, Rate: rate}
}

func (self Currency) Format(dollars float64) string {
	symbol, amount := self.convert(dollars)

	switch {
	case amount <= 0:
		return symbol + fmt.Sprintf("%.*f", moneyPlaces, 0.0)
	case amount < smallestAmount:
		return belowMark + symbol + fmt.Sprintf("%.*f", fractionPlaces, smallestAmount)
	case amount < smallAmount:
		return symbol + formatPlaces(amount, fractionPlaces)
	default:
		return symbol + formatPlaces(amount, moneyPlaces)
	}
}

func (self Currency) FormatPrice(dollars float64) string {
	symbol, amount := self.convert(dollars)

	if amount > 0 && amount < smallAmount {
		return belowMark + symbol + formatPlaces(smallAmount, moneyPlaces)
	}

	return symbol + formatPlaces(max(amount, 0), moneyPlaces)
}

func formatPlaces(amount float64, places int) string {
	roundedAmount := roundTo(amount, places)
	if roundedAmount >= wholeAmount {
		return groupThousands(strconv.FormatFloat(roundTo(amount, 0), 'f', 0, 64))
	}

	return fmt.Sprintf("%.*f", places, roundedAmount)
}

func groupThousands(digits string) string {
	var text strings.Builder

	for index, digit := range digits {
		if index > 0 && (len(digits)-index)%groupDigits == 0 {
			text.WriteRune(groupSeparator)
		}
		text.WriteRune(digit)
	}

	return text.String()
}

func roundTo(amount float64, places int) float64 {
	scale := math.Pow(10, float64(places))

	return math.Floor(amount*scale+0.5) / scale
}

func (self Currency) convert(dollars float64) (string, float64) {
	symbol := self.Symbol
	if symbol == "" {
		symbol = dollarSymbol
	}

	rate := self.Rate
	if rate <= 0 {
		rate = 1
	}

	return symbol, dollars * rate
}
