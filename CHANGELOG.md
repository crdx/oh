# Changelog

## [0.48.2] — 2026-12-31

- Add markdown support to approval fields

## [0.48.1] — 2026-12-30

- Let everyone import the Markdown renderer

## [0.48.0] — 2026-12-29

- Group calls to tools that do not exist in analyse
- Only show migrate backups if any were actually created
- Remove nonexistent option from ctl's help
- Align descriptions in ctl's help
- Drop less important picker columns in narrow terminals
- Wrap long arguments in /help
- Drop repeated failure reasons in tool dialog border
- Show only the reason when a tool call fails
- End every shortened tool call with an ellipsis
- List the best Codex model first

## [0.47.4] — 2026-12-29

- Charge usage at the correct prices
- Add thousands separators to money and drop the pence from large amounts

## [0.47.3] — 2026-12-28

- Ask for approval by base domain
- Use the best non-Astra model for lookup

## [0.47.2] — 2026-12-28

- Stop auto-denying the project-level oh.toml approval
- Render the intent in a networking question in grey italics
- Show the intent of lookup and custom tools
- Capitalise the intent of a finished task
- Merge the tasks dialog into the tools dialog, and remove `/tasks`
- Link paths when a tool asks for approval
- Make tool approval values easier to read

## [0.47.1] — 2026-12-28

- Count portless tasks in the tasks segment only
- Stop a project-level config from setting debug

## [0.47.0] — 2026-12-28

- Keep session titles as summaries
- Implement Anthropic message threads
- Suggest fix when the check finds broken sessions
- Keep session names lowercase in journal format errors
- Remove pattern support from grants.deny
- Always start lookups in the background
- Replace tool-result links with a tools dialog
- Replace the host network with a proxy
- Make fetch use the network proxy
- Add approval back to custom tools
- Let project-level oh.toml ask for access, with approval
- Rename the [grants] config table to [grant]
- Improve startup time a bit
- Improve accuracy of the startup time in the banner
- Set Anthropic prompt cache expiry to 1h
- Add grant.host for pre-allowed hosts
- Implement terminal status protocol (OSC 7501)

## [0.46.1] — 2026-12-23

- Add loops to drawing animations

## [0.46.0] — 2026-12-22

- Shorten the backgrounded call notice
- Add a drawing tool and a side panel
- Let a custom tool's command be a script

## [0.45.0] — 2026-12-22

- Stop a stray request from ending a Codex login
- Render all tool calls in text colour
- Require an intent on lookups
- Require an intent on subagent groups
- Lead every tool call with an intent
- Add an intent parameter kind for custom tools
- Add jsonl protocol for custom tools
- Remove editable parameters from custom tools

## [0.44.0] — 2026-12-21

- Read experimental toggles on startup only
- Fork onto the next available, non-limited model
- Stop showing an idle session limit on plans without one
- List all tasks in /tasks, not just background ones
- Stop login waiting for the browser launcher to exit
- Show the context window Ollama actually allocated
- Show a paused approval timer in parentheses
- Remove cache rebuild notices
- Remove support for Gemini models
- Remove image previews under read calls
- Remove redraw timing feedback feature
- Show subagent intent above its status in the dialog
- Send tasks to the background when interrupted
- Blend finished background tasks in on a single line
- Unreserve a custom tool named wait
- Blend subagent reports in on a single line
- Show task intent at beginning of task-related tool calls

## [0.43.4] — 2026-12-19

- Behind-the-scenes maintenance

## [0.43.3] — 2026-12-19

- Behind-the-scenes maintenance

## [0.43.2] — 2026-12-19

- Also refuse io_uring in the sandbox

## [0.43.1] — 2026-12-19

- Make custom tool fields optionally editable

## [0.43.0] — 2026-12-19

- Update seccomp filter and make sure future-added syscalls get reviewed

## [0.42.1] — 2026-12-19

- Simplify approval timer idle detection and make it cross-platform
- Show correct flags in help output for /new and /fork
- Shorten some messages by using parentheses for the reason

## [0.42.0] — 2026-12-18

- Browse grants by access and source in the grants dialog
- Toggle subagents dialog with ctrl+s instead of ctrl+o
- Move draft stashing to ctrl+shift+s, and drop the separate swap-with-stash key

## [0.41.0] — 2026-12-18

### Interface

- Hide image previews from rendering with read tool by default
- Show subagent reports and interjections as a single line
- Remove the task_output_lines setting; task notices always show one line
- Hide reasoning in default view, and cycle through views with ctrl+,
- Toggle subagents dialog with ctrl+o, and tasks dialog with ctrl+t
- Replace the task and sub commands with the tasks and subs dialogs
- Show large outputs in live scrollable modal dialogs
- Redraw the conversation when a reload changes how it draws
- Rewrite and simplify keyboard help dialog
- Describe each target in the help dialog
- Add activity spinner back to info dialog
- Rename some theming config keys and split up the others
- Fix status bar segment-shrinking logic at edges
- Speed up the status bar in sessions with many tasks
- Remove Mermaid renderer and fenced code blocks support

### Commands and keys

- Browse each context source and the full system prompt in the ctx dialog
- Add system-prompt to the list of targets
- Rename the system-prompt-file target to system-file
- Drop the "all" parameter to the grants and subs commands
- Only allow snippets with print mode, and reuse it for non-terminals
- Show descriptions beside command completions
- Focus ESC and ^D on feedback dismissal and interruption
- Focus ESC and ^C on interaction cancellation

### Behaviour

