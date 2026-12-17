package style

import (
	"errors"
	"image/color"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
)

type Theme struct {
	Appearance Appearance `toml:"appearance"`
	Dark       Palette    `toml:"dark"`
	GreyDark   Palette    `toml:"grey-dark"`
	GreyLight  Palette    `toml:"grey-light"`
	Light      Palette    `toml:"light"`
	Tool       ToolTheme  `toml:"tool"`
}

type Palette struct {
	Text           Paint `toml:"text"`
	Dim            Paint `toml:"dim"`
	Accent         Paint `toml:"accent"`
	UserBackground Paint `toml:"user_bg"`
	NoteBackground Paint `toml:"note_bg"`
	Success        Paint `toml:"success"`
	Info           Paint `toml:"info"`
	Warning        Paint `toml:"warning"`
	Danger         Paint `toml:"danger"`
	Heading        Paint `toml:"heading"`
	Change         Paint `toml:"change"`
	Link           Paint `toml:"link"`
	Skill          Paint `toml:"skill"`
	InlineCode     Paint `toml:"inline_code"`
	CodeType       Paint `toml:"code_type"`
	CodeLiteral    Paint `toml:"code_literal"`
	CodeOperator   Paint `toml:"code_operator"`
	CodeKeyword    Paint `toml:"code_keyword"`
	CodeFunction   Paint `toml:"code_function"`
	CodeNumber     Paint `toml:"code_number"`
	CodeComment    Paint `toml:"code_comment"`
	DiffAdded      Paint `toml:"diff_add"`
	DiffRemoved    Paint `toml:"diff_del"`
}

func (self Theme) PaletteOn(background Background) Palette {
	switch self.Appearance.On(background) {
	case GreyDarkBackground:
		return self.GreyDark
	case GreyLightBackground:
		return self.GreyLight
	case LightBackground:
		return self.Light
	case DarkBackground:
	}

	return self.Dark
}

type ToolAppearance struct {
	Name  ToolName  `toml:"name"`
	Paint ToolPaint `toml:"paint"`
	Focus ToolPaint `toml:"focus"`
}

type ToolName string

func (self *ToolName) UnmarshalText(text []byte) error {
	value := strings.TrimSpace(string(text))
	if value == "" {
		return errors.New("tool name is empty")
	}
	if strings.IndexFunc(value, unicode.IsControl) >= 0 {
		return errors.New("tool name contains a control character")
	}
	*self = ToolName(value)
	return nil
}

type ToolPaint string

var toolPaintRoles = map[string]bool{
	"text":    true,
	"dim":     true,
	"accent":  true,
	"success": true,
	"info":    true,
	"warning": true,
	"danger":  true,
	"change":  true,
	"skill":   true,
}

func (self *ToolPaint) UnmarshalText(text []byte) error {
	value := strings.TrimSpace(strings.ToLower(string(text)))
	if toolPaintRoles[value] {
		*self = ToolPaint(value)
		return nil
	}
	var paint Paint
	if err := paint.UnmarshalText([]byte(value)); err != nil {
		return err
	}
	if paint == "" {
		*self = "default"
		return nil
	}
	*self = ToolPaint(paint)
	return nil
}

