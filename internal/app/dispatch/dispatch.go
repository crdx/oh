package dispatch

import (
	"fmt"
	"strings"

	"crdx.org/oh/internal/app/slash"
	"crdx.org/oh/pkg/agent"
	"crdx.org/oh/pkg/ui/overlay"
)

type Result int

const (
	commandNotFoundMessage = "Command not found"
	printOnlyMessage       = "Only snippets that send a prompt run in print mode"
	sendAsMessageHint      = " (prepend a space to send)"
	snippetNotFoundMessage = "Snippet not found"
	snippetPrefix          = "//"
)

const (
	Proceed Result = iota
	Handled
	PromptSent
	Rejected
)

type Actions struct {
	EmitEvent                 func(agent.Event)
	SendPrompt                func(string)
	ShowDialog                func(overlay.Content)
	ShowFeedback              func(string, agent.Status)
	ShowIndentedFeedback      func(string, agent.Status, int)
	ShowListingFeedback       func(string, agent.Status)
	ShowPlainFeedback         func(string)
	ShowPlainIndentedFeedback func(string, int)
	ShowPlainListingFeedback  func(string)
}

func IsLiteralSlash(message string) bool {
	return strings.HasPrefix(message, " ") && strings.HasPrefix(strings.TrimLeft(message, " "), "/")
}

func Handle(registry slash.Registry, actions Actions, message string) (Result, string) {
	if IsLiteralSlash(message) {
		return Proceed, ""
	}

	invocation, found := registry.Find(message)
	if found {
		isPromptSent := false
		sendPrompt := actions.SendPrompt
		actions.SendPrompt = func(prompt string) {
			isPromptSent = true
			sendPrompt(prompt)
		}
		if err := invocation.Command.Run(actions, invocation.Arguments); err != nil {
			return Rejected, slash.FormatError(invocation, err) + sendAsMessageHint
		}
		if isPromptSent {
			return PromptSent, ""
		}
		return Handled, ""
	}

	if failure := notFound(registry, message); failure != "" {
		return Rejected, failure
	}
	return Proceed, ""
}

func ExpandPrompt(registry slash.Registry, message string) (string, string) {
	if IsLiteralSlash(message) {
		return strings.TrimSpace(message), ""
	}

	invocation, found := registry.Find(message)
	if found {
		expansion, isExpandable, err := invocation.Expand()
		if !isExpandable {
			return "", fmt.Sprintf("%s: %s%s", printOnlyMessage, invocation.Name, sendAsMessageHint)
		}
		if err != nil {
			return "", slash.FormatError(invocation, err) + sendAsMessageHint
		}
		return expansion, ""
	}

	if failure := notFound(registry, message); failure != "" {
		return "", failure
	}
	return message, ""
}

func notFound(registry slash.Registry, message string) string {
	name, isCommand := registry.FindCommandName(message)
	if !isCommand {
		return ""
	}

	notFoundMessage := commandNotFoundMessage
	if strings.HasPrefix(name, snippetPrefix) {
		notFoundMessage = snippetNotFoundMessage
	}
	return fmt.Sprintf("%s: %s%s", notFoundMessage, name, sendAsMessageHint)
}

func (self Actions) Emit(event agent.Event) {
	self.EmitEvent(event)
}

func (self Actions) Send(message string) {
	self.SendPrompt(message)
}

func (self Actions) OpenDialog(content overlay.Content) {
	self.ShowDialog(content)
}

func (self Actions) ShowNotice(message string) {
	self.ShowFeedback(message, agent.InfoStatus)
}

func (self Actions) ShowNoticeIndented(message string, continuationIndent int) {
	self.ShowIndentedFeedback(message, agent.InfoStatus, continuationIndent)
}

func (self Actions) ShowNoticeListing(message string) {
	self.ShowListingFeedback(message, agent.InfoStatus)
}

func (self Actions) ShowPlainNotice(message string) {
	self.ShowPlainFeedback(message)
}

func (self Actions) ShowPlainNoticeIndented(message string, continuationIndent int) {
	self.ShowPlainIndentedFeedback(message, continuationIndent)
}

func (self Actions) ShowPlainNoticeListing(message string) {
	self.ShowPlainListingFeedback(message)
}

func (self Actions) ShowSuccess(message string) {
	self.ShowFeedback(message, agent.SuccessStatus)
}