- Drop the task tool's prune action; oh keeps the newest 100 finished tasks
- Start a finished task's next run when a new background task reuses its name
- Allow new tasks to take forwarded ports from finished tasks
- Refuse the rest of a batch's approvals once one goes unanswered
- Only count down the approval timer while the machine is idle
- Make sure we count the passage of time during suspension
- Improve fork performance by only transferring running tasks
- Remove session archiving in anticipation of spring cleaning
- Drop conflicting rules from the system prompt
- Always share input history between sessions

### Grants and sandbox

- Stop sandboxed commands changing file modes and times outside their write grants
- Make mounts nested inside a write grant read-only unless they are granted too

## [0.40.2] — 2026-12-14

- Behind-the-scenes maintenance

## [0.40.1] — 2026-12-12

- Restore keyboard mode when leaving pickers
- Fix system prompt caching for GPT 6.2+ models
- Default to provider breakdown in analyse, with a flag to expand

## [0.40.0] — 2026-12-12

- Refuse a lonely dash at the start of the prompt
- Show single-line previews beside snippet completions

## [0.39.1] — 2026-12-07

- Maintain the current model selection on fork
- Only advance the rotation when a session persists
- Separate the auto-updated model list from the banner

## [0.39.0] — 2026-12-06

- Start new and forked sessions without re-execution
- Remain with current view visible until replacement is ready
- Update error message rendering (shorten most, clarify some)
- Always accept settings cli flags regardless of subcommand
- Keep existing configured values when appending to settings
- Add shell completions for setting keys and boolean values
- Let custom tools ask for approval by exiting with status 75
- Tell the model more detail about why tool calls fail
- Show only the reason in a stopped or refused call's row

## [0.38.0] — 2026-12-05

- List models in provider order with -l
- Pass session capabilities to custom tools
- Stop custom tool grants from adding built-in capabilities
- Attribute completion stream errors to the actual endpoint
- Copy stashed drafts into forked sessions

## [0.37.0] — 2026-12-02

- Tell model a background task's approval wait time
- Render time passage notice beside other pending notices

## [0.36.0] — 2026-11-28

- Let the sessions ctl command work lock-free
- Clarify that later state changes override the system prompt

## [0.35.0] — 2026-11-25

- Overhaul subagent model configuration
- Promote time passage notice, default 1h
- Promote agent forward hostname, default unset
- Add encouraging context, taken from the official harnesses

## [0.34.2] — 2026-11-21

- Refuse to read an image that cannot be decoded
- Fix forwarded port connections remaining half-open forever
- Offer GPT-6.2 Astra and Sol through Codex

## [0.34.1] — 2026-11-15

- Fix stale text showing through tabs in the input

## [0.34.0] — 2026-11-14

- Add experimental time passage notice
- Remove esc and ctrl+d from the accepted undo keys
- Seal tall notices as soon as possible
- Change scope mark to diamond 💎

## [0.33.0] — 2026-11-10

- Fix additional inline styles within headings
- Poll git status every 10 seconds by default (was 5)

## [0.32.0] — 2026-11-07

- Refuse to read a FIFO or device, rather than hang
- Hash the files grep matches without loading them
- Check a file was read before `write` or `edit` loads it
- Refuse to carry a grant into a fork once its path has become a symlink
- Stop a paste from answering a prompt

## [0.31.3] — 2026-11-07

- Fix `--set` semantics for overriding keys of custom tool definitions

## [0.31.2] — 2026-11-07

- Add `--set`/`-s` for clearing or overriding any config value

## [0.31.1] — 2026-11-06

- Tell the model the relevant line numbers on truncate

## [0.31.0] — 2026-11-06

- Default to interruption as the risk is now low due to async
- Improve performance when rendering sessions with lots of images

## [0.30.0] — 2026-11-05

- Reveal new rows with every scroll step
- Remember approvals once, for 5 mins, or for the session
- Select allow by default in approvals
- Undo the last tool-free turn with ctrl+z
- Show keybinding docs with ctrl+?
- After cancelling a turn, don't let an interjection wake it
- Mark important bar segments to take priority, like the approval countdown
- Don't break bash when a skill disappears mid-session
- Exclude `.git` from inotifywait watchers

## [0.29.0] — 2026-11-02

- Report the workspace to the terminal on startup and resume
- Show the originating tool for custom task names

## [0.28.0] — 2026-10-31

- Add `oh --ctl render` for rendering arbitrary ui for e.g. documentation
- Fix effectively-blank markdown messages by rendering them raw

## [0.27.4] — 2026-10-29

- Only generate task name when it gets backgrounded
- Clear stale config reload errors
- Mandate strict rules for inotifywait watchers

## [0.27.3] — 2026-10-27

- Reduce bg timeout to 1s

## [0.27.2] — 2026-10-27

### Changes

- Hide finished tasks from `/tasks`
- Rename and standardise task labels
- Render custom tool intents and commands like built-ins
- Allow find to run in the background
- Background tool calls after 5 seconds by default

## [0.27.1] — 2026-10-26

### Changes

- Refresh the model list daily

## [0.27.0] — 2026-10-26

### Changes

- Compress some requests with zstd or gzip
- Report compression rejections in session analysis
- Add an open target for the built in defaults
- Increase command timeout to 10 minutes
- Add experimental toggles for timeouts
- Reload more settings live
- Promote reply feature

## [0.26.1] — 2026-10-25

### Fixes

- Allow file tools to write through the host scratch path in confined sessions
- Require force to start in a workspace of 100k+ ents with name-based deny patterns
- Avoid quadratic filtering of sandbox deny paths, silly

## [0.26.0] — 2026-10-25

### Changes

- Keep loose state data and lock files under `data/`
- Show recent activity and errors in subagent status
- Mark task notices with ⚙️ to distinguish them from harness notices
- Show run durations in task completion notices
- Hyperlink subagent emojis and names to the full conversation

