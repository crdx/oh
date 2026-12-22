package command

// The words of a custom tool's ending.
const (
	exitedWithStatus = "the command exited with status %d"           // a command that ends with a non-zero status, as in "the command exited with status 2"
	exitNote         = "exit(%d)"                                    // the heading of a failed command's output, as in "exit(2)"
	signalNote       = "The command stopped (received %s)"           // a command killed by a signal, as in "The command stopped (received SIGSEGV)"
	signalNumberNote = "The command stopped (received signal %d)"    // a command killed by a signal with no name
	timeLimitNote    = "The command stopped (%s time limit reached)" // a command stopped at its time limit, as in "The command stopped (30s time limit reached)"
	escalationNote   = ". It ignored SIGTERM, so it was sent SIGKILL after %s"
	noFinish         = "the command ended without finishing"               // a command that exits 0 without a finish
	exitedLate       = "the command exited with status %d after finishing" // a command that finishes and then fails
)

// Why oh cannot draw a frame that a command sent. The model reads these. A size failure names the
// panel size.
const (
	// As in "60 rows do not fit; the panel is 37 columns by 46 rows".
	frameTooTall = "%d rows do not fit; the panel is %d columns by %d rows"
	// As in "row 3 is 90 columns wide; the panel is 37 columns by 46 rows".
	frameTooWide = "row %d is %d columns wide; the panel is %d columns by %d rows"
	// As in "row 2 holds a control character", for a tab, an escape sequence or the like.
	frameControl = "row %d holds a control character"
	titleControl = "the title holds a control character"
)
