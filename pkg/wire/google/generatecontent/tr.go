package generatecontent

// The failures that only Gemini reports. Each reason is Gemini's own code, such as SAFETY or
// RECITATION. The "because" forms add Gemini's own explanation.
const (
	malformedCall           = "malformed function call"     // when Gemini cannot parse its own tool call
	malformedCallBecause    = "malformed function call: %s" // as malformedCall, with Gemini's explanation
	stoppedFor              = "stopped for %s"              // when Gemini stops a response, as in "stopped for SAFETY"
	stoppedForBecause       = "stopped for %s: %s"          // as in "stopped for RECITATION: too familiar"
	promptRefusedFor        = "prompt refused for %s"       // when Gemini refuses the prompt, as in "prompt refused for PROHIBITED_CONTENT"
	promptRefusedForBecause = "prompt refused for %s: %s"   // as promptRefusedFor, with Gemini's explanation
)