## [0.25.2] — 2026-10-25

### Changes

- Hyperlink the task name in segments to the full output
- Show linked tool results as the raw arguments and output

## [0.25.1] — 2026-10-25

### Changes

- Name generated tasks after the tool that runs them
- Tell the model to use single-word custom task names
- Make `OH_SESSION` and `OH_SCRATCH_DIR` available to custom tools

## [0.25.0] — 2026-10-25

### Changes

- Stash drafts with ctrl+s and ctrl+shift+s
- Show a max of 3 tasks, and the rest as flashing bullets
- Reduce the amount of time a completed task's bullet persists
- Truncate task output notice, and hyperlink the title to full output
- Fix blank line between list items not being drawn
- Fix config reload spamming every setting when the file is replaced

## [0.24.0] — 2026-10-23

### Changes

- Tell the model to end its turn to wait for a backgrounded call
- Let a foreground call name the task it becomes if it continues in the background
- Stop a `/!` command that runs as another user, such as through `pkexec`
- State why a task stopped when it reaches its time limit
- Stop showing a 30s limit on custom tool calls that run with no limit
- Fix crashes drawing some Mermaid loops, and edge labels with no width
- Fix revoke of a quoted path holding a space
- Fix grep not marking a file as read when a match holds a `:<number>:`
- Fix a stale exchange rate passing as fresh after another currency was fetched
- Fix find and grep mishandling a pattern or path that starts with `./`
- Fix fetched pages losing ordered list numbers and preformatted line breaks

## [0.23.0] — 2026-10-23

### Changes

- Show the mode as `rxw snlg`, with custom tool groups in their own section
- Remove the task timeout, and use the concurrent task limit to control it instead
- Remove race that stopped some parallel-read pictures from showing

## [0.22.2] — 2026-10-23

### Tasks

- Shorten overbose backgrounded call message

## [0.22.1] — 2026-10-23

### Changes

- Archive, restore and delete sessions from any workspace
- Expand snippets inline with tab

## [0.22.0] — 2026-10-22

### Tasks

- Replace jobs with tasks, and make all tools asyncable
- Keep the respawn-limit reason in task status
- Improve messaging about stopped tasks
- Stop announcing discarded tasks and show earlier runs
- Wake the conversation for a task ending with a turn
- Never reuse a task ID after a resume
- Stop a fork announcing a discarded task
- Run commands at nicer CPU priority

### Tools

- Remove the built-in kitty-specific notify tool
- Remove built-in tool overrides and check timeouts
- Keep both ends of output too long to return
- State the exit status or signal when a command fails
- Improve task guidance in tool descriptions
- Stop the read tool panicking on a huge line limit
- Let a custom tool override the built-in limit
- Run bash, grep, lookup async, and allow custom tools to opt in
- Bound custom tool output during execution
- Keep call rendering when async options are invalid
- Unify tool settings in config file, and singularise key name

### Subagents

- Refuse duplicate subagent aliases in one call
- Refuse a child workspace inside the parent's scratch
- Refuse a subagent follow-up after its workspace grant is revoked
- Stop subagent activity duplicating running call rows

### Security

- Refuse a swapped symlink on an exact-file grant
- Revoke a grant whose path was replaced by a symlink
- Verify the workspace path before bash, grep and job run
- Sweep inherited descriptors before a confined command starts

### Configuration

- Singularise config tables and move the forwarding hostname
- Retire the deprecated permissions config key

## [0.21.0] — 2026-10-22

### Changes

- Use consistent messaging across tools
- Store context so the find tool can be killed
- Cap subagent tool output at the parent's limit
- Give skills to subagents as well
- Don't tell the agent about user key bindings
- Give more information to subagents
- Prepare the shell home securely
- Refuse binary files with read tool

## [0.20.2] — 2026-10-21

### Changes

- Stop linking paths joined to other text by a colon
- Add OH_CONFIG_DIR for setting the config directory

## [0.20.1] — 2026-10-21

### Sessions

- Leave incompatible session journals untouched
- Migrate journals with incomplete final writes
- Rebuild missing transcripts during interrupted-session recovery
- Deduplicate explicitly named session repairs
- Complete stored and archived session names properly

## [0.20.0] — 2026-10-21

### Picker

- Allow pasting into filter field
- Switch filtering system to slash-triggered
- Remove ctrl-prefix from shortcuts
- Quit pickers with `q`

### Sessions

- Check and repair sessions in one pass
- Restore and complete archived sessions with `-f`
- Drop `-f` as the short form of `--from`
- Recover corrupted sessions on attempted resume
- Preview archived sessions in the session picker
- Remove read-only Go modcaches when deleting a session

### Models

- Use a superseded model with an exact match
- List ignored models with `-lI` and `--ctl models -I`
- Some models like to name subagents, so let 'em
- Count repeated model selections on subagent spawn rows

### Misc

- Cache tool call renderings
- Maintain terminal busy status while subagents run
- Add `.agents.local` as an additional lookup directory
- Accept grouped short flags such as `-rf` in any order

## [0.19.0] — 2026-10-18

### Changes

- Remove the experimental `wait` tool
- Let subagents message their parent

## [0.18.0] — 2026-10-17

### Changes

- Add Google's Generate Content protocol
- Clarify patch watch instructions to model

## [0.17.1] — 2026-10-14

### Changes

- Remove `subagent.{model,round_robin}` configuration keys
- Confine subagents even under `--yolo`

## [0.17.0] — 2026-10-13

### Changes

