package umwelt

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"crdx.org/oh/internal/app/hostcommand"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/painter"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/subagentrecord"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/style"
)

type childWindowCase struct {
	name        string
	calls       int
	panels      int
	panelLines  int
	reports     int
	extraNotice bool
	grouping    []string
}

var childWindowCases = []childWindowCase{
	{name: "one call and long panel", calls: 1, panels: 1, panelLines: 40},
	{name: "three calls and long panel", calls: 3, panels: 1, panelLines: 40},
	{name: "three calls and two panels", calls: 3, panels: 2, panelLines: 18},
	{name: "one call and short panel", calls: 1, panels: 1, panelLines: 1},
	{name: "one call panel and notice", calls: 1, panels: 1, panelLines: 40, extraNotice: true},
	{name: "only one long panel", panels: 1, panelLines: 40},
	{name: "only one long panel and notice", panels: 1, panelLines: 40, extraNotice: true},
	{name: "only three calls", calls: 3},
	{name: "grouped panel and tool", calls: 1, panels: 1, panelLines: 40, grouping: []string{"panel tool", "notice", "reasoning", "answer"}},
	{name: "one call and three reports", calls: 1, reports: 3},
	{name: "three calls and forty reports", calls: 3, reports: 40},
}

const oneColumnCommittedPanelLines = 2

var (
	childWindowWidths  = []int{oneColumn, tinyColumns, narrowColumns, replayColumns}
	childWindowHeights = []int{2, 3, 4, 5, shortLines, 7, 8, 12, replayLines}
)

func TestGoldenEveryLiveChildHasAWindow(t *testing.T) {
	screenPasses := map[string]func() string{}
	ansiPasses := map[string]func() string{}

	for _, scene := range childWindowCases {
		for _, columns := range childWindowWidths {
			for _, lines := range childWindowHeights {
				name := fmt.Sprintf("%s at %d columns by %d lines", scene.name, columns, lines)
				scene := scene
				if columns == oneColumn && scene.calls == 0 {
					scene.panelLines = min(scene.panelLines, oneColumnCommittedPanelLines)
				}
				screenPasses[name] = func() string {
					live, settled := drawChildWindowCase(t, scene, columns, lines)
					requireNothingDrawnAboveTheScreen(t, name, live, lines)
					_, roomy := drawChildWindowCase(t, scene, columns, 80)
					requireSameVisibleScreenInColumns(t, name+" sealed", columns, roomy, settled)
					return strings.Join(playScreenOfSize(t, live, columns, lines).text(), "\n")
				}
			}
		}
	}

	for _, scene := range childWindowCases {
		if scene.name == "one call and long panel" || scene.name == "three calls and two panels" ||
			scene.name == "only one long panel" || scene.name == "grouped panel and tool" ||
			scene.name == "one call and three reports" {
			name := scene.name + " at 40 columns by 12 lines"
			ansiPasses[name] = func() string {
				live, _ := drawChildWindowCase(t, scene, 40, 12)
				return live
			}
		}
	}

	for paletteName, background := range map[string]style.Background{
		"dark":       style.DarkBackground,
		"grey-dark":  style.GreyDarkBackground,
		"grey-light": style.GreyLightBackground,
		"light":      style.LightBackground,
	} {
		ansiPasses["panel elision on "+paletteName] = func() string {
			restoreTheme := style.ApplyTheme(style.GetDefaultTheme())
			defer restoreTheme()
			restoreBackground := style.ReportBackground(background)
			defer restoreBackground()
			live, _ := drawChildWindowCase(t, childWindowCases[0], narrowColumns, 12)
			return live
		}
	}

	compareWithGolden(t, "live-child-windows", ".screen", screenPasses)
	compareWithGolden(t, "live-child-windows", ".ansi", ansiPasses)
}

func drawChildWindowCase(t *testing.T, scene childWindowCase, columns int, lines int) (string, string) {
	t.Helper()
	var live, settled string
	draw := func(t *testing.T) {
		t.Helper()
		var drawn bytes.Buffer
		screen := output.NewTerminalOfSize(&drawn, columns, lines)
		if scene.grouping != nil {
			grouping, err := output.ParseGrouping(scene.grouping)
			if err != nil {
				t.Fatal(err)
			}
			screen.SetGrouping(grouping)
		}
		paint := painter.New(screen, true, nil, nil, output.StreamingModeLine)
		for index := range scene.calls {
			paint.DrawEvent(agent.Event{
				Kind:    agent.ToolCallRequestEvent,
				ID:      fmt.Sprintf("call-%d", index),
				Name:    "lookup",
				Subject: fmt.Sprintf("query %d", index),
			})
		}
		for index := range scene.panels {
			paint.DrawEvent(tallPanel(t, fmt.Sprintf("panel-%d", index), scene.panelLines))
		}
		if scene.reports > 0 {
			paint.DrawEvent(tallReport("report", scene.reports))
		}
		if scene.extraNotice {
			screen.DrawLine("a separate bot message")
		}
		screen.DrawFooter([]string{"> "}, 0, 2)
		live = drawn.String()

		for index := range scene.calls {
			paint.DrawEvent(agent.Event{
				Kind:   agent.ToolCallResultEvent,
				ID:     fmt.Sprintf("call-%d", index),
				Name:   "lookup",
				Status: agent.SuccessStatus,
				Took:   time.Second,
			})
		}
		screen.Seal()
		screen.End()
		screen.Release(true)
		settled = drawn.String()
	}
	if scene.panels > 0 && scene.panelLines > 1 {
		draw(t)
	} else {
		synctest.Test(t, draw)
	}
	return live, settled
}

func tallPanel(t *testing.T, name string, lines int) agent.Event {
	t.Helper()
	if lines == 1 {
		event, err := portgrant.BuildForwardChangeEvent(portgrant.LocalHost, 3000, []portgrant.Route{{Port: 3000}})
		if err != nil {
			t.Fatal(err)
		}
		return event
	}
	output := make([]string, lines)
	for index := range output {
		output[index] = fmt.Sprintf("%s line %d", name, index)
	}
	return hostcommand.BuildRanEvent(hostcommand.Result{Command: "just " + name, Output: strings.Join(output, "\n") + "\n"})
}

func tallReport(name string, rows int) agent.Event {
	names := make([]string, rows)
	reports := make([]subagentrecord.Report, rows)
	for index := range reports {
		names[index] = fmt.Sprintf("%s-%d", name, index)
		reports[index] = subagentrecord.Report{Name: names[index], State: subagentrecord.Done}
	}
	return subagentrecord.BuildDeliveryEvent(names, "report", reports)
}
