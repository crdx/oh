package protocol

// The words of a custom tool's ending.
const (
	ExitedWithStatus = "the command exited with status %d"           // a command that ends with a non-zero status, as in "the command exited with status 2"
	ExitNote         = "exit(%d)"                                    // the heading of a failed command's output, as in "exit(2)"
	SignalNote       = "The command stopped (received %s)"           // a command killed by a signal, as in "The command stopped (received SIGSEGV)"
	SignalNumberNote = "The command stopped (received signal %d)"    // a command killed by a signal with no name
	TimeLimitNote    = "The command stopped (%s time limit reached)" // a command stopped at its time limit, as in "The command stopped (30s time limit reached)"
	EscalationNote   = ". It ignored SIGTERM, so it was sent SIGKILL after %s"
)

// The failures of the protocol, on either side.
const (
	Unreadable  = "unreadable message: %s"                            // when a line is not a JSON object, with the line
	Missing     = "no %s"                                             // when a message lacks a key, as in "no arguments"
	NotAMessage = "stdout line is not a message: %s"                  // when a tool writes anything but a message to stdout
	NoFinish    = "the command ended without finishing"               // a command that exits 0 without a finish
	ExitedLate  = "the command exited with status %d after finishing" // a command that finishes and then fails
)
