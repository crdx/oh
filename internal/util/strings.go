package util

import "strings"

const datedSnapshotLength = len("20060102")

func IsDatedSnapshot(segment string) bool {
	if len(segment) != datedSnapshotLength {
		return false
	}

	for _, character := range segment {
		if character < '0' || character > '9' {
			return false
		}
	}

	return true
}

func WithPrefix(word string, candidates []string) []string {
	var matches []string

	for _, candidate := range candidates {
		if strings.HasPrefix(candidate, word) {
			matches = append(matches, candidate)
		}
	}

	return matches
}
