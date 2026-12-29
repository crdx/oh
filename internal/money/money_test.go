package money

import "testing"

func TestAnAmountIsDrawnAsMoney(t *testing.T) {
	for name, test := range map[string]struct {
		dollars float64
		money   string
	}{
		"nothing":                 {dollars: 0, money: "$0.00"},
		"below what is shown":     {dollars: 0.000_01, money: "<$0.0001"},
		"the smallest shown":      {dollars: 0.0001, money: "$0.0001"},
		"a fraction of a cent":    {dollars: 0.0042, money: "$0.0042"},
		"a few cents":             {dollars: 0.078, money: "$0.08"},
		"a quarter of one":        {dollars: 0.25, money: "$0.25"},
		"most of one":             {dollars: 0.3, money: "$0.30"},
		"a round sum keeps pence": {dollars: 3, money: "$3.00"},
		"pence are rounded":       {dollars: 3.141_59, money: "$3.14"},
		"a large one":             {dollars: 600, money: "$600.00"},
		"just short of whole":     {dollars: 999.99, money: "$999.99"},
		"rounded up to whole":     {dollars: 999.995, money: "$1,000"},
		"whole, rounded down":     {dollars: 30_906.47, money: "$30,906"},
		"whole, rounded up":       {dollars: 30_906.5, money: "$30,907"},
		"hundreds of thousands":   {dollars: 123_456, money: "$123,456"},
		"millions":                {dollars: 1_234_567.891, money: "$1,234,568"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := BuildDollar().Format(test.dollars); got != test.money {
				t.Errorf("as money got %q, want %q", got, test.money)
			}
		})
	}
}

func TestAPriceIsShownToTheNearestPenny(t *testing.T) {
	for dollars, want := range map[float64]string{
		0:        "$0.00",
		0.00001:  "<$0.01",
		0.009999: "<$0.01",
		0.01:     "$0.01",
		0.014:    "$0.01",
		0.015:    "$0.02",
		0.029751: "$0.03",
		1.25:     "$1.25",
		600:      "$600.00",
		2595.24:  "$2,595",
	} {
		if got := BuildDollar().FormatPrice(dollars); got != want {
			t.Errorf("FormatPrice(%v) = %q, want %q", dollars, got, want)
		}
	}

	if got := In("GBP", 0.8).FormatPrice(0.029751); got != "£0.02" {
		t.Errorf("got %q", got)
	}
	if got := In("GBP", 0.8).FormatPrice(0.01); got != "<£0.01" {
		t.Errorf("got %q", got)
	}
	if got := (Currency{}).FormatPrice(1.25); got != "$1.25" {
		t.Errorf("got %q", got)
	}
}

func TestAnotherCurrencyIsConvertedAndNamed(t *testing.T) {
	pounds := In("GBP", 0.8)

	if got := pounds.Format(10); got != "£8.00" {
		t.Errorf("got %q", got)
	}
}

func TestACurrencyWithoutASymbolIsNamedByItsCode(t *testing.T) {
	if got := In("XYZ", 2).Format(1.5); got != "XYZ 3.00" {
		t.Errorf("got %q", got)
	}
	if got := In("XYZ", 2).Format(600); got != "XYZ 1,200" {
		t.Errorf("got %q", got)
	}
}

func TestAnUnquotedCurrencyStaysInDollars(t *testing.T) {
	for name, currency := range map[string]Currency{
		"no rate":      In("GBP", 0),
		"no code":      In("", 0.8),
		"the dollar":   In("USD", 1),
		"a zero value": {},
	} {
		t.Run(name, func(t *testing.T) {
			if got := currency.Format(2); got != "$2.00" {
				t.Errorf("got %q", got)
			}
		})
	}
}