var defaultTheme = Theme{
	Appearance: AutomaticAppearance,
	Dark: Palette{
		Text:           "",
		Dim:            "#969896",
		Accent:         "#c08050",
		UserBackground: "#343541",
		NoteBackground: "#303a43",
		Success:        "#4c9a2c",
		Info:           "#81a2be",
		Warning:        "#cfad00",
		Danger:         "#cc6666",
		Heading:        "#cfad00",
		Change:         "#cfad00",
		Link:           "#81a2be",
		Skill:          "#e0a0c0",
		InlineCode:     "#c08050",
		CodeType:       "#f0c674",
		CodeLiteral:    "#b5bd68",
		CodeOperator:   "#8abeb7",
		CodeKeyword:    "#c9a6d4",
		CodeFunction:   "#81a2be",
		CodeNumber:     "#c08050",
		CodeComment:    "#969896",
		DiffAdded:      "#4c9a2c",
		DiffRemoved:    "#cc6666",
	},
	GreyDark: Palette{
		Text:           "",
		Dim:            "#cfcfcf",
		Accent:         "#ffc49a",
		UserBackground: "#46464e",
		NoteBackground: "#424b52",
		Success:        "#b4f09c",
		Info:           "#bcdcff",
		Warning:        "#ffe27a",
		Danger:         "#ffb8b8",
		Heading:        "#ffe27a",
		Change:         "#ffe27a",
		Link:           "#bcdcff",
		Skill:          "#ffcce0",
		InlineCode:     "#ffc49a",
		CodeType:       "#ffe9a8",
		CodeLiteral:    "#e2f0a0",
		CodeOperator:   "#b0f4ea",
		CodeKeyword:    "#f2d0ff",
		CodeFunction:   "#bcdcff",
		CodeNumber:     "#ffc49a",
		CodeComment:    "#cfcfcf",
		DiffAdded:      "#b4f09c",
		DiffRemoved:    "#ffb8b8",
	},
	GreyLight: Palette{
		Text:           "",
		Dim:            "#383b3e",
		Accent:         "#6a3210",
		UserBackground: "#c4c4cc",
		NoteBackground: "#bec8d0",
		Success:        "#1f4a0f",
		Info:           "#1c3d63",
		Warning:        "#563f00",
		Danger:         "#761616",
		Heading:        "#563f00",
		Change:         "#563f00",
		Link:           "#1c3d63",
		Skill:          "#6a1f48",
		InlineCode:     "#6a3210",
		CodeType:       "#573a00",
		CodeLiteral:    "#3a4700",
		CodeOperator:   "#0e4741",
		CodeKeyword:    "#562670",
		CodeFunction:   "#1c3d63",
		CodeNumber:     "#6a3210",
		CodeComment:    "#383b3e",
		DiffAdded:      "#1f4a0f",
		DiffRemoved:    "#761616",
	},
	Light: Palette{
		Text:           "",
		Dim:            "#6e7175",
		Accent:         "#a65d2e",
		UserBackground: "#e8e8ef",
		NoteBackground: "#e2eaf0",
		Success:        "#3a7d1f",
		Info:           "#3d6d9a",
		Warning:        "#8f6a00",
		Danger:         "#b83c3c",
		Heading:        "#8f6a00",
		Change:         "#8f6a00",
		Link:           "#3d6d9a",
		Skill:          "#a83d72",
		InlineCode:     "#a65d2e",
		CodeType:       "#8a5f00",
		CodeLiteral:    "#5f7300",
		CodeOperator:   "#2c7870",
		CodeKeyword:    "#8a4fa3",
		CodeFunction:   "#3d6d9a",
		CodeNumber:     "#a65d2e",
		CodeComment:    "#6e7175",
		DiffAdded:      "#3a7d1f",
		DiffRemoved:    "#b83c3c",
	},
	Tool: ToolTheme{
		"read":  {Default: ToolAppearance{Name: "read"}},
		"skill": {Default: ToolAppearance{Name: "load", Paint: "skill", Focus: "skill"}},
		"ls":    {Default: ToolAppearance{Name: "ls"}},
		"find":  {Default: ToolAppearance{Name: "find"}},
		"grep":  {Default: ToolAppearance{Name: "grep"}},
		"write": {Default: ToolAppearance{Name: "write"}},
		"edit":  {Default: ToolAppearance{Name: "edit"}},
		"bash": {
			Default: ToolAppearance{Name: "$", Paint: "info"},
			Actions: map[string]ToolAppearance{
				"host_network": {Name: "$", Paint: "danger"},
			},
		},
		"task": {
			Default: ToolAppearance{Name: "manage", Paint: "change"},
			Actions: map[string]ToolAppearance{
				"status":  {Name: "status", Paint: "text"},
				"output":  {Name: "cat", Paint: "text"},
				"restart": {Name: "restart"},
				"discard": {Name: "discard"},
				"stop":    {Name: "stop"},
				"list":    {Name: "list", Paint: "text"},
				"prune":   {Name: "prune"},
			},
		},
		"subagent": {
			Default: ToolAppearance{Name: "subagent", Paint: "change"},
			Actions: map[string]ToolAppearance{
				"start":  {Name: "spawn"},
				"send":   {},
				"stop":   {},
				"status": {Paint: "text"},
				"output": {Name: "cat", Paint: "text"},
				"list":   {Paint: "text"},
				"models": {Name: "list", Paint: "text"},
			},
		},
		"forward": {
			Default: ToolAppearance{Name: "forward", Paint: "change"},
			Actions: map[string]ToolAppearance{
				"add":    {Name: "forward"},
				"remove": {Name: "close"},
				"list":   {Paint: "text"},
			},
		},
		"lookup": {Default: ToolAppearance{Name: "lookup", Paint: "info"}},
		"fetch":  {Default: ToolAppearance{Name: "fetch", Paint: "info"}},
		"title":  {Default: ToolAppearance{Name: "title"}},
	},
}

