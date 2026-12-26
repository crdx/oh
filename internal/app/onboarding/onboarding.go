package onboarding

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/strutil"

	"crdx.org/oh/internal/app/backend"
	"crdx.org/oh/internal/app/config"
	"crdx.org/oh/internal/app/link"
	"crdx.org/oh/internal/app/location"
	"crdx.org/oh/internal/app/menu"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/auth"
	"crdx.org/oh/internal/browser"
	"crdx.org/oh/pkg/provider/anthropic"
	"crdx.org/oh/pkg/provider/codex"
	"crdx.org/oh/pkg/provider/opencodego"
	"crdx.org/oh/pkg/ui/escape"
	"crdx.org/oh/pkg/ui/style"
	"crdx.org/oh/pkg/ui/tty"
)

var ErrCancelled = menu.ErrCancelled

var ErrNobodyToAsk = errors.New(tr.NoPrintModel)

const (
	chatGPTName    = "ChatGPT"
	anthropicName  = "Anthropic"
	openCodeGoName = "OpenCode Go"
	simulatorName  = "Simulator"

	simulationIdentifier = "simulation"

	validationModel           = "validation"
	validationWire            = agent.CompletionsWire
	validationEffort          = "none"
	validationMaxOutputTokens = 1
)

const (
	stepMark    = "→"
	successMark = "✓"
	failureMark = "✗"
	noteGap     = "  "
	openingRule = "─"
)

const (
	typingInterval = 32 * time.Millisecond
	drowsyInterval = 110 * time.Millisecond
	ruleInterval   = 16 * time.Millisecond
	clauseRest     = 180 * time.Millisecond
	sentenceRest   = 360 * time.Millisecond
	wakingRest     = 600 * time.Millisecond
)

var openCodeGoPrompt = fmt.Sprintf(tr.KeyEntryPrompt, openCodeGoName)

type credential struct {
	presence      string
	renewal       string
	removal       string
	addition      string
	withdrawal    string
	failure       string
	changeFailure string
}

var oauthSignIn = credential{
	presence:      tr.SignInPresence,
	renewal:       tr.SignInRenewal,
	removal:       tr.SignInRemoval,
	addition:      tr.SignInAddition,
	withdrawal:    tr.SignInWithdrawal,
	failure:       tr.SignInFailure,
	changeFailure: tr.SignInChangeFailure,
}

var apiKey = credential{
	presence:      tr.KeyPresence,
	renewal:       tr.KeyRenewal,
	removal:       tr.KeyRemoval,
	addition:      tr.KeyAddition,
	withdrawal:    tr.KeyWithdrawal,
	failure:       tr.KeyFailure,
	changeFailure: tr.KeyChangeFailure,
}

func (self credential) listActions() []string {
	return []string{self.renewal, self.removal, tr.DoNothing}
}

type provider struct {
	name       string
	identifier string
	note       string
	credential credential
}

var providers = []provider{
	{name: chatGPTName, identifier: model.CodexProvider, note: tr.OAuthNote, credential: oauthSignIn},
	{name: anthropicName, identifier: model.AnthropicProvider, note: tr.OAuthNote, credential: oauthSignIn},
	{name: openCodeGoName, identifier: model.OpencodeGoProvider, note: tr.KeyNote, credential: apiKey},
}

var simulation = provider{name: simulatorName, identifier: simulationIdentifier, note: tr.SimulatorNote}

type Options struct {
	Input            *os.File
	Output           io.Writer
	EndpointURL      string
	IsModelRequested bool
	ResumedSession   string
	SourceSession    string
	Settings         config.Config
	IsPrinting       bool
}

