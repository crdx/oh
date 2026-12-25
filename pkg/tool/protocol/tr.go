package protocol

// The failures of the protocol, on either side.
const (
	Unreadable      = "unreadable message: %s"              // when a line is not a JSON object, with the line
	Missing         = "no %s"                               // when a message lacks a key, as in "no arguments"
	NotAMessage     = "stdout line is not a message: %s"    // when a tool writes anything but a message to stdout
	Ellipsis        = "…"                                   // ends a quoted line that is cut short
	NobodyToAsk     = "nobody to ask for approval"          // when a command asks for approval where the host takes no requests
	NamelessField   = "a field has no name"                 // when a command asks about a field that its reply could not name
	RepeatedField   = "%s is repeated"                      // when two fields of one request share a name
	NoRoomForFrames = "frame sent with no panel to draw in" // when a command draws in a session that gave it no width and height
)
