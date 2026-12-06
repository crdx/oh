package sessions

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/session"

	"crdx.org/oh/internal/app/caps"
	"crdx.org/oh/internal/app/drops"
	"crdx.org/oh/internal/app/model"
	"crdx.org/oh/internal/app/stash"
	"crdx.org/oh/internal/app/store"
	"crdx.org/oh/internal/app/tr"
	"crdx.org/oh/internal/app/work"
)

const (
	sessionTranscriptName = "chat.md"
	forceFlag             = "-f"
	yoloFlag              = "--yolo"
)

type ForkSource struct {
	SourceChatPath  string
	DroppedChatName string
	sourceName      string
	userMessage     string
	events          []agent.Event
	isYolo          bool
	selection       model.Selection
	choice          *model.Choice
}

func forkedTranscriptName(sourceName string) string {
	return sourceName + "." + sessionTranscriptName
}

func forkSourcePrompt(sourceName string, transcriptPath string) string {
	return fmt.Sprintf(
		"This session was forked from %s.\n"+
			"Check %s's size first, then read its head and tail before continuing.\n"+
			"Its own opening message will say whether %s was forked from an earlier session.\n"+
			"If so, follow the chain to get the full context.",
		sourceName, transcriptPath, sourceName,
	)
}

func (self *ForkSource) GetInitialUserMessage(transcriptPath string) string {
	initialUserMessage := forkSourcePrompt(self.sourceName, transcriptPath)
	if self.userMessage != "" {
		initialUserMessage += "\n\n" + self.userMessage
	}
	return initialUserMessage
}

func (self *ForkSource) GetMessageWithChatAt(message string, transcriptPath string) string {
	placeholderPrompt := forkSourcePrompt(self.sourceName, self.DroppedChatName)
	resolvedPrompt := forkSourcePrompt(self.sourceName, transcriptPath)
	return strings.Replace(message, placeholderPrompt, resolvedPrompt, 1)
}

func (self *ForkSource) CopyChat(keeper *drops.Keeper) (string, error) {
	return keeper.CopyFile(self.SourceChatPath, self.DroppedChatName)
}

func (self *ForkSource) CopyStash(destination *stash.Store) error {
	return destination.CopyFrom(filepath.Dir(self.SourceChatPath))
}

func GetForkSource(directory string, workspace *work.Space, name string, userMessage string) (*ForkSource, error) {
	if name == "" {
		return nil, nil //nolint:nilnil // no name means no fork was asked for
	}

	storedSession, err := store.Read(directory, name)
	if err != nil {
		return nil, explainFormat(name, err)
	}
	if err := requireWorkspace(storedSession, workspace); err != nil {
		return nil, err
	}

	return &ForkSource{
		SourceChatPath:  filepath.Join(directory, storedSession.Name, sessionTranscriptName),
		DroppedChatName: forkedTranscriptName(storedSession.Name),
		sourceName:      storedSession.Name,
		userMessage:     userMessage,
		events:          storedSession.Events,
		isYolo:          storedSession.Meta.Yolo,
		selection:       ModelSelection(storedSession),
		choice:          storedSession.Meta.ModelChoice,
	}, nil
}

func (self *ForkSource) GetName() string {
	return self.sourceName
}

func (self *ForkSource) GetEvents() []agent.Event {
	return self.events
}

func (self *ForkSource) ChooseModel(
	requestedSelection model.Selection,
	choices []model.Choice,
	seenModelsPath string,
) (model.Selection, model.Choice, error) {
	selection := requestedSelection
	var frozenChoice *model.Choice
	if selection.Model == "" {
		selection = self.selection
		frozenChoice = self.choice
	}

	choice, err := modelChoice(frozenChoice, choices, seenModelsPath, selection)
	return selection, choice, err
}

func ForkedConfinement(wasYoloChosen bool, forkSource *ForkSource) bool {
	if forkSource == nil {
		return wasYoloChosen
	}

	return wasYoloChosen || forkSource.isYolo
}

func ForkedCaps(
	requestedCaps caps.Set,
	requestedGroups string,
	wereCapsChosen bool,
	customFlags string,
	forkSource *ForkSource,
) (caps.Set, string) {
	if forkSource == nil || wereCapsChosen {
		return requestedCaps, requestedGroups
	}

	lastCaps, found := caps.LastRecordedMode(forkSource.events)
	if !found {
		return requestedCaps, requestedGroups
	}

	lastGroups, sourceToolGroups, _ := caps.LastRecordedToolGroups(forkSource.events)
	var groups strings.Builder
	for _, flag := range customFlags {
		label := string(flag)
		isGranted := strings.Contains(requestedGroups, label)
		if _, isKnownToSource := sourceToolGroups[label]; isKnownToSource {
			isGranted = strings.Contains(lastGroups, label)
		}
		if isGranted {
			groups.WriteString(label)
		}
	}

	return lastCaps, groups.String()
}

