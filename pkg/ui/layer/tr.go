package layer

// The words of the side panel.
const (
	emptyTitle    = "Panel"   // the title until a tool draws, after which it is the name of the tool
	playProgress  = "%s / %s" // the top border, as in "0:49 / 2:01": the time played and the whole time of an animation that is playing, each written by clockTime
	frameProgress = "%d / %d" // the top border, as in "2 / 5": the place of an earlier frame among every frame so far, once the person steps back to it
)
