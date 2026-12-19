package command

// What the model reads before the output when the user changed an argument while approving the
// call. The first %s is the parameter name. The second %s is the value the command received.
const editedNote = "The user edited %s before approving the call, so the command ran with:\n%s"
