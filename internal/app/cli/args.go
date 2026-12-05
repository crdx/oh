package cli

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"

	"crdx.org/duckopt/v2"
	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/cycle"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/startup"
	"crdx.org/oh/internal/app/toolset"
	"crdx.org/oh/internal/app/tr"
)

const (
	stdinMarker      = "-"
	optionTerminator = "--"
	defaultCapFlags  = "rx"
	yoloOption       = "--yolo"
	settingOption    = "--set"
)

var usage = `
Usage:
    $0 [options] [-t <tool>]... [-s <setting>]... [<prompt>...]
    $0 --login [<provider>]
    $0 --usage [--json]
    $0 --list [--ignored]
    $0 --update [--ignored]
    $0 --ctl <command> [<args>...]

Options:
    -r, --resume [<session>]    Resume a stored session
    -m, --model [<model>]       Pick which model to use
    -c, --caps <flags>          Configure access rights
    -t, --tool <tool>           Replace current toolbox
    -s, --set <setting>         Override config setting
    -p, --print                 Stream in headless mode
        --from <session>        Fork a previous session
        --ctl                   Run maintenance command
        --demo                  Follow the white rabbit
        --yolo                  Run outside the sandbox
    -l, --list                  Show every usable model
    -u, --update                Refresh the model cache
    -L, --login                 Control provider logins
    -U, --usage                 View subscription usage
    -I, --ignored               Display ignored entries
    -f, --force                 Forcibly carry out task
    -J, --json                  Format output into JSON
    -v, --version               Print this version info
    -h, --help                  Print this help message
`

type inputFlags struct {
	IsControlling    bool     `docopt:"--ctl"`
	ControlCommand   string   `docopt:"<command>"`
	ControlArguments []string `docopt:"<args>"`
	Message          []string `docopt:"<prompt>"`
	Login            bool     `docopt:"--login"`
	Provider         string   `docopt:"<provider>"`
	Session          string   `docopt:"--resume"`
	IsSessionPicker  bool     `docopt:"-r"`
	IsForced         bool     `docopt:"--force"`
	SourceSession    string   `docopt:"--from"`
	Model            string   `docopt:"--model"`
	IsModelPicker    bool     `docopt:"-m"`
	Caps             string   `docopt:"--caps"`
	Tools            []string `docopt:"--tool"`
	Settings         []string `docopt:"--set"`
	IsPrinting       bool     `docopt:"--print"`
	IsDemoing        bool     `docopt:"--demo"`
	Usage            bool     `docopt:"--usage"`
	JSON             bool     `docopt:"--json"`
	Yolo             bool     `docopt:"--yolo"`
	List             bool     `docopt:"--list"`
	Update           bool     `docopt:"--update"`
	IsShowingIgnored bool     `docopt:"--ignored"`
	Version          bool     `docopt:"--version"`
}

type Input struct {
	inputFlags
}

type Options struct {
	Message        string
	Session        string
	IsForced       bool
	SourceSession  string
	Selection      model.Selection
	Caps           caps.Set
	GroupFlags     string
	WereCapsChosen bool
	Tools          []string
	AddedFiles     []startup.InitialFile
	Yolo           bool
	IsPrinting     bool
}

func Bind() *Input {
	originalArgs := os.Args
	arguments := splitShortFlagGroups(os.Args)
	isSessionPicker := false
	isModelPicker := false
	for i := 1; i < len(arguments); i++ {
		if arguments[i] == optionTerminator {
			break
		}

		switch {
		case (arguments[i] == "-r" || arguments[i] == "--resume") && (i+1 == len(arguments) || strings.HasPrefix(arguments[i+1], "-")):
			isSessionPicker = true
			arguments = append(arguments[:i], arguments[i+1:]...)
			i--
		case (arguments[i] == "-m" || arguments[i] == "--model") && (i+1 == len(arguments) || strings.HasPrefix(arguments[i+1], "-")):
			isModelPicker = true
			arguments = append(arguments[:i], arguments[i+1:]...)
			i--
		case arguments[i] == "-r" && i+1 < len(arguments) && !strings.HasPrefix(arguments[i+1], "-"):
			arguments[i] = "--resume"
		}
	}

	settings, rest := takeSettings(arguments[1:])
	os.Args = append([]string{arguments[0]}, rest...)
	defer func() { os.Args = originalArgs }()

	parsedFlags := duckopt.MustBind[inputFlags](usage, "$0")
	parsedFlags.Settings = append(settings, parsedFlags.Settings...)
	parsedFlags.IsSessionPicker = isSessionPicker
	parsedFlags.IsModelPicker = isModelPicker
	parsedFlags.Message = promptWithoutOptionTerminator(parsedFlags.Message)
	parsedFlags.Message = promptAfterStdinMarker(parsedFlags.Message)
	return &Input{inputFlags: *parsedFlags}
}

