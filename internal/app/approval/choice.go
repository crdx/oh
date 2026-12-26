package approval

import (
	"time"

	"crdx.org/oh/internal/app/tr"
)

type Choice int

const (
	Deny Choice = iota
	Allow
	AllowForMinutes
	AllowForSession
)

const rememberFor = 5 * time.Minute

func (self Choice) String() string {
	return [...]string{
		Deny:            tr.DenyOption,
		Allow:           tr.AllowOnceOption,
		AllowForMinutes: tr.AllowForMinutesOption,
		AllowForSession: tr.AllowForSessionOption,
	}[self]
}

func (self Choice) calculateExpiry(at time.Time) (time.Time, bool) {
	switch self {
	case AllowForMinutes:
		return at.Add(rememberFor), true
	case AllowForSession:
		return time.Time{}, true
	case Deny, Allow:
	}
	return time.Time{}, false
}