func PrepareConfig(options Options) (bool, error) {
	configPath := location.GetConfigFile()
	settings := options.Settings
	if !isRequired(options, settings.Agent.GetRotation()) {
		return false, nil
	}

	if options.IsPrinting {
		return false, ErrNobodyToAsk
	}

	modelCachePath := location.GetModelCachePath()
	seenModelsPath := location.GetSeenModelsPath()
	pause, stopPausing, err := prepareTypingPause(options.Input, options.Output)
	if err != nil {
		return false, err
	}
	harry := wizard{
		isSimulationOffered: true,
		defaults:            settings.Defaults.ForSelections(),

		output:      options.Output,
		pause:       pause,
		stopPausing: stopPausing,
		choose: func(prompt string, labels []string) (int, error) {
			return menu.ChooseIndex(options.Input, options.Output, prompt, labels)
		},
		login:       login(options.Input, options.Output),
		openBrowser: browser.Open,
		refreshModels: func() error {
			endpoints := backend.EndpointSettings{
				OverrideURL: options.EndpointURL,
				OllamaHost:  settings.Provider.Ollama.Host,
			}

			return model.Update(io.Discard, options.EndpointURL, modelCachePath, seenModelsPath,
				func(ctx context.Context, providerName string) ([]agent.Model, error) {
					return backend.ListModels(ctx, providerName, endpoints)
				}, false)
		},
		getModels: func() []model.Choice { return model.ListChoices(modelCachePath) },
		setInitialModel: func(selection string) error {
			_, err := setInitialModel(configPath, selection)
			return err
		},
	}

	if err := harry.castSpell(); err != nil {
		return false, err
	}

	return harry.isGoingToHogwarts, nil
}

func isRequired(options Options, configuredModels []string) bool {
	return options.EndpointURL == "" && !options.IsModelRequested && options.ResumedSession == "" &&
		options.SourceSession == "" && len(configuredModels) == 0
}

func Login(providerName string, terminal *os.File, output io.Writer) error {
	harry := wizard{
		output: output,
		choose: func(prompt string, labels []string) (int, error) {
			return menu.ChooseIndex(terminal, output, prompt, labels)
		},
		login:                 login(terminal, output),
		logout:                removeCredentials,
		isLoggedIn:            backend.IsLoggedIn,
		openBrowser:           browser.Open,
		isManagingCredentials: true,
	}

	_, err := harry.chooseProvider(providerName)
	return err
}

type wizard struct {
	output          io.Writer
	choose          func(string, []string) (int, error)
	login           func(provider, func(string)) error
	logout          func(provider) error
	isLoggedIn      func(string) bool
	openBrowser     func(string) error
	pause           func(time.Duration) bool
	stopPausing     func()
	refreshModels   func() error
	getModels       func() []model.Choice
	setInitialModel func(string) error
	defaults        model.Defaults

	isOpeningSkipped      bool
	isSimulationOffered   bool
	isGoingToHogwarts     bool
	isManagingCredentials bool
}

func (self *wizard) castSpell() error {
	if err := self.openScreen(); err != nil {
		return err
	}

	chosenProvider, err := self.chooseProvider("")
	if err != nil {
		return err
	}

	if chosenProvider.identifier == simulationIdentifier {
		self.isGoingToHogwarts = true
		return self.sayFarewell()
	}

	if err := self.refreshModels(); err != nil {
		return fmt.Errorf("find models: %w", err)
	}

	choices := filterChoicesForProvider(self.getModels(), chosenProvider.identifier)
	if len(choices) == 0 {
		return fmt.Errorf(tr.NoModelsAvailable, chosenProvider.name)
	}

	chosenIndex, err := self.choose(tr.ModelPrompt, listModelLabels(choices))
	if err != nil {
		return err
	}

	choice := choices[chosenIndex]
	effort := self.defaults.ChooseEffort(choice.EffortLevels)
	if effort == "" && !choice.IsEffortless() {
		return fmt.Errorf("model %s has no recognised effort levels", choice.ID)
	}

	selection := model.Selection{
		Provider: choice.Provider,
		Model:    choice.ID,
		Effort:   effort,
		IsFast:   self.defaults.IsFastFor(choice.Provider),
	}
	if err := self.setInitialModel(selection.String()); err != nil {
		return err
	}

	return self.sayFarewell()
}

func (self *wizard) sayFarewell() error {
	_, err := fmt.Fprintf(self.output, "\n%s %s\n", style.Success(successMark), style.Subtle(tr.Farewell))
	return err
}

func (self *wizard) openScreen() error {
	if self.stopPausing != nil {
		defer self.stopPausing()
	}

	width := max(style.MeasureWidth(joinAside(tr.Greeting, tr.GreetingAside)), style.MeasureWidth(joinAside(tr.Introduction, "")))

	if err := self.speakOut(tr.Greeting, tr.GreetingAside); err != nil {
		return err
	}

	self.rest(wakingRest)

	if err := self.speakOut(tr.Introduction, ""); err != nil {
		return err
	}

	if err := self.typeOut(style.Rule(strings.Repeat(openingRule, width)), ruleInterval); err != nil {
		return err
	}

	_, err := io.WriteString(self.output, "\n\n")
	return err
}

