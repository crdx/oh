package usage

import (
	"image/color"

	"crdx.org/oh/pkg/ui/style"
)

type paceLook struct {
	style    style.Style
	colour   func() color.RGBA
	severity string
}

var paceLooks = map[Pace]paceLook{
	PaceEven:     {style: style.Info, colour: style.InformationColour, severity: SeverityNormal},
	PaceAhead:    {style: style.Change, colour: style.ChangeColour, severity: SeverityWarning},
	PaceCritical: {style: style.Failure, colour: style.FailureColour, severity: SeverityError},
}

func PaceStyle(pace Pace) style.Style {
	return lookOf(pace).style
}

func paceColour(pace Pace) color.RGBA {
	return lookOf(pace).colour()
}

func severity(pace Pace) string {
	return lookOf(pace).severity
}

func paceOf(limit Limit) Pace {
	for pace, look := range paceLooks {
		if look.severity == limit.Severity {
			return pace
		}
	}
	return PaceEven
}

func lookOf(pace Pace) paceLook {
	if look, isKnown := paceLooks[pace]; isKnown {
		return look
	}
	return paceLooks[PaceEven]
}