func LoadForResume(directory string, workspace *work.Space, name string, isForced bool) (*store.Session, error) {
	if name == "" {
		return nil, nil //nolint:nilnil // no name means no fork was asked for
	}

	isRunning, err := session.IsInUse(directory, name)
	if err != nil {
		return nil, err
	}
	if isRunning {
		return nil, fmt.Errorf(tr.SessionRunning, name)
	}
	if session.IsArchived(directory, name) && !isForced {
		return nil, fmt.Errorf(tr.SessionArchived, name, forceFlag)
	}

	storedSession, err := store.Read(directory, name)
	if err != nil {
		return nil, explainFormat(name, err)
	}
	if err := requireWorkspace(storedSession, workspace); err != nil {
		return nil, err
	}
	if session.IsArchived(directory, name) {
		if err := session.Restore(directory, name); err != nil {
			return nil, err
		}
	}
	if !storedSession.CanResume() {
		return recoverIncompleteTurn(directory, storedSession)
	}

	return storedSession, nil
}

func recoverIncompleteTurn(directory string, storedSession *store.Session) (*store.Session, error) {
	recoveredSession, err := store.AbandonIncompleteTurn(directory, storedSession.Name, nil)
	if errors.Is(err, session.ErrInUse) {
		return nil, fmt.Errorf(tr.SessionRunning, storedSession.Name)
	}
	return recoveredSession, err
}

func requireWorkspace(storedSession *store.Session, workspace *work.Space) error {
	if workspace.IsAt(storedSession.Meta.WorkspaceDir) {
		return nil
	}

	return fmt.Errorf(
		tr.SessionElsewhere,
		storedSession.Name,
		storedSession.Meta.WorkspaceDir,
	)
}

func OpenWriter(directory string, resumedSession *store.Session, meta store.Meta) (*store.Writer, error) {
	if resumedSession == nil {
		return store.Create(directory, meta)
	}

	log, err := store.Open(directory, resumedSession.Name)
	if errors.Is(err, session.ErrInUse) {
		return nil, fmt.Errorf(tr.SessionRunning, resumedSession.Name)
	}

	return log, err
}

func ModelSelection(resumedSession *store.Session) model.Selection {
	if resumedSession == nil {
		return model.Selection{}
	}

	isFast, _ := model.LastRecordedFastMode(resumedSession.Events)

	return model.Selection{
		Provider: resumedSession.Meta.Provider,
		Model:    resumedSession.Meta.Model,
		Effort:   resumedSession.Meta.Effort,
		IsFast:   isFast,
	}
}

func ModelChoice(
	resumedSession *store.Session,
	choices []model.Choice,
	seenModelsPath string,
	selection model.Selection,
) (model.Choice, error) {
	var frozenChoice *model.Choice
	if resumedSession != nil {
		frozenChoice = resumedSession.Meta.ModelChoice
	}
	return modelChoice(frozenChoice, choices, seenModelsPath, selection)
}

func modelChoice(
	frozenChoice *model.Choice,
	choices []model.Choice,
	seenModelsPath string,
	selection model.Selection,
) (model.Choice, error) {
	if frozenChoice != nil {
		return *frozenChoice, nil
	}

	return model.Chosen(choices, seenModelsPath, selection.Provider, selection.Model)
}

func OpeningCaps(
	requestedCaps caps.Set,
	wereCapsChosen bool,
	resumedSession *store.Session,
	isYolo bool,
) (caps.Set, error) {
	alwaysOn := caps.Set(0)
	if isYolo {
		alwaysOn = caps.Unconfined()
	}
	requestedCaps |= alwaysOn
	if resumedSession == nil {
		return requestedCaps, nil
	}

	lastCaps, found := caps.LastRecordedMode(resumedSession.Events)
	if !found {
		return requestedCaps, nil
	}

	if wereCapsChosen && requestedCaps&^alwaysOn != lastCaps&^alwaysOn {
		return 0, fmt.Errorf(
			tr.ResumedModeMismatch,
			lastCaps.Flags(),
			requestedCaps.Flags(),
		)
	}

	return lastCaps, nil
}

func OpeningToolGroups(requestedGroups string, wereCapsChosen bool, resumedSession *store.Session) (string, error) {
	if resumedSession == nil {
		return requestedGroups, nil
	}

	lastGroups, _, found := caps.LastRecordedToolGroups(resumedSession.Events)
	if !found {
		return requestedGroups, nil
	}
	if wereCapsChosen && requestedGroups != lastGroups {
		return "", fmt.Errorf(
			tr.ResumedGroupsMismatch,
			lastGroups,
			requestedGroups,
		)
	}
	return lastGroups, nil
}

func OpeningConfinement(wasYoloChosen bool, resumedSession *store.Session) (bool, error) {
	if resumedSession == nil {
		return wasYoloChosen, nil
	}

	if wasYoloChosen && !resumedSession.Meta.Yolo {
		return false, fmt.Errorf(tr.ResumedSandboxed, yoloFlag)
	}

	return resumedSession.Meta.Yolo, nil
}

func ResumeCommand(programPath string, name string) string {
	return fmt.Sprintf("%s -r %s", filepath.Base(programPath), name)
}