- Show free model costs as a green em dash
- Implement selected row highlighting in picker itself
- Store the analysis cache under the state dir
- Stop counting sessions stopped or refused before first response as legacy
- Show the legacy session count out of all sessions in analyse

## [0.16.0] — 2026-10-13

### Changes

- Colour model costs using fixed bands
- Round all model price columns to two decimal places
- Sort model listings by cost and cycle picker sorting with ctrl+s
- Compare model costs using a new, better estimator
- Show and sort free models at zero cost in model listings
- Remove the transient finished-subagent count from the bar
- Run the bar segment's git process inside the sandbox
- Hide leading reasoning summary when conversational reasoning follows
- Use OpenCode Zen info for missing OpenCode Go model data
- Ignore Codex `ultra` delegation mode
- Let parents choose children themselves
- Show chosen subagent selections on spawn rows
- Show job and subagent intents after the call in parentheses

## [0.15.3] — 2026-10-13

### Changes

- Add GPT 6.1 Sol

## [0.15.1] — 2026-10-13

### Changes

- Use the latest OpenCode Go endpoint

## [0.15.0] — 2026-10-13

### Security

- Refuse retargeted configured directories before first access
- Let file tools read host `/tmp` under `--yolo`
- Stop jobs holding non-cache writes when `g` is withdrawn
- Honour nested grant precedence for file-tool writes
- Keep the shell home read-only with `g` alone
- Refuse file writes through multiple hard links
- Refuse ungranted aliases into the virtual `/tmp` mount
- Refuse host `/tmp` path grants and aliases crossing its private boundary
- Accept literal absolute paths in `sandbox.deny`
- Fail closed when denied names cannot be discovered or mounted
- Honour explicit workspace write grants in file tools
- Tighten file-tool write protections around git dirs

### Input and commands

- Add session ctl flag to delete a stored or archived session by label
- Use alt+enter to reverse turn interruption for commands and snippets
- Fuzzy match model in `/new` and `/fork` also
- Show a pending `/!` result while a model answer is still streaming
- Add experimental toggle to let alt+enter interrupt a running turn

### Drawing

- Move send-now notice to the top left, a bit closer to the text it concerns
- Show queued messages immediately, but pause for interruption
- Make the pending message "sending..." text stand out more
- Keep short live calls visible and truncate long subagent interjections
- Mark a limited provider with ⊘ instead of ✖ in the usage segment
- Reserve right- and bottom-padding of 1 char minimum in ui blocks

### Subagents

- Flash subagent emojis on model activity so you have some idea of what's going on

### Models and providers

- Stop reading an exhausted OpenCode Go allowance as a refusal
- Bypass stale usage limit refusals for OpenCode Go models

### Configuration

- Add debug toggle for wire log storage, and move them under the debug folder
- Error on `enabled = false` for a custom tool without a group

### Performance

- Don't allocate tons of memory when streaming long replies
- Speed up the session picker by caching archive metadata

## [0.14.0] — 2026-10-11

### Subagents

- Run subagents in parallel, each with its own scratch and workspace
- Gate subagents behind an `s` capability, off by default and toggled with ctrl+x s
- Confine each subagent to read and execute, writing only its own scratch
- Let subagents read the parent's configured read, exec, path, and home paths
- Tell each subagent what it can read, write, and execute
- Keep subagent prompts lean, without SYSTEM.md or AGENTS.md
- Share an optional system prompt across subagents
- Choose subagent models with `subagent.model` or `subagent.round_robin`
- Cap concurrent subagents with `subagent.concurrency`
- Keep ollama sessions to ollama subagents (assumes ollama is local, for now)
- Withhold `s` from a new session when no configured subagent model can start
- Interject each subagent's report into the conversation as it finishes
- Message a running subagent, or broadcast to every running one
- Resume a finished subagent with a follow-up message
- Show each subagent's time, model, tool calls, tokens, and latest intent with `status`
- Read a subagent's report with `output`
- List each task's intent on the spawn row
- Stop subagents that lose access when `s` or `x` is withdrawn
- Show running subagents and recent finishes in a `subagents` bar segment
- List subagents with `/subs` and `/subs all`
- Read a subagent's conversation with `/sub cat <name>`
- Count subagent usage with its parent in `oh --ctl analyse`
- Migrate subagent sessions alongside their parents

### Experimental

- Add experimental inline reply command and shortcut
- Move waiting out of jobs into an experimental wait tool
- Add experimental toggle to share input history
- Add experimental toggle to show the redraw latency on ctrl+l
- Hide cache miss notices behind an experimental toggle

### Models and providers

- Fix OpenCode Go's Messages API models
- Keep valid unsigned thoughts
- Convert `oh -l` into a non-interactive version of the model picker
- Move bare model list to `oh --ctl models`
- Figure out wire protocol from models.dev data
- Tag notes the same way that provider harnesses do it

### Tools and jobs

- Run grep's ripgrep inside the sandbox
- Offer only file and shell tools in headless mode
- Preserve spacing in completed job output
- Stop the custom tool's whole process group when stopped
- Name the signal that killed a custom tool
- Shorten job notice wording
- Update default shell and job timeouts to 10m

### Input and commands

- Stop simultaneous sessions clobbering input history
- Complete ignored paths with `@!`
- Trim trailing whitespace on ctrl+del
- Accept and complete flags in fork and new
- Promote --from to a real flag
- Interject advice sooner in untitled sessions

### Configuration

- Apply a changed `ui.currency` without restarting
- State which experimental toggles need a restart
- Refactor config file format a bit
- Let the unknown settings notice be dismissed
- Name each unknown setting once rather than every key beneath it
- Add debug toggles for cpu, stall, and heap profiling

### Drawing