func DefaultTheme() Theme {
	return cloneTheme(defaultTheme)
}

func cloneTheme(theme Theme) Theme {
	theme.Tool = theme.Tool.Clone()
	return theme
}

func (self Theme) Equal(other Theme) bool {
	return reflect.DeepEqual(self, other)
}

type compiledTheme struct {
	text           string
	dim            string
	accent         string
	userBackground string
	noteBackground string
	success        string
	info           string
	warning        string
	danger         string
	heading        string
	change         string
	link           string
	skill          string
	inlineCode     string
	codeType       string
	codeLiteral    string
	codeOperator   string
	codeKeyword    string
	codeFunction   string
	codeNumber     string
	codeComment    string
	diffAdded      string
	diffRemoved    string
	tool           map[string]compiledToolAppearance

	dimColour     color.RGBA
	warningColour color.RGBA
	infoColour    color.RGBA
	dangerColour  color.RGBA

	simulation simulationGradient
	recession  color.RGBA
}

type compiledToolAppearance struct {
	name       string
	paint      string
	focusPaint string
	hasPaint   bool
	hasFocus   bool
}

type appliedTheme struct {
	theme         Theme
	background    Background
	compiledValue *compiledTheme
}

var activeTheme = newAtomicTheme(defaultTheme, DarkBackground)

func newAtomicTheme(theme Theme, background Background) *atomic.Pointer[compiledTheme] {
	active := &atomic.Pointer[compiledTheme]{}
	active.Store(compileTheme(theme, background))
	return active
}

var themeInUse = struct {
	mutex      sync.Mutex
	theme      Theme
	background Background
}{theme: defaultTheme, background: DarkBackground}

func ApplyTheme(theme Theme) func() {
	themeInUse.mutex.Lock()
	defer themeInUse.mutex.Unlock()

	return swapTheme(theme, themeInUse.background)
}

func ReportBackground(background Background) func() {
	themeInUse.mutex.Lock()
	defer themeInUse.mutex.Unlock()

	return swapTheme(themeInUse.theme, background)
}

func swapTheme(theme Theme, background Background) func() {
	previous := appliedTheme{theme: themeInUse.theme, background: themeInUse.background}
	previous.compiledValue = activeTheme.Swap(compileTheme(theme, background))
	themeInUse.theme = cloneTheme(theme)
	themeInUse.background = background

	return func() {
		themeInUse.mutex.Lock()
		defer themeInUse.mutex.Unlock()

		activeTheme.Store(previous.compiledValue)
		themeInUse.theme = previous.theme
		themeInUse.background = previous.background
	}
}

