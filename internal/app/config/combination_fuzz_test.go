package config_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/cycle"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/turn"
	"crdx.org/oh/internal/app/usage"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/pkg/ui/style"
)

type setting struct {
	name   string
	values []string
}

func soundSettings() []setting {
	return []setting{
		{
			"default",
			[]string{
				"",
				"[default]\ncaps = \"r\"\n",
				"[default]\ncaps = \"rwxngl\"\ntool_output = \"1M\"\n",
				"[default]\ncaps = \"\"\neffort = \"none\"\n",
				"[default]\neffort = \"low\"\nfast = true\ntool_output = \"1024\"\n",
				"[default]\ntool_output = \"64K\"\n",
			},
		},
		{
			"editor",
			[]string{
				"",
				"[editor]\ncommand = [\"vim\"]\n",
				"[editor]\ncommand = \"subl --wait\"\n",
			},
		},
		{
			"input",
			[]string{
				"",
				"[input]\nnudge = \"carry on\"\nspeed_dial = [\"yes\", \"no\"]\n",
			},
		},
		{
			"model",
			[]string{
				"",
				"[agent]\nround_robin = [\"anthropic/one\"]\n",
				"[agent]\nround_robin = [\"a\", \"a\", \"b\"]\n",
				"[agent]\nmodel = \"anthropic/one@high\"\n",
			},
		},
		{
			"provider",
			[]string{
				"",
				"[provider.ollama]\nhost = \"http://127.0.0.1:11434\"\n",
			},
		},
		{
			"snippet",
			[]string{
				"",
				"[snippet]\nreview = \"review {{ .Arg }}\"\n",
				"[snippet.plan]\nprompt = \"plan it\"\ndescription = \"plan\"\n",
			},
		},
		{
			"skill",
			[]string{
				"",
				"[skill]\ninclude = [\"/tmp/skills\"]\nexclude = [\"one\"]\n",
				"[skill]\ninclude = []\nexclude = []\n",
			},
		},
		{
			"grants",
			[]string{
				"",
				"[grants]\nread = [\"/etc\"]\nwrite = [\"/tmp/w\"]\nexec = [\"/usr/bin\"]\n",
				"[grants]\ndeny = [\"/secrets.yml\"]\n",
				"[grants]\nread = [\"/etc\", \"/etc\"]\n",
			},
		},
		{
			"ui",
			[]string{
				"",
				"[ui]\nstreaming = \"asap\"\n",
				"[ui]\nstreaming = \"paced\"\nreasoning = \"markdown\"\n",
				"[ui]\ngrouping = []\n",
				"[ui]\ngrouping = [\"notice reasoning tool answer\"]\n",
				"[ui]\ncurrency = \"GBP\"\n",
			},
		},
		{
			"theme",
			[]string{
				"",
				"[ui.theme.dark]\nnormal = \"#010203 bold\"\n",
				"[ui.theme.dark]\ndim = \"default\"\naccent = \"underline:curly\"\n",
				"[ui.theme.dark]\nuser = \"#ffffff\"\nharness = \"reverse\"\n",
			},
		},
		{
			"permission",
			[]string{
				"",
				"[tool.bash]\nhost_network = \"allow\"\n",
				"[tool.bash]\nhost_network = \"ask\"\n[tool.lookup]\npermission = \"ask\"\n[tool.fetch]\npermission = \"allow\"\n",
			},
		},
		{
			"debug",
			[]string{
				"",
				"[debug]\nstalls = false\n",
				"[debug]\ncpu_profile = true\n",
				"[debug]\nheap_profile = true\n",
				"[debug]\nwire = true\n",
			},
		},
		{
			"experimental",
			[]string{
				"",
				"[experimental]\n",
				"[agent]\nforward_hostname = \"{session}\"\n",
				"[agent]\nforward_hostname = \"{session}.oh.test\"\n",
			},
		},
		{
			"bar",
			[]string{
				"",
				"[bar.top]\nleft = []\ncenter = []\nright = []\n",
				"[bar.bottom]\nleft = [{ segment = \"workspace-dir\", type = \"base\" }]\n",
				"[bar.bottom]\nleft = [{ segment = \"workspace-dir\", type = \"full\" }]\n",
				"[bar.top]\nleft = [{ segment = \"activity-spinner\", idle = \"…\", frames = [\"…\"], rate = \"1s\" }]\n",
				"[bar.top]\nright = [{ segment = \"scroll-overflow\", direction = \"down\" }]\n",
				"[bar.bottom]\nright = [{ segment = \"session-name\", emoji = true }, { segment = \"session-emoji\" }]\n",
				"[bar.top]\ncenter = [{ segment = \"local-time\", format = \"15:04\" }]\n",
				"[bar.top]\ncenter = [{ segment = \"git-branch\", rate = \"10s\" }]\n",
				"[bar.bottom]\ncenter = [{ segment = \"subscription-usage\", rate = \"1m\" }]\n",
				"[bar.top]\nleft = [{ segment = \"cache-usage\" }, { segment = \"context-usage\" }," +
					" { segment = \"turn-timer\" }, { segment = \"turn-count\" }," +
					" { segment = \"session-spend\" }, { segment = \"fast-mode\" }," +
					" { segment = \"mode-toggle\" }, { segment = \"grants\" }," +
					" { segment = \"forwards\" }, { segment = \"tasks\" }," +
					" { segment = \"active-model\" }]\n",
			},
		},
	}
}

