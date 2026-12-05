package messages

// The failures that only Claude reports.
const (
	modelRefused        = "model refused"             // when the model refuses without saying why
	modelRefusedBecause = "model refused: %s"         // when the model says why, as in "model refused: This request was blocked…"
	callNotJSONObject   = "%s call not a JSON object" // a tool call with bad input, as in "work call not a JSON object"; the input follows on a retry row
)