func joinAside(text string, aside string) string {
	return strutil.JoinNonEmpty(text, aside)
}

func (self *wizard) speakOut(text string, aside string) error {
	if err := self.typeOut(text, typingInterval); err != nil {
		return err
	}

	if aside != "" {
		if _, err := io.WriteString(self.output, " "); err != nil {
			return err
		}
		if err := self.typeOut(style.Greeting(aside), drowsyInterval); err != nil {
			return err
		}
	}

	_, err := io.WriteString(self.output, "\n")
	return err
}

func chooseRest(character rune) time.Duration {
	switch character {
	case ',', ';', ':':
		return clauseRest
	case '.', '?', '!':
		return sentenceRest
	default:
		return 0
	}
}

func (self *wizard) rest(interval time.Duration) {
	if !self.isOpeningSkipped && self.pause != nil && self.pause(interval) {
		self.isOpeningSkipped = true
	}
}

func (self *wizard) typeOut(text string, interval time.Duration) error {
	if self.isOpeningSkipped {
		_, err := io.WriteString(self.output, text)
		return err
	}

	for at := 0; at < len(text); {
		end := at
		for end < len(text) && text[end] == '\x1b' {
			end = escape.GetEnd(text, end)
		}

		hasCharacter := end < len(text)
		if hasCharacter {
			_, size := utf8.DecodeRuneInString(text[end:])
			end += size
		}

		if _, err := io.WriteString(self.output, text[at:end]); err != nil {
			return err
		}
		if hasCharacter {
			character, _ := utf8.DecodeLastRuneInString(text[:end])
			self.rest(interval + chooseRest(character))
		}
		if self.isOpeningSkipped {
			_, err := io.WriteString(self.output, text[end:])
			return err
		}

		at = end
	}

	return nil
}

func prepareTypingPause(input *os.File, output io.Writer) (func(time.Duration) bool, func(), error) {
	if !tty.Is(input) || !tty.Is(output) {
		return nil, func() {}, nil
	}

	restoreEcho, err := tty.SuppressEcho(input)
	if err != nil {
		return nil, nil, err
	}
	pause, stopReading := enterPause(input)
	stop := func() {
		stopReading()
		restoreEcho()
	}

	return pause, stop, nil
}

func enterPause(input *os.File) (func(time.Duration) bool, func()) {
	reader := tty.NewReader(input)
	enterPress := make(chan struct{})
	readingCompletion := make(chan struct{})

	go func() {
		defer close(readingCompletion)
		var character [1]byte
		for {
			count, err := reader.Read(character[:])
			if err != nil {
				return
			}
			if count == 1 && (character[0] == '\r' || character[0] == '\n') {
				close(enterPress)
				return
			}
		}
	}()

	pause := func(interval time.Duration) bool {
		timer := time.NewTimer(interval)
		defer timer.Stop()

		select {
		case <-enterPress:
			return true
		case <-timer.C:
			return false
		}
	}
	stop := func() {
		reader.Stop()
		<-readingCompletion
		reader.Close()
	}

	return pause, stop
}

func listModelLabels(choices []model.Choice) []string {
	labels := make([]string, len(choices))
	notes := make([]string, len(choices))

	for i, choice := range choices {
		labels[i] = choice.Name
		if labels[i] == "" {
			labels[i] = choice.ID
		} else {
			notes[i] = choice.ID
		}
	}

	return alignLabels(labels, notes)
}

func alignLabels(labels []string, notes []string) []string {
	column := 0
	for i, label := range labels {
		if notes[i] != "" {
			column = max(column, style.MeasureWidth(label))
		}
	}

	alignedLabels := make([]string, len(labels))
	for i, label := range labels {
		alignedLabels[i] = label
		if notes[i] != "" {
			padding := strings.Repeat(" ", column-style.MeasureWidth(label))
			alignedLabels[i] = label + padding + noteGap + style.Qualifier(notes[i])
		}
	}

	return alignedLabels
}

