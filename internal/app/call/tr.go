package call

// Stock intents. The model gives an intent only to a call that takes one, such as a shell command.
// A row for any other call leads with the stock intent of its tool, so that every row opens alike.
// A row that is too narrow draws no stock intent. Write each as a short phrase that opens with a
// capitalised -ing verb, as a model writes an intent, but with no article: "Reading file", not
// "Reading a file". Keep each to a few words, because it takes columns from the call that follows
// it on the row. An action of a tool can name one subject or many, so its phrase must read
// correctly for both.

// Expected stock intents. A call of one of these kinds takes no intent, so its row leads with the
// stock intent in every session.
const (
	// The extension of the path selects the stock intent of a read. stockIntentRead is for a path
	// that has any other extension, or none.
	stockIntentRead      = "Reading file"
	stockIntentReadImage = "Reading image"
	stockIntentReadVideo = "Watching video"
	stockIntentReadAudio = "Listening to audio"

	stockIntentSkill = "Suiting up"
	stockIntentList  = "Reading directory"
	stockIntentFind  = "Finding files"
	stockIntentGrep  = "Donning spectacles"
	stockIntentWrite = "Writing file"
	stockIntentEdit  = "Editing file"

	// A task call that names a task leads with the intent of the call that started that task. It
	// leads with one of these when that call gave no intent, as a search does, or when nothing
	// drawn before it started the task. A call that lists the tasks names none, so it always leads
	// with stockIntentTaskList.
	stockIntentTaskStatus  = "Checking task"
	stockIntentTaskOutput  = "Reading task output"
	stockIntentTaskStop    = "Stopping task"
	stockIntentTaskRestart = "Restarting task"
	stockIntentTaskDiscard = "Discarding task"
	stockIntentTaskList    = "Listing tasks"

	// A subagent call that names one subagent leads with the intent of that subagent. It leads with
	// one of these when it names several subagents or none, or when nothing drawn before it
	// started the subagent it names.
	stockIntentSubagentSend   = "Messaging subagents"
	stockIntentSubagentStatus = "Checking subagents"
	stockIntentSubagentOutput = "Reading subagent output"
	stockIntentSubagentStop   = "Stopping subagents"
	stockIntentSubagentList   = "Listing subagents"
	stockIntentSubagentModels = "Listing subagent models"

	stockIntentForwardAdd    = "Forwarding port"
	stockIntentForwardRemove = "Closing forward"
	stockIntentForwardList   = "Listing forwards"

	stockIntentFetch         = "Fetching web page"
	stockIntentTitle         = "Naming session"
	stockIntentDraw          = "Drawing picture"
	stockIntentMessageParent = "Messaging parent"

	// A custom tool that takes no intent. A tool that is no longer available leads with this too.
	stockIntentOther = "Running tool"
)

// Fallback stock intents. A new session gives each of these calls an intent of its own, or refuses
// the call. So one of these leads only a call that an earlier version recorded, or a call that was
// refused.
const (
	// A call that gave no intent. The tool now requires one.
	stockIntentBash          = "Running command"
	stockIntentLookup        = "Searching the web"
	stockIntentSubagentStart = "Running subagents"

	// A call that names an action its tool does not have.
	stockIntentTask     = "Managing task"
	stockIntentSubagent = "Managing subagents"
	stockIntentForward  = "Managing forwards"
)