func compileTheme(theme Theme, background Background) *compiledTheme {
	chosenBackground := theme.Appearance.On(background)
	palette := theme.PaletteOn(background)
	fallback := defaultTheme.PaletteOn(chosenBackground)

	dimColour := graphicColour(palette.Dim, fallback.Dim)
	warningColour := graphicColour(palette.Warning, fallback.Warning)
	infoColour := graphicColour(palette.Info, fallback.Info)
	dangerColour := graphicColour(palette.Danger, fallback.Danger)

	compiledThemeValue := &compiledTheme{
		text:           foregroundSequence(palette.Text),
		dim:            foregroundSequence(palette.Dim),
		accent:         foregroundSequence(palette.Accent),
		userBackground: backgroundSequence(palette.UserBackground),
		noteBackground: backgroundSequence(palette.NoteBackground),
		success:        foregroundSequence(palette.Success),
		info:           foregroundSequence(palette.Info),
		warning:        foregroundSequence(palette.Warning),
		danger:         foregroundSequence(palette.Danger),
		heading:        foregroundSequence(palette.Heading),
		change:         foregroundSequence(palette.Change),
		link:           foregroundSequence(palette.Link),
		skill:          foregroundSequence(palette.Skill),
		inlineCode:     foregroundSequence(palette.InlineCode),
		codeType:       foregroundSequence(palette.CodeType),
		codeLiteral:    foregroundSequence(palette.CodeLiteral),
		codeOperator:   foregroundSequence(palette.CodeOperator),
		codeKeyword:    foregroundSequence(palette.CodeKeyword),
		codeFunction:   foregroundSequence(palette.CodeFunction),
		codeNumber:     foregroundSequence(palette.CodeNumber),
		codeComment:    foregroundSequence(palette.CodeComment),
		diffAdded:      foregroundSequence(palette.DiffAdded),
		diffRemoved:    foregroundSequence(palette.DiffRemoved),
		dimColour:      dimColour,
		warningColour:  warningColour,
		infoColour:     infoColour,
		dangerColour:   dangerColour,
		simulation:     simulationGradients[chosenBackground],
		recession:      recessions[chosenBackground],
		tool:           make(map[string]compiledToolAppearance),
	}
	for kind, configuredAppearance := range theme.Tool.Resolved() {
		appearance := compiledToolAppearance{name: string(configuredAppearance.Name)}
		if configuredAppearance.Paint != "" {
			appearance.paint = resolveToolPaint(compiledThemeValue, configuredAppearance.Paint)
			appearance.hasPaint = true
		}
		if configuredAppearance.Focus != "" {
			appearance.focusPaint = resolveToolPaint(compiledThemeValue, configuredAppearance.Focus)
			appearance.hasFocus = true
		}
		compiledThemeValue.tool[kind] = appearance
	}
	return compiledThemeValue
}

func resolveToolPaint(theme *compiledTheme, paint ToolPaint) string {
	switch string(paint) {
	case "text":
		return theme.text
	case "dim":
		return theme.dim
	case "accent":
		return theme.accent
	case "success":
		return theme.success
	case "info":
		return theme.info
	case "warning":
		return theme.warning
	case "danger":
		return theme.danger
	case "change":
		return theme.change
	case "skill":
		return theme.skill
	default:
		return foregroundSequence(Paint(paint))
	}
}

func ToolCallAppearance(kind string, fallbackName string, isReadOnly bool) (string, Style, Style) {
	appearance := activeTheme.Load().tool[kind]
	name := appearance.name
	if name == "" {
		name = fallbackName
	}
	nameStyle := themedForeground(func(theme *compiledTheme) string {
		if configuredAppearance, isKnown := theme.tool[kind]; isKnown && configuredAppearance.hasPaint {
			return configuredAppearance.paint
		}
		if isReadOnly {
			return theme.text
		}
		return theme.change
	})
	focusStyle := themedForeground(func(theme *compiledTheme) string {
		if configuredAppearance, isKnown := theme.tool[kind]; isKnown && configuredAppearance.hasFocus {
			return configuredAppearance.focusPaint
		}
		return theme.accent
	})
	return name, nameStyle, focusStyle
}

func graphicColour(value Paint, fallback Paint) color.RGBA {
	if plan, err := parsePaint(string(value)); err == nil && plan.hasColour {
		return plan.colour
	}

	fallbackPlan, _ := parsePaint(string(fallback))

	return fallbackPlan.colour
}

func DimColour() color.RGBA {
	return activeTheme.Load().dimColour
}

func ChangeColour() color.RGBA {
	return activeTheme.Load().warningColour
}

func InformationColour() color.RGBA {
	return activeTheme.Load().infoColour
}

func FailureColour() color.RGBA {
	return activeTheme.Load().dangerColour
}
