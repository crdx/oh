package messages

import "crdx.org/oh/pkg/wire/anthropic/thread"

func (self request) buildConversation() thread.Conversation {
	return thread.Conversation{
		Fingerprint: string(encodeItem(struct {
			Model    string         `json:"model"`
			Cache    *cacheControl  `json:"cache_control"`
			System   []textBlock    `json:"system"`
			Tools    []functionTool `json:"tools"`
			Thinking *thinking      `json:"thinking"`
			Output   *outputConfig  `json:"output_config"`
		}{self.Model, self.Cache, self.System, self.Tools, self.Thinking, self.Output})),
		Messages: self.Messages,
	}
}

func (self request) applyAttempt(attempt thread.Attempt) request {
	self.Messages = attempt.Messages
	self.Thread = attempt.Parameter
	if attempt.IsContinuation() {
		self.System = nil
		self.Tools = nil
	}

	return self
}
