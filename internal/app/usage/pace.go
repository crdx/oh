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
	PaceEven:     {style: style.Info, colour: style.GetInformationColour, severity: SeverityNormal},
	PaceAhead:    {style: style.Change, colour: style.GetChangeColour, severity: SeverityWarning},
	PaceCritical: {style: style.Failure, colour: style.GetFailureColour, severity: SeverityError},
}

func GetPaceStyle(pace Pace) style.Style {
	return lookOf(pace).style
}

func getPaceColour(pace Pace) color.RGBA {
	return lookOf(pace).colour()
}

func getSeverity(pace Pace) string {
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
