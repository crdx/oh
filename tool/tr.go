package tool

// The failures a tool meets in its conversation with oh.
const (
	nothingSent = "nothing sent"                          // when stdin closes before the first message
	notAHello   = "first message must be a hello, not %q" // when the first message is of another type
)