func (self *wizard) chooseProvider(providerName string) (provider, error) {
	if providerName != "" {
		chosenProvider, found := findProvider(providerName)
		if !found {
			return provider{}, fmt.Errorf(
				tr.UnknownProviderName,
				providerName,
				strings.Join(model.ListLoginProviderNames(), ", "),
			)
		}
		return chosenProvider, self.useProvider(chosenProvider, false)
	}

	candidates := self.listCandidateProviders()
	labels := listProviderLabels(candidates)

	for {
		chosenIndex, err := self.choose(tr.ProviderPrompt, labels)
		if err != nil {
			return provider{}, err
		}

		chosenProvider := candidates[chosenIndex]
		if chosenProvider.identifier == simulationIdentifier {
			return chosenProvider, nil
		}

		if err := self.useProvider(chosenProvider, true); err == nil {
			return chosenProvider, nil
		} else if self.isManagingCredentials && errors.Is(err, menu.ErrCancelled) {
			if _, writeErr := fmt.Fprintln(self.output); writeErr != nil {
				return provider{}, writeErr
			}
		} else if _, writeErr := fmt.Fprintf(
			self.output,
			"%s\n\n",
			style.Failure(failureMark+" "+self.formatProviderFailure(chosenProvider), err),
		); writeErr != nil {
			return provider{}, writeErr
		}
	}
}

func (self *wizard) formatProviderFailure(chosenProvider provider) string {
	if self.isManagingCredentials {
		return chosenProvider.credential.changeFailure
	}

	return chosenProvider.credential.failure
}

func (self *wizard) listCandidateProviders() []provider {
	candidates := append([]provider(nil), providers...)

	if self.isManagingCredentials {
		for i := range candidates {
			if self.isProviderLoggedIn(candidates[i]) {
				candidates[i].note += " · " + candidates[i].credential.presence
			}
		}
	}

	if !self.isSimulationOffered {
		return candidates
	}

	return append(candidates, simulation)
}

func listProviderLabels(candidates []provider) []string {
	labels := make([]string, len(candidates))
	notes := make([]string, len(candidates))

	for i, candidate := range candidates {
		labels[i] = candidate.name
		if candidate.identifier == simulationIdentifier {
			labels[i] = style.Simulation(candidate.name)
		}
		notes[i] = candidate.note
	}

	return alignLabels(labels, notes)
}

func findProvider(identifier string) (provider, bool) {
	for _, candidate := range providers {
		if candidate.identifier == identifier {
			return candidate, true
		}
	}
	return provider{}, false
}

func (self *wizard) isProviderLoggedIn(chosenProvider provider) bool {
	return self.isLoggedIn != nil && self.isLoggedIn(chosenProvider.identifier)
}

func (self *wizard) useProvider(chosenProvider provider, shouldSeparate bool) error {
	if self.isManagingCredentials && self.isProviderLoggedIn(chosenProvider) {
		return self.manageProvider(chosenProvider, shouldSeparate)
	}

	return self.authenticate(chosenProvider, shouldSeparate)
}

func (self *wizard) manageProvider(chosenProvider provider, shouldSeparate bool) error {
	if shouldSeparate {
		if _, err := fmt.Fprintln(self.output); err != nil {
			return err
		}
	}

	actions := chosenProvider.credential.listActions()
	chosenAction, err := self.choose(fmt.Sprintf(tr.ProviderActionPrompt, chosenProvider.name), actions)
	if err != nil {
		return err
	}
	switch actions[chosenAction] {
	case chosenProvider.credential.renewal:
		return self.authenticate(chosenProvider, true)
	case tr.DoNothing:
		return ErrCancelled
	}

	if _, err := fmt.Fprintln(self.output); err != nil {
		return err
	}
	if err := self.logout(chosenProvider); err != nil {
		return err
	}
	_, err = fmt.Fprintf(
		self.output,
		"%s %s\n\n",
		style.Success(successMark),
		fmt.Sprintf(chosenProvider.credential.withdrawal, style.Subject(chosenProvider.name)),
	)
	return err
}