- Add 4 default themes for different terminal backgrounds
- Show queued messages and feedback together in one box
- Drop line counts from status and failed tool rows
- Draw a picture in a windowed block once its first row is visible
- Link scratch paths in questions and shorten them to `<s>`
- Keep status colour out of styled command listings
- Keep multiline commands on one row
- Link the usage segment labels to the provider's usage page
- Redraw promptly on resize, no blocking
- Stop drawing a long answer twice when a job ends while it streams
- Leave no stray row under an answer that ends up drawing nothing
- Stop clearing the scrollback while a long plain thought arrives
- Draw no blank row for a plain thought that strips to nothing
- Keep the gap above the startup banner when resuming a session

### Performance

- Trim 15 wasteful milliseconds off startup time
- Speed up redraws in conversations that mention many paths
- Stop linking paths that span more than three spaces, for perf
- Reduce the number of ui redraws
- Stop the stall watcher waking an idle session

### Turns and sessions

- Stop retrying a turn that was stopped
- Correctly record a stopped turn's notice
- Title every notice in the readable transcript

## [0.13.0] — 2026-10-07

### Changes

- Add a git status bar segment
- Let custom tools set their concurrency level
- Maintain source session config on `/fork`
- Offer the job tool under `--yolo`
- Don't enable irrelevant caps under `--yolo`
- Respawn jobs (no, not that one)
- Keep output notice beside job duration
- Offer GPT-6 Sol through Codex
- Adjust Codex login scopes, and invalidate
- Edit in an external editor with ctrl+g
- Show editor failures as feedback

## [0.12.1] — 2026-10-03

### Commands

- Start a new turn when a `/!` command finishes

## [0.12.0] — 2026-10-03

### Theme

- Apply the theme in the session picker
- Improve config format for theming tool calls

### Models

- Load model rotations from a file
- Keep using a superseded model if the new one can't be used
- Add OpenCode Go's Grok, Luna and Muse models over the Responses API
- Add OpenCode Go's Qwen models over the Messages API
- Offer OpenCode Go models that don't have effort levels
- Cap OpenCode Go max output at 32Kt
- Only list and complete models for logged in providers

### Drawing

- Show the date in the startup banner
- Keep the grouping gap above windowed blocks
- Ensure clipped hyperlinks don't leak
- Don't show `1L` for the grep tool's `(no output)` line
- Keep skill and reopened-job notices conciser
- Link web addresses in code and tool lines
- Remove hyperlinking in plain reasoning, for perf
- Hide prompt cache rebuilds costing under an arbitrary $0.20
- Show what lost prompt caches cost us in API pricing
- Show success tick only on shell and custom tool calls
- Space out the harness notice after one that runs on
- Stop a streaming answer pulling you back to the bottom

### Completion and input

- Insert a newline with `ctrl+j`
- Delete the next word with `ctrl+delete`
- Keep option terminators out of messages
- Remove trailing space after an argumentless command
- Eat tabs within slash commands and snippets
- Auto-discover snippets from `snippets/*.md`
- Keep unchanged snippets out of config reload notices
- Add completion for `/new`, `/fork`, and `/job`
- Hide the "no matches" dropdown on `/!`
- Fix input wrapping cursor position issue
- Scroll a tall block with up and down keys
- Add a space after a pasted image's path

### Host commands

- Keep the pending `/!` send hint visible
- Keep idle `/!` output correctly pending
- Run `/!` without freezing the interface
- Stop a running `/!` command with escape or `ctrl+d`
- Show the last line a running `/!` command printed
- Keep only the final state of progress lines in `/!` output
- Tell the model to produce commands as `/!` lines
- Don't fence a long pasted `/!` command as a code block

### Grants and sandbox

- Make temporary grants accept only `r` or `rw`
- Remove host loopback ports
- Add `/forward` and drop `/expose`
- Rename terminology to "forward"
- Rename the `forwarded-ports` bar segment to `forwards`
- Rename the `path-grants` bar segment to `grants`
- Group up path grants in the bar by their access role
- Grant several paths at once with `/grant`
- Fail faster if bash is missing
- Let the shell read and run enabled global skills
- Give each shell a private `/dev/shm`

### Tool calls

- Lead shell and job start rows with their intent
- Require an intent on every shell call and job start
- Remind a job call of the intent its job was started with
- Allow a background job to associate with a port
- Allow a background job to take over a forwarded port
- Call background job output calls `cat`
- Format background job wait limits as durations
- Fence `fetch` and `lookup` results as untrusted data
- Tell the model that session drops are untrusted

### Sessions and storage

- Count empty directories in `oh --ctl gc`
- Browse session previews with left and right keys
- Archive and delete sessions from their preview

### Questions and approvals

- Keep custom tool approval fields together
- Lead custom tool approvals with their subject
- Keep question notifications on screen until dealt with
- Keep the blank row under a question's label
- Give approvals 5 minutes before they lapse
- Show command intent in the prompt
- Clarify that a host networking command is still sandboxed

### Model guidance

- Mandate tall Mermaid diagrams, not wide
- Give a r/o workspace that isn't a repository its own workflow
- Tell the model whether the session is interactive
- Explain how to get a refused lookup or fetch tool granted
- Keep git from finding the wrong repository for its patches

## [0.11.0] — 2026-09-29

### Completion and input

- Add a configurable speed dial for quick inputs
- Rename continue message to nudge
- Choose completions with tab only
- Keep keys typed while a session starts
- Exclude system suspension from turn durations
- Send a command typed out in full on the first enter
- Redraw the screen and dismiss feedback with `ctrl+l`
- Show arguments of snippet definitions
- Require double-enter in quick succession
- Stop sending continue message during a turn
- Complete paths with `@` notation
- Explain `@`-prefixed path references to models
- Complete slash commands and arguments

