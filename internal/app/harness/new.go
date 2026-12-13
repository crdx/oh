package harness

import (
	"os"
	"time"

	"crdx.org/oh/internal/app/bar"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/conditions"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/cycle"
	"crdx.org/oh/internal/app/editor"
	"crdx.org/oh/internal/app/environment"
	"crdx.org/oh/internal/app/experimental"
	"crdx.org/oh/internal/app/metrics"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/output"
	"crdx.org/oh/internal/app/pathgrant"
	"crdx.org/oh/internal/app/portgrant"
	"crdx.org/oh/internal/app/record"
	"crdx.org/oh/internal/app/segment"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/subagents"
	"crdx.org/oh/internal/app/terminal"
	"crdx.org/oh/internal/app/trigger"
	"crdx.org/oh/internal/app/work"
	"crdx.org/oh/internal/util"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/question"
	"crdx.org/oh/pkg/tasks"
	"crdx.org/oh/pkg/tool/middleware/truncate"
)

type Options struct {
	Agent           *agent.Agent
	Screen          *output.Screen
	Terminal        terminal.Terminal
	Metrics         metrics.Tracker
	Recorder        *record.Recorder
	Workspace       *work.Space
	Mode            *caps.Mode
	Conditions      *conditions.State
	Environment     *environment.State
	EditorConfig    *editor.Config
	DraftStash      *stash.Store
	ToolOutputLimit *truncate.Limit
	SaveOverflow    truncate.Saver
	Experimental    *experimental.Toggles
	Questions       *question.Broker
	Completer       *trigger.Completer
	Keyboard        *os.File

	IsPrinting  bool
	IsYolo      bool
	IsSimulated bool

	ConfigObserver   *config.Observer
	PathGrants       *pathgrant.Grants
	Forwards         *portgrant.Forwards
	Tasks            *tasks.Manager
	DoTasksWake      bool
	SessionDirectory string
	Children         Children
	OpeningEvents    []agent.Event
	OnFailure        func(failure error)
	OnQuestion       func(request question.Question) func()
	SavePastedImage  func(mediaType string, data []byte) (string, error)
}

type Children struct {
	Manager     *subagents.Manager
	CatalogueOf func(config.Subagent, model.Defaults) subagents.Catalogue
	Directory   string
}

func New(options Options) *App {
	return &App{
		agent:           options.Agent,
		screen:          options.Screen,
		terminal:        options.Terminal,
		metrics:         options.Metrics,
		recorder:        options.Recorder,
		workspace:       options.Workspace,
		mode:            options.Mode,
		conditions:      options.Conditions,
		environment:     options.Environment,
		editorConfig:    options.EditorConfig,
		draftStash:      options.DraftStash,
		toolOutputLimit: options.ToolOutputLimit,
		saveOverflow:    options.SaveOverflow,
		experimental:    options.Experimental,
		question:        questionState{broker: options.Questions},
		completer:       options.Completer,
		keyboard:        options.Keyboard,
		runMode: runMode{
			isPrinting:  options.IsPrinting,
			isYolo:      options.IsYolo,
			isSimulated: options.IsSimulated,
		},
		configObserver:   options.ConfigObserver,
		pathGrants:       options.PathGrants,
		forwards:         options.Forwards,
		tasks:            options.Tasks,
		tasksDoWake:      options.DoTasksWake,
		sessionDirectory: options.SessionDirectory,
		children: childState{
			manager:     options.Children.Manager,
			catalogueOf: options.Children.CatalogueOf,
			directory:   options.Children.Directory,
		},
		openingEvents:   options.OpeningEvents,
		onFailure:       options.OnFailure,
		onQuestion:      options.OnQuestion,
		savePastedImage: options.SavePastedImage,
		startedAt:       util.WallClock(time.Now()),
	}
}

func (self *App) Begin(message string) cycle.Transition {
	return self.begin(message, func() {})
}

func (self *App) UseBar(
	options bar.Options,
	buildLayout func(segment.Registry) (segment.Layout, error),
) error {
	options.Sources = self.getBarSources()
	registry := bar.NewRegistry(options)

	layout, err := buildLayout(registry)
	if err != nil {
		return err
	}

	self.display.bar = bar.NewConfiguration(registry, layout)

	return nil
}

func (self *App) UseModelName(name string) {
	self.display.modelName = name
}