func (self *wizard) authenticate(chosenProvider provider, shouldSeparate bool) error {
	if shouldSeparate {
		if _, err := fmt.Fprintln(self.output); err != nil {
			return err
		}
	}

	err := self.login(chosenProvider, func(address string) {
		_, _ = fmt.Fprintf(
			self.output,
			"%s %s\n\n%s\n\n",
			style.Info(stepMark),
			fmt.Sprintf(tr.OpeningBrowser, style.Subject(chosenProvider.name)),
			link.RenderURL(style.Link(address), address),
		)

		if self.openBrowser != nil {
			if err := self.openBrowser(address); err != nil {
				_, _ = fmt.Fprintf(self.output, "%s\n", style.Failure("%s", err))
				_, _ = fmt.Fprintf(self.output, "%s\n\n", style.Subtle(tr.BrowserHint))
			}
		}

		_, _ = fmt.Fprintf(self.output, "%s\n\n", style.Subtle(tr.PasteHint))
	})
	if err != nil {
		return err
	}

	_, err = fmt.Fprintf(
		self.output,
		"%s %s\n\n",
		style.Success(successMark),
		fmt.Sprintf(chosenProvider.credential.addition, style.Subject(chosenProvider.name)),
	)
	return err
}

func filterChoicesForProvider(choices []model.Choice, providerName string) []model.Choice {
	matchingChoices := make([]model.Choice, 0, len(choices))
	for _, choice := range choices {
		if choice.Provider == providerName {
			matchingChoices = append(matchingChoices, choice)
		}
	}
	return matchingChoices
}

func removeCredentials(chosenProvider provider) error {
	return auth.Update(auth.GetPath(), func(credentials *auth.Credentials) error {
		switch chosenProvider.identifier {
		case model.CodexProvider:
			credentials.Codex = nil
		case model.AnthropicProvider:
			credentials.Anthropic = nil
		case model.OpencodeGoProvider:
			credentials.OpenCodeGo = nil
		default:
			return fmt.Errorf("unknown provider %q", chosenProvider.identifier)
		}

		return nil
	})
}

func login(terminal *os.File, output io.Writer) func(provider, func(string)) error {
	return func(chosenProvider provider, presentAddress func(string)) error {
		switch chosenProvider.identifier {
		case model.CodexProvider:
			return loginWithRedirect(terminal, func(ctx context.Context, redirects <-chan string) error {
				return codex.LoginWithRedirect(ctx, presentAddress, redirects)
			})
		case model.AnthropicProvider:
			return loginWithRedirect(terminal, func(ctx context.Context, redirects <-chan string) error {
				return anthropic.LoginWithRedirect(ctx, presentAddress, redirects)
			})
		case model.OpencodeGoProvider:
			return loginOpenCodeGo(terminal, output)
		default:
			return fmt.Errorf("unknown provider %q", chosenProvider.identifier)
		}
	}
}

func loginWithRedirect(
	input *os.File,
	authenticate func(context.Context, <-chan string) error,
) error {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	redirects := make(chan string, 1)
	go func() {
		redirect, err := tty.ReadLine(ctx, input)
		if err == nil {
			redirects <- redirect
		}
	}()

	return authenticate(ctx, redirects)
}

func loginOpenCodeGo(terminal *os.File, output io.Writer) error {
	return storeOpenCodeGoKey(terminal, output, opencodego.GetCredentialsPath(), validateOpenCodeGoKey)
}

func storeOpenCodeGoKey(
	input io.Reader,
	output io.Writer,
	path string,
	validateKey func(string) error,
) error {
	key, err := readOpenCodeGoKey(input, output)
	if err != nil {
		return err
	}
	if err := validateKey(key); err != nil {
		return fmt.Errorf("validate OpenCode Go API key: %w", err)
	}
	return opencodego.SaveKeyAt(path, key)
}

func validateOpenCodeGoKey(key string) error {
	return validateOpenCodeGoKeyAt(key, opencodego.UsageEndpointURL)
}

func validateOpenCodeGoKeyAt(key string, usageURL string) error {
	client, err := opencodego.New(
		opencodego.EndpointURL, key, validationModel, validationWire, validationEffort, validationMaxOutputTokens,
	)
	if err != nil {
		return err
	}
	client.UsageURL = usageURL
	_, err = client.ReportUsageWindows(context.Background())
	return err
}

func readOpenCodeGoKey(input io.Reader, output io.Writer) (string, error) {
	if _, err := fmt.Fprint(output, style.Prompt(openCodeGoPrompt)); err != nil {
		return "", err
	}

	line, err := bufio.NewReader(input).ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", fmt.Errorf("read API key: %w", err)
	}

	key := strings.TrimSpace(line)
	if key == "" {
		return "", fmt.Errorf(tr.EmptyKeyEntry, openCodeGoName)
	}

	return key, nil
}