var shortOption = regexp.MustCompile(`(?m)^\s+-([A-Za-z]), --[a-z-]+( \[?<)?`)

func splitShortFlagGroups(arguments []string) []string {
	withoutValue, withOptionalValue := shortFlagsByValue()
	split := []string{arguments[0]}
	for index, argument := range arguments[1:] {
		if argument == optionTerminator {
			return append(split, arguments[index+1:]...)
		}

		letters, isShort := strings.CutPrefix(argument, "-")
		if !isShort || len(letters) < 2 || strings.HasPrefix(letters, "-") {
			split = append(split, argument)
			continue
		}

		flags := make([]string, 0, len(letters))
		valueFlag := ""
		isGroup := true
		for _, letter := range letters {
			switch {
			case strings.ContainsRune(withoutValue, letter):
				flags = append(flags, "-"+string(letter))
			case strings.ContainsRune(withOptionalValue, letter) && valueFlag == "":
				valueFlag = "-" + string(letter)
			default:
				isGroup = false
			}
		}
		if !isGroup {
			split = append(split, argument)
			continue
		}

		split = append(split, flags...)
		if valueFlag != "" {
			split = append(split, valueFlag)
		}
	}

	return split
}

func shortFlagsByValue() (string, string) {
	var withoutValue, withOptionalValue strings.Builder
	for _, match := range shortOption.FindAllStringSubmatch(usage, -1) {
		switch match[2] {
		case "":
			withoutValue.WriteString(match[1])
		case " [<":
			withOptionalValue.WriteString(match[1])
		}
	}

	return withoutValue.String(), withOptionalValue.String()
}

func promptWithoutOptionTerminator(words []string) []string {
	index := slices.Index(words, optionTerminator)
	if index == -1 {
		return words
	}

	return slices.Delete(words, index, index+1)
}

func promptAfterStdinMarker(words []string) []string {
	if len(words) > 0 && words[0] == stdinMarker {
		return words[1:]
	}

	return words
}

func (self Options) Resuming() bool {
	return self.Session != ""
}

func (self Options) StartingFromSession() bool {
	return self.SourceSession != ""
}

func (self Input) Parse(
	choices []model.Choice,
	seenModelsPath string,
	defaults model.Defaults,
	customGroupFlags ...string,
) (Options, error) {
	options := Options{
		Message:       strings.Join(self.Message, " "),
		Session:       self.Session,
		IsForced:      self.IsForced,
		SourceSession: self.SourceSession,
		Tools:         self.Tools,
		Yolo:          self.Yolo,
		IsPrinting:    self.IsPrinting,
	}

	if self.Model != "" {
		selection, err := model.ParseWrittenSelection(choices, seenModelsPath, self.Model, defaults)
		if err != nil {
			return options, err
		}
		options.Selection = selection
	}

	if self.Yolo {
		if err := RefuseConfinedCaps(self.Caps); err != nil {
			return options, err
		}
	}

	capFlags := self.Caps
	if capFlags == "" {
		capFlags = defaultCapFlags
	}

	allowedGroups := ""
	if len(customGroupFlags) > 0 {
		allowedGroups = customGroupFlags[0]
	}
	if options.Resuming() {
		allowedGroups = "abcdefghijklmnopqrstuvwxyz"
	}
	grantedCaps, grantedGroups, err := caps.ParseWithGroups(capFlags, allowedGroups)
	if err != nil {
		return options, err
	}
	options.Caps = grantedCaps
	options.GroupFlags = grantedGroups
	options.WereCapsChosen = self.Caps != ""

	if options.Resuming() && options.StartingFromSession() {
		return options, errors.New("a conversation cannot be resumed while another session supplies its context")
	}

	return options, nil
}

func RefuseConfinedCaps(flags string) error {
	for _, flag := range flags {
		if knownCap, isBuiltIn := caps.Named(string(flag)); isBuiltIn && caps.Unconfined().Has(knownCap) {
			return fmt.Errorf(
				"--yolo leaves %s always on, so --caps takes only %s and custom tool groups (got %q)",
				caps.Unconfined().Flags(),
				(caps.All() &^ caps.Unconfined()).Flags(),
				flags,
			)
		}
	}

	return nil
}

