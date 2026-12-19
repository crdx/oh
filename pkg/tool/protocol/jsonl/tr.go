package jsonl

// The failures of the jsonl protocol, on either side.
const (
	NoStart     = "nothing sent"                                      // when stdin closes before the first message
	NotAStart   = "first message must be a start, not %q"             // when the first message is of another type
	Unanswered  = "call ended before the reply"                       // when stdin closes while a request waits
	Unreadable  = "unreadable message: %s"                            // when a line is not a JSON object, with the line
	Missing     = "no %s"                                             // when a message lacks a key, as in "no arguments"
	NotAMessage = "stdout line is not a message: %s"                  // when a tool writes anything but a message to stdout
	NobodyToAsk = "nobody to ask"                                     // the refusal when a tool asks and no one can answer
	Unsupported = "%q not supported"                                  // the error in the reply to a request oh does not know
	NoFinish    = "the command ended without finishing"               // a command that exits 0 without a finish
	ExitedLate  = "the command exited with status %d after finishing" // a command that finishes and then fails
)
