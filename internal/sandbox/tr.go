package sandbox

// The explanation when a command stops before it ends. The parts join into one message, as in "The
// command stopped because the user pressed escape. It ran for 12s".
const (
	commandStopped   = "The command stopped"          // the outcome, which a cause can follow
	reachedTimeLimit = "it reached its %s time limit" // the cause, with the limit, as in "it reached its 1m 2s time limit"
	ranFor           = "It ran for %s"                // the guidance, with the time the command ran, as in "It ran for 12s"
)
