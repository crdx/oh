package turn

import "crdx.org/oh/pkg/agent"

const ContinueRequest agent.Kind = "continue_request"

const ContinueMessage = "No reply was returned; continue from where you stopped."

func ContinueRequestEvent() agent.Event {
	return agent.Event{Kind: ContinueRequest}
}

func ContinueNotice(event agent.Event) (string, bool) {
	if event.Kind != ContinueRequest {
		return "", false
	}

	return ContinueMessage, true
}