### Grants and sandbox

- Prompt the model to use a filesystem watcher before handoff
- Let custom tools enable themselves by default
- Gate custom tools with configurable mode groups
- Revoke several grants at once
- Keep grant rows compact
- Make `--yolo` bypass the sandbox fully
- Show complete effective grant access
- Keep each session's Go build cache separate
- Show pending access change notices
- Tell the model when a host-facing route is revoked

### Questions and approvals

- Cancel approval prompts with `ctrl+c`
- Configure custom-tool approval waits
- Show custom tool arguments instead of their executable commands
- Keep tall questions and approvals in view
- Notify about a waiting question if unfocused
- Give each queued approval its full timeout

### Drawing

- Mark host-network Bash calls in the danger colour
- Separate duration units with spaces
- Drop parentheses around tool output measurements
- Theme tool-call vocabulary and colours
- Let tools own their complete semantic rendering
- Keep wrapped and truncated paths hyperlinked
- Render job and port actions as direct verbs
- Colour job names consistently across actions
- Render refused calls from their decoded arguments
- Make plain reasoning keep underscores
- Speed up full conversation redraws
- Speed up plain-text wrapping and repeated path linking
- Keep streamed redraws proportional
- Keep empty Markdown blocks from adding blank rows
- Keep live output within the terminal
- Keep a running call's clock and hold through a redraw
- Don't hard-wrap code blocks
- Render the session emoji with a gap above it after redraw
- Shed bar segment detail from the right on narrow terminals
- Move the centre of the bar off-centre into free room rather than hiding it
- Keep a divider between every pair of bar groups, and never two spaces
- Keep unrelated Mermaid edges from running along one another
- Style oversized Mermaid notices as warnings

### Sessions and storage

- Speed up opening the session picker
- Add session health check command
- Keep interrupted print sessions resumable
- Normalise session titles to lowercase
- Browse stored and archived sessions from every workspace
- Show keyboard shortcuts in pickers
- Migrate stored tool-call renderings to semantic kinds
- Freeze tool contracts and disable changed tool versions on resume
- Keep frozen tool descriptions while running compatible implementations
- Give custom tools explicit compatibility versions
- Refuse undeclared tool parameters
- Recompute the cache share when a session resumes
- Open session picker on first available session
- Show session sizes on disk in picker
- Keep migration copies as hard links
- Compress recorded wire traffic
- Reserve archived session names
- Queue environment changes when a session resumes

### Models and providers

- Recheck a provider's usage limit when a turn retries
- Stop inferring partial cache rebuilds when the provider reports no writes
- List every model context source and token estimate with `/ctx`
- Honour explicit server advice to retry a refused request
- Show if a new model was ignored for some reason
- Keep model names beginning with a multibyte character intact

### Jobs

- Restyle job list output
- Clarify the reason for jobs stopping
- Keep job names concise
- Keep completion-notification guidance accurate across session modes

### Model guidance

- Keep denied-path artefacts silent
- Advise on how to detect applied patches
- Give the model accurate grant docs
- Document the supported Mermaid syntax and features

## [0.10.0] — 2026-09-25

### Changes

- Make writable paths always writable
- Send the priority service tier for Codex fast mode
- Send the Codex routing hint header, also
- Abandon dead connections promptly
- Report prompt cache losses for Codex
- Report prompt cache loss by incomplete turns
- Let `expose` associate a port with a job
- Store a session's model details with the session itself
- Also store all seen models as a fallback for old journals
- Don't save a truncated read in a drop, and advise model to use an offset instead
- Let `oh -L` sign out of a provider or remove its key
- Limit `oh -l` to usable models

## [0.9.0] — 2026-09-22

### Changes

- Improve rendering performance of reasoning
- Put panels in their own group
- Make the job end message read more like a sentence
- Shorten and simplify the restart job hint message
- Measure grapheme clusters accurately
- Keep a queued message on screen while it sends
- Drop the pace figure from usage
- Mark a limited window with ⊘
- Add custom tool definitions
- Isolate IPC and UTS namespaces
- Fix turn resumption after a night's sleep
- Document the denied path weirdness for now
- Erase discarded reasoning block in-place
- Restrict a hidden-line notice to one row
- Use fast instead of ultrafast with Codex
- Heed X-Should-Retry header's wishes
- Speed up deny path discovery

## [0.8.0] — 2026-09-20

### Changes

- Rename the Go module to `crdx.org/oh`

## [0.7.2] — 2026-09-20

### Changes

- Suppress desktop notifications while the terminal is focused

## [0.7.1] — 2026-09-19

### Changes

- Tweak the simulator

## [0.7.0] — 2026-09-19

### Interface

- Format command-line errors
- Shorten and standardise runtime messages
- Highlight `Targets` header in the same colour as `Commands`
- Render required width for wide Mermaid diagrams
- Truncate a tall footer so it doesn't flicker
- Mark user messages with OSC 133 magic markers

### Input

- Keep queued messages visible at all times
- Hint that double enter sends queued messages now
- Dismiss feedback with backspace, escape, or ^D
- Draw feedback in an input frame box
- Fence piped input when there is also a prompt

### Approvals

- Highlight URLs in red in host networking prompt
- Reword the host networking prompt
- Drop warning chevron from approval prompt header
- Send a desktop notification on approval prompt
- Don't include prompt waiting time in tool call time

### Hyperlinks

- Linkify the workspace-dir bar segment
- Linkify the path-grants bar segment
- Linkify the session-name bar segment
- Shorten model scratch paths with `<s>` prefix
- Include line range in read tool hyperlinks

