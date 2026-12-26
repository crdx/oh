package turn

import "crdx.org/oh/pkg/agent"

const ContinueRequest agent.Kind = "continue_request"

const ContinueMessage = "No reply was returned; continue from where you stopped."

func BuildContinueRequestEvent() agent.Event {
	return agent.Event{Kind: ContinueRequest}
}

func FormatContinueNotice(event agent.Event) (string, bool) {
	if event.Kind != ContinueRequest {
		return "", false
	}

	return ContinueMessage, true
}
