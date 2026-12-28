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
	AllowOnce
)

const rememberFor = 5 * time.Minute

func (self Choice) String() string {
	return [...]string{
		Deny:            tr.DenyOption,
		Allow:           tr.AllowOption,
		AllowForMinutes: tr.AllowForMinutesOption,
		AllowForSession: tr.AllowForSessionOption,
		AllowOnce:       tr.AllowOnceOption,
	}[self]
}

func (self Choice) calculateExpiry(at time.Time) (time.Time, bool) {
	switch self {
	case AllowForMinutes:
		return at.Add(rememberFor), true
	case AllowForSession:
		return time.Time{}, true
	case Deny, Allow, AllowOnce:
	}
	return time.Time{}, false
}
