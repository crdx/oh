package util

import "time"

func StripMonotonic(when time.Time) time.Time {
	return when.Round(0)
}
