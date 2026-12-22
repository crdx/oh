package protocol

// The failures of the protocol, on either side.
const (
	Unreadable      = "unreadable message: %s"              // when a line is not a JSON object, with the line
	Missing         = "no %s"                               // when a message lacks a key, as in "no arguments"
	NotAMessage     = "stdout line is not a message: %s"    // when a tool writes anything but a message to stdout
	Ellipsis        = "…"                                   // ends a quoted line that is cut short
	NoRoomForFrames = "frame sent with no panel to draw in" // when a command draws in a session that gave it no width and height
)
