package agent

// The words of a failure row. A row starts with a capital, as in "HTTP 503: upstream gone". The
// endpoint's own words start a row unchanged, as in "remote: model overloaded".
const (
	remoteLinePrefix      = "remote: "       // before each line of a failure that is only the endpoint's words
	streamFailureFallback = "endpoint error" // when the endpoint reports an error mid-response with no words
	timeoutText           = "timed out"      // when a request runs past its deadline
	httpStatusText        = "HTTP %d"        // a refused request, as in "HTTP 503: upstream connect error"
)

// The failures that every wire reports in the same words. Each wire keeps its own sentinel error.
const (
	ResponseCutShort = "response cut short"   // when the endpoint ends a response early, such as at its token limit
	UnreadableReply  = "unreadable reply: %s" // when a stream event is not JSON, with the event, as in "unreadable reply: this is not JSON"
)