type chooser struct {
	data []byte
	at   int
}

func (self *chooser) pick(count int) int {
	if count <= 1 || self.at >= len(self.data) {
		return 0
	}
	choice := int(self.data[self.at]) % count
	self.at++
	return choice
}

func assemble(seed []byte, settings []setting) (string, []string) {
	pick := &chooser{data: seed}

	var body strings.Builder
	var chosen []string

	for _, entry := range settings {
		value := entry.values[pick.pick(len(entry.values))]
		if value == "" {
			continue
		}
		_, _ = body.WriteString(value)
		chosen = append(chosen, entry.name)
	}

	return body.String(), chosen
}

func testRegistry() segment.Registry {
	return bar.NewRegistry(bar.Options{
		Workspace:         work.At("/tmp/workspace"),
		Session:           cycle.Session{Name: "endless-bulldog", Model: "one", Effort: "high"},
		ModelEffortLevels: []string{"low", "high"},
		UsageCachePath:    filepath.Join(os.TempDir(), "usage-absent.json"),
		UsageGauges:       usage.NewGauges(func() (usage.Graphics, bool) { return usage.Graphics{}, true }),
		SandboxHostname:   "127.0.0.1",
		Sources: bar.Sources{
			IsTurnRunning:      func() bool { return false },
			IsSessionPersisted: func() bool { return true },
			GetContextUsage:    func() (int, int) { return 1, 2 },
			GetCacheUsage:      func() (int, int) { return 1, 2 },
			GetSessionSpend:    func() (float64, bool) { return 0, false },
			GetGrantedCaps:     caps.All,
			GetPathGrants:      func() []pathgrant.Grant { return nil },
			GetForwardedRoutes: func() []portgrant.Route { return nil },
			IsPrefixPending:    func() bool { return false },
			GetTurnTiming:      func() turn.Timing { return turn.Timing{} },
			GetTurnCount:       func() int { return 0 },
		},
	})
}

func exercise(t *testing.T, settings config.Config) {
	t.Helper()

	restoreTheme := style.ApplyTheme(settings.Ui.Theme)
	defer restoreTheme()

	live, err := settings.BuildLive(testRegistry())
	if err != nil {
		t.Fatalf("a sound config would not build: %v", err)
	}

	for _, positions := range barRulers {
		for _, cells := range []int{0, 1, 2, 7, 40, 200} {
			_ = bar.RenderRuler(live.SegmentLayout, positions, segment.Context{
				HiddenLinesAbove: 3,
				HiddenLinesBelow: 4,
			}, cells)
		}
	}

	_ = live.SegmentLayout.NextRefresh(segment.Phase{At: time.Now(), IsRunning: true})
	_ = settings.UnknownSettings()
}

func FuzzEverySoundCombinationStarts(fuzzer *testing.F) {
	for seed := range 64 {
		fuzzer.Add([]byte{
			byte(seed),
			byte(seed / 2),
			byte(seed / 3),
			byte(seed / 5),
			byte(seed / 7),
			byte(seed / 11),
			byte(seed / 13),
			byte(seed / 17),
			byte(seed / 19),
			byte(seed / 23),
			byte(seed / 29),
			byte(seed / 31),
			byte(seed / 37),
			byte(seed / 41),
			byte(seed / 43),
			byte(seed / 47),
		})
	}

	directory := fuzzer.TempDir()

	fuzzer.Fuzz(func(t *testing.T, seed []byte) {
		body, chosen := assemble(seed, soundSettings())

		path := filepath.Join(directory, "config.toml")
		written := fmt.Sprintf("version = %d\n", config.Format) + body
		if err := os.WriteFile(path, []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}

		settings, err := config.Load(path)
		if err != nil {
			t.Fatalf("a sound config was refused: %v\nchosen: %s\n%s", err, strings.Join(chosen, ", "), written)
		}

		exercise(t, settings)
	})
}
