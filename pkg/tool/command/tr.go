package command

// The words of a custom tool's ending.
const (
	stoppedOutcome   = "The command stopped"                         // a command stopped because the user denied what it asked for, as in "The command stopped (user denied it)."
	exitedWithStatus = "the command exited with status %d"           // a command that ends with a non-zero status, as in "the command exited with status 2"
	exitNote         = "exit(%d)"                                    // the heading of a failed command's output, as in "exit(2)"
	signalNote       = "The command stopped (received %s)"           // a command killed by a signal, as in "The command stopped (received SIGSEGV)"
	signalNumberNote = "The command stopped (received signal %d)"    // a command killed by a signal with no name
	timeLimitNote    = "The command stopped (%s time limit reached)" // a command stopped at its time limit, as in "The command stopped (30s time limit reached)"
	escalationNote   = ". It ignored SIGTERM, so it was sent SIGKILL after %s"
	noFinish         = "the command ended without finishing"                 // a command that exits 0 without a finish
	editedNote       = "The user edited %s before approving. It is now:\n%s" // before the output, when the user changed a field that the command asked about
	exitedLate       = "the command exited with status %d after finishing"   // a command that finishes and then fails
)