func (self Input) Check(isPromptPiped bool) error {
	if self.isResuming() && self.isChoosingModel() {
		return errors.New(tr.ResumedModelKept)
	}

	if self.isResuming() && len(self.Tools) > 0 {
		return errors.New(tr.ResumedToolboxKept)
	}

	if self.IsDemoing {
		if self.isResuming() || self.SourceSession != "" {
			return errors.New("the simulation keeps nothing, so it has no session to resume or fork")
		}

		if self.isChoosingModel() {
			return errors.New("the simulation answers in place of a model, so there is none to choose")
		}
	}

	if !self.IsPrinting {
		return nil
	}

	if self.IsSessionPicker || self.IsModelPicker {
		return errors.New("a headless session cannot open a picker; name the session or the model instead")
	}

	if err := toolset.RefuseOutsideHeadless(self.Tools); err != nil {
		return err
	}

	if len(self.Message) == 0 && self.SourceSession == "" && !isPromptPiped {
		return errors.New("a headless session needs a prompt")
	}

	return nil
}

func (self Input) isResuming() bool {
	return self.IsSessionPicker || self.Session != ""
}

func (self Input) isChoosingModel() bool {
	return self.IsModelPicker || self.Model != ""
}

func InheritedOptions(arguments []string, transition cycle.Transition) []string {
	var inheritedOptions []string
	if transition.Kind == cycle.Quit {
		return nil
	}
	if transition.Kind == cycle.NewSession && !slices.Contains(transition.Arguments, yoloOption) && IsYoloInherited(arguments) {
		inheritedOptions = append(inheritedOptions, yoloOption)
	}
	if isForceInherited(arguments) && !isForceInherited(transition.Arguments) {
		inheritedOptions = append(inheritedOptions, "--force")
	}
	for _, setting := range inheritedSettings(arguments) {
		inheritedOptions = append(inheritedOptions, settingOption+"="+setting)
	}
	return inheritedOptions
}

func inheritedSettings(arguments []string) []string {
	settings, _ := takeSettings(splitShortFlagGroups(append([]string{"oh"}, arguments...))[1:])
	return settings
}

func takeSettings(arguments []string) ([]string, []string) {
	var settings []string
	rest := make([]string, 0, len(arguments))
	for index := 0; index < len(arguments); index++ {
		argument := arguments[index]
		if argument == optionTerminator {
			return settings, append(rest, arguments[index:]...)
		}
		if setting, width := settingAt(arguments[index:]); width > 0 {
			settings = append(settings, setting)
			index += width - 1
			continue
		}

		rest = append(rest, argument)
		hasValue := index+1 < len(arguments) && !strings.HasPrefix(arguments[index+1], "-")
		if slices.Contains(valuedOptions, argument) || slices.Contains(optionalValuedOptions, argument) && hasValue {
			if index+1 < len(arguments) {
				rest = append(rest, arguments[index+1])
			}
			index++
		}
	}
	return settings, rest
}

func LeadingSettings(arguments []string) ([]string, []string) {
	var settings []string
	for {
		setting, width := settingAt(arguments)
		if width == 0 {
			return settings, arguments
		}
		settings = append(settings, setting)
		arguments = arguments[width:]
	}
}

func settingAt(arguments []string) (string, int) {
	if len(arguments) == 0 {
		return "", 0
	}

	argument := arguments[0]
	switch {
	case argument == "-s" || argument == settingOption:
		if len(arguments) < 2 {
			return "", 0
		}
		return arguments[1], 2
	case strings.HasPrefix(argument, settingOption+"="):
		return strings.TrimPrefix(argument, settingOption+"="), 1
	case strings.HasPrefix(argument, "-s") && !strings.HasPrefix(argument, "--"):
		return strings.TrimPrefix(argument, "-s"), 1
	}

	return "", 0
}

func isForceInherited(arguments []string) bool {
	arguments = splitShortFlagGroups(append([]string{"oh"}, arguments...))[1:]
	for index := 0; index < len(arguments); index++ {
		switch arguments[index] {
		case optionTerminator:
			return false
		case "-f", "--force":
			return true
		case "-c", "--caps", "-t", "--tool", "-s", "--set", "--from":
			index++
		}
	}
	return false
}

var (
	valuedOptions         = []string{"-c", "--caps", "-t", "--tool", "--from"}
	optionalValuedOptions = []string{"-m", "--model", "-r", "--resume"}
)

func IsYoloInherited(arguments []string) bool {
	return slices.Contains(arguments, yoloOption)
}

func OptionDescription(name string) string {
	for line := range strings.SplitSeq(usage, "\n") {
		names, description, hasDescription := strings.Cut(strings.TrimSpace(line), "  ")
		if !hasDescription {
			continue
		}
		for field := range strings.FieldsSeq(names) {
			if strings.TrimSuffix(field, ",") == name {
				return strings.TrimSpace(description)
			}
		}
	}

	return ""
}