### Jobs

- Limit background job name length and format
- Clarify job wait stopped reason to all parties
- Render `/jobs` commands like bash tool calls

### Sessions

- Regenerate transcripts inside archived sessions
- Tell forks to follow the chain of forks
- Remove trailing new line at the end of chat transcript

### Maintenance

- Move session maintenance to `oh --ctl`
- Remove the `ohctl` command

### Garbage Collection

- Report real space on disk
- Find caches by their contents
- List nuked caches, largest first
- Delete dangling farm dirs
- Delete rebuildable Go binaries when aggressive
- Leave the shared home alone while a session is running

### Models

- List changed models on update
- List changed models after a startup refresh

### Configuration

- Refuse invalid config files
- Ensure post-onboarding config is valid

### Tools

- Tell the model how to use title and notify
- Preserve raw fetch result in a session drop
- Remove the built-in mise support

### Sandbox

- Run the demo unsandboxed since it's safe

## [0.6.0] — 2026-09-18

### Theme

- Customise the look and feel with theme support
- Themes apply instantly, so just ask the model to theme oh right in front of your eyes
- Use project-level `oh.toml` to define a theme per project
- Decorate any theme key with bold, faint, italic, underline, blink, reverse, hidden, strikethrough, and overline
- Give an underline its own shape and colour with `underline:curly` and `underline:#rrggbb`
- Reference theme change as `ui.theme` rather than every single colour in the universe

### Permissions

- Add `[permissions]` for granular control
- Ask before running risky tools
- Ask for approval inside the input frame
- Allow bash within host network, toggled with `n` cap
- Remove the deprecated `s` cap
- Use the workspace read and write state to colour the `x` cap

### Security

- Add cached glob-based `sandbox.deny` names that remain inaccessible inside ordinary grants
- Refuse workspace config flags: editor, experimental, provider, sandbox, skills
- Refuse a bar segment option holding text the terminal would obey
- Refuse a `ports.hostname` that is not a hostname
- Draw a provider's model list without the control characters it may carry
- Paste without the control characters the clipboard may carry
- Resolve every configured path into its real path
- Preserve nested write grants inside read-only paths
- Keep unreadable nested directories read-only
- Omit redundant PATH execution grants for covered targets
- Keep deleted temporary path grants from disabling the shell
- Report redundant and conflicting paths
- Let a file tool follow a symlinked path
- Ensure maximum shell timeout is less than the typical prompt cache TTL
- Notify which config keys changed on auto-reload
- Remove `sandbox.host_loopback`

### Providers

- Show the endpoint's message when it quotes the error code as a number
- Handle a full context window with a hint to `/fork <model>`

### Tools & Skills

- Rename `web_search` to `lookup`, toggled with `l` cap
- Rename `web_fetch` to `fetch`, toggled with `n` cap
- Search the web at high reasoning effort
- Bound a lookup by silence rather than by total length
- Add max job wait time
- Limit background job cleanup to one second on close
- Save truncated remains in the session drops directory
- Shorten file refusal messages
- Serve a built-in `oh` skill
- Detail the read-only workflow better
- Tell the model it can ask for hugh `/grant`
- Update `notify` to state that its inputs are plain text

### Usage

- Use fresh usage reset times rather than cached ones
- Show when a limited usage window resets
- Refresh frozen limits in case of an external reset (hello OpenAI)
- Fix detection of usage window timespans
- Fix detection of Codex context windows
- Pick at least high effort level when not specified

### Interface

- Add `/!` to run a command on the host
- Wrap long pastes in a fenced code block
- Try to detect the language of the paste
- Store request failures in a structured format
- Show an input frame beneath session previews
- Support theme colour customisation
- Theme harness-submitted messages
- Gather consecutive mid-round notices into one panel
- Handle pending notices correctly
- Tell the model exactly what the harness drew
- Deliver harness notices before turn end
- Submit pending notices on a double enter
- Hint above standing notices that a double enter sends them
- Gather consecutive harness notices into one block
- Display each capability change as its own notice
- Display each machine condition change as its own notice
- Shorten harness notices in general
- Repair the region if the terminal is too short
- Show whole seconds for durations >= 1s
- Remove some character-building options
- Detect environment changes on resume
- Linkify paths containing spaces

### Analysis

- Analyse every token and provider
- Only look at valid journals
- Draw a markdown heading above each table

## [0.5.0] — 2026-09-10

### Changes

- Detect valid Codex models the right way
- Default to high effort level, and make it configurable
- Make fast mode default configurable
- Remove stray blank line from incoming mid-round notices
- Spell grant flags in capability order (`rxw`)
- Warn when [sandbox.read] is used redundantly
- Linkify paths in tool calls, reasoning, notices, everything!
- Prevent sub usage flashing on refresh

## [0.4.0] — 2026-09-10

### Changes

- Preview sessions in session picker
- Name sandbox helper processes
- Restore the cache properly on resume
- Fix linkification of paths ending in dots

## [0.3.0] — 2026-09-10

### Changes

- Add LLM simulator backend with `--demo`, or use the _Simulation_ option during onboarding
- Track input and output token API prices, stored when model list is updated
- Add session spend segment which shows the API cost of the current session
- Configure currency with `ui.currency` if you don't like US dollars
- Now `ohctl analyse` also reports models, spend, conversation, faults, and tool use
- Render markdown images inline
- Map /tmp paths within sandbox to host paths transparently
- Add timestamps and response decompression state to `wire.http` logs
- Make an unknown `config.toml` key be just a warning
- Read OpenAI subscription usage from account if stale on startup
- Fix some minor text wrapping, truncation, spacing, and hyperlink issues
- Stop tool call rows getting truncated an extra two chars
- Fix image rendering when several parallel reads are triggered
- Remove the extra blank line that was sometimes left behind on exit
- Shorten notices and format token counts consistently
- Remove the superfluous space before the image address

