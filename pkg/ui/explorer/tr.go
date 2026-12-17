package explorer

// The markers before each row of the list. They are the same width, so no label moves.
const (
	chosenMarker   = "› " // before the chosen item
	unchosenMarker = "  " // before every other item
)

// Joins the dialog title and the chosen item in the top border, as in "Tasks › build".
const titleSeparator = " › "
