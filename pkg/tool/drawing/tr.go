package drawing

// Why a picture cannot be drawn. The model reads these. A size failure names the panel size.
const (
	// As in "60 rows do not fit; the panel is 37 columns by 46 rows".
	frameTooTall = "%d rows do not fit; the panel is %d columns by %d rows"
	// As in "row 3 is 90 columns wide; the panel is 37 columns by 46 rows".
	frameTooWide = "row %d is %d columns wide; the panel is %d columns by %d rows"
	// As in "row 2 holds a control character", for a tab, an escape sequence or the like.
	frameControl = "row %d holds a control character"
	titleControl = "the title holds a control character"
	// The frame of an animation that one of the row failures is in, as in "frame 3: row 2 holds a
	// control character".
	inFrame  = "frame %d: %w"
	noFrames = "there are no frames to draw"
	// For an animation that is too fast or too slow, as in "the interval is 5 milliseconds; it must
	// be from 50 to 60000".
	intervalOutOfRange = "the interval is %d milliseconds; it must be from %d to %d"
)