## [0.2.0] — 2026-09-09

### Wire Protocols

- Anthropic Messages
- OpenAI Chat Completions
- OpenAI Responses

### Providers

- Anthropic (Claude subscription)
- Codex (ChatGPT subscription)
- OpenCode Go
- Ollama (local, network)

### Models

- Listing with `-l`
- Caching, refreshed when stale
- Legacy models filtered out
- Incompatible models filtered out
- Round-robin rotation
- Effort levels
- Fast mode

### Tools

- `job`: run background commands
- `notify`: send desktop notifications
- `title`: name the session
- `web`: search and fetch pages
- `expose`: forward a port inwards
- Restrict with `-t`
- Configurable output cap
- Malformed call correction
- Out-of-band result viewing
- Batched concurrent calls
- Stale-file edits refused

### Sandbox

- Namespaces, Landlock, Seccomp
- Virtual `/proc` and private `/tmp`
- Grants resolved per component
- Symlinks never followed
- File-level read, write, exec grants
- Process count limits
- File size limits
- Output size limits
- Processor time limits
- Port forwarding in both directions
- Session-scoped grants
- Grant management and revocation
- Offline Go module proxy
- Obviously, `--yolo` for the daring

### Capabilities

- Read always granted
- Shell execution opt-in
- Workspace writes opt-in
- Repository history opt-in
- Web access opt-in
- Mid-session toggling with ctrl+x
- Recorded in the session, restored on resume

### Interface

- Configurable input block segments:
    - Model
    - Fast Mode
    - Context
    - Usage
    - Cache Share
    - Turn Timer
    - Turn Count
    - Time
    - Git Branch
    - Session Name
    - Session Emoji
    - Workspace Directory
    - Path Grants
    - Exposed Ports
    - Jobs
    - Mode Toggle
    - Activity Spinner
    - Scroll Overflow
- Streaming modes:
    - ASAP
    - Line
    - Paced
- Reasoning display:
    - Plain
    - Markdown
- Configurable output grouping
- Incremental Markdown rendering
- Mermaid diagrams from fenced blocks
- Syntax highlighting
- OSC 8 links
- Message copying over OSC 52
- Pictures drawn with kitty graphics
- Terminal title management

### TUIs

- Model picker
- Session picker
- Onboarding wizard

### Input

- Multi-line editing
- Scrollable input
- History recall ("reverse-i-search")
- Pasted text handled sanely
- Pasted images handled

### Commands

- `/conf`: edit the configuration
- `/copy`: copy a target
- `/edit`: edit a target
- `/info`: show the session
- `/open`: open a target
- `/new`: start a session
- `/expose`: expose a host port
- `/grant`: grant path access
- `/grants`: list grants and routes
- `/revoke`: revoke a grant or route
- `/jobs`: list background jobs
- `/job`: manage a background job
- `/help`: list the commands
- `/fork`: fork the session
- `//double-slash` snippets
- Unknown commands rejected
- Tab completion

### Agent Turns

- Message queueing
- Mid-turn interjection
- Pokes on an unanswered turn
- Idle-timeout monitoring
- Retries with backoff
- Retriable HTTP 507
- Usage-limit detection
- Automatic recovery probing
- Cache-loss reporting
- Cache-rebuild reporting
- Prompt-prefix violation reporting
- Notifications on turn finish
- Notifications on session death

### Sessions

- Versioned journal
- Migrations, locking
- Corrupted journals refused
- Frozen:
    - Tools
    - Model
    - Workspace
    - Confinement
    - Capabilities
- Archiving
- Restoring
- Deletion
- Forking
- Source chat drops
- Compact Markdown transcripts
- HTTP wire logs
- Transcript regeneration

### Configuration

- Fully XDG compliant
- Local `oh.toml` overrides (lists merged)
- Paths resolved per file
- Ordered settings replaced
- Local settings named at startup
- Defaults with `caps.default`
- Live reloading
- Skills, skill include and exclude patterns

### Command Line

- Session resumption with `-r`
- Model selection with `-m`
- Capability selection with `-c`
- Print mode with `-p`
- Initial files with `--add`
- Piped stdin joined with arguments
- OAuth login with `-L`
- Sub usage reporting

### Maintenance

- `ohctl sessions`
- `ohctl analyse`
- `ohctl regenerate`
- `ohctl migrate`
- `ohctl gc`

### Development

- Replay-based test suite
- Terminal goldens

### Linters

- `abbreviation`
- `adjective`
- `boolname`
- `receivername`
- `stdstream`

## [0.1.0] — 2026-08-17

Initial release.

Several primitive top-level packages:

- `agent`: conversation loop, with streaming, batching, and cancellation
- `tool`: tools, schemas, middleware, concurrency, and orchestration
- `toolbox`: implementation of read/ls/find/grep/write/edit/bash
- `session`: session saving and resumption, as an append-only journal
- `provider/codex`: the Responses API, the OpenAI way (for now)

Some tools:

- `cmd/login`: do the standard OAuth handshake and store the credentials
- `cmd/simulate`: serve a defined scenario as a simulation of the Responses API

A few examples:

- `cmd/weather`: define a tool, then ask a question that needs it
- `cmd/streaming`: print each event of a turn as it arrives
- `cmd/simple`: the same loop, with text fragments glued back into whole messages

A harness:

- `cmd/oh`: opinionated af
