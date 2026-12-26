package util

import (
	"strconv"
)

func Pluralise(count int, noun string) string {
	return strconv.Itoa(count) + " " + PluraliseNoun(count, noun)
}

func PluraliseNoun(count int, noun string) string {
	if count == 1 {
		return noun
	}

	return noun + "s"
}
