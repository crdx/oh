---
name: oh
description: oh's own configuration, capabilities, sandbox grants, skill layout, and stored sessions. Use when editing oh.toml or oh/config.toml, granting an agent read/write/shell/network, adding a sandbox path or a skill, working out why oh refused a file or command, reading what earlier sessions did, or if working on oh itself.
---

# oh

oh is a terminal-based development environment for agents. One session is one conversation: capabilities gate its tools, granted paths confine its reads and writes, and its journal is stored and replayable. This skill ships in the binary and describes the running version.

## Configuration

Each source overrides the ones above it:

| Layer        | Path                                          | Scope                    |
|--------------|-----------------------------------------------|--------------------------|
| Defaults     | `internal/app/config/defaults.toml`, embedded | Every session            |
| Global       | `~/.config/org.crdx/oh/config.toml`           | Every session            |
| Workspace    | `<workspace>/oh.toml`                         | Sessions in that project |
| Command line | `--set` on the `oh` command line              | That run of oh           |

Global and workspace files are watched, and most changes apply live. These wait:

- Until oh next starts, resuming this conversation included: `[grant]`, `[skill]`, `[provider]`, `[experimental]`, `[debug]`, and `agent.forward_hostname`. An edit mid-session neither adds nor revokes a grant, so say "when oh next starts", never "to new sessions".
- For a new session, since each session freezes them and a resume restores them: `[default]` except `tool_output`, model selection, the toolbox, `debug.wire`, and `[tool]` except the `lookup` and `fetch` `permission` and the `bash` `proxy`.

A key nothing reads, such as an option a bar segment does not know, is ignored, and a warning at startup names it. An invalid value stops startup.

Where `~/.config/org.crdx/oh/` is a symlink into a dotfiles repository, edit the target.

### Merging

Scalars and arrays replace. Overriding one bar position means restating every segment in it.

Tables merge, `[tool.<name>]` and `[snippet.<name>]` included, so `--set tool.notify.enabled=false` keeps the rest of `notify`. A snippet's `prompt` and `file` replace each other, and a snippet written as text replaces the whole snippet.

## Global Config

`~/.config/org.crdx/oh/`, or an absolute `OH_CONFIG_DIR` in its place throughout this skill, holds what follows the user between projects:

- `config.toml` needs a `version` key
- `SYSTEM.md` is prepended to every session
- `snippets/<name>.md` is the snippet `//name`, listed nowhere else, with optional YAML frontmatter: `description`, and `arguments` as `required`, `optional`, or `none`. A `[snippet]` entry of the same name wins. A workspace has no snippet directory

Here and below, a value in parentheses after a setting is its default:

- `[agent]` — the model a new session talks to: either `model`, one `provider/model@effort` selection (`provider/model` where the model takes no effort), or `round_robin`, an array of selections or a path, relative to the config naming it, to a file with one per line. That file skips blank lines and lines starting with `#`, indented or not, and duplicates add weight. A config sets only one of the two, and it replaces whichever an earlier config set
- `agent.resync` — when the gap between turns reaches this, oh tells the model how much time has passed and asks it to recheck earlier observations. A positive duration (`"1h"`), or `false` to turn it off. Applies from the next turn
- `agent.forward_hostname` — the host shown for forwarded ports, with `{session}` in it exactly once, as in `"{session}.example.test"`. Leave it out to show the numeric address
- `[default]` — `caps`, the capabilities a new session opens with; `effort` and `fast`, for whatever a model selection leaves out; `tool_output`, the cap on a tool result
- `[subagent]` — `concurrency` caps how many run at once, and reloads live while subagents are offered. The parent chooses each task's model and effort from the automatic pool of cheap and free models: Ollama models alone for a local session, remote models alone for a remote one. A follow-up stays on its subagent's model
- `[provider.ollama]` — `host`, a local or LAN endpoint
- `[snippet]` — `//name` expansions, inline or `{ file = "path/name.md" }`, whose frontmatter fills a `description` or `arguments` the entry leaves out. `{{ .Arg }}` takes the rest of the line. So does a field of any other name, as `{{ .Question }}`, and completion and help then show `<question>` rather than `<args>`. `{{ .Args }}` is the same text split into words
- `[ui]` — `streaming`, `grouping`, `reasoning`, `currency`, and the views and theme below
- `[[ui.view]]` — the views ctrl+, cycles through, in order. Each has a `name`; a `show` list of `user`, `answer`, `reasoning`, `tool`, `task`, `subagent`, `command` (a `/!` result), `notice`, and `failure` (a failed, interrupted, or silent turn), or no `show` to show everything; an optional `icon` for the `view` bar segment; and `default = true` on at most one, which oh starts in rather than the first. oh ships `default` (🙈, the default, everything but `reasoning`) and `full` (👀, everything). Writing any view replaces both, and `view = []` leaves a single `full`. The startup banner always shows. Changing the shown view redraws it at once, and a reload that drops it returns to the default view
- `[input]` — `nudge` (`"continue"`) is sent by double-enter on an empty input; `speed_dial` (`["yes", "no"]`) holds messages that successive tabs place there until the input is edited
- `[editor]` — `command` opens `/conf`, `/edit`, ctrl+g (edits the input, opening where the cursor stands), and `/reply` and ctrl+. (quote the last answer for an inline reply). A terminal editor takes over the terminal until it exits. Without a `command`, oh takes `subl` when a display is set, then `$VISUAL`, `$EDITOR`, `vim`, `code` and `zed` (both only with a display), `nvim`, `hx`, `micro`, `nano`, `emacs`, `kak`, `ne`, `joe`, `mcedit`, `vi`
- `[experimental]` — opt-in settings. Durations are positive:
    - `maximum_running_tasks` (20) and `background_after_seconds` (5): see Background Calls
    - `user_command_timeout` limits `/!` commands, `response_timeout` the wait for conversation response headers, and `stream_idle_timeout` silence before and during a conversation stream, starting again whenever bytes arrive (each `"10m"`). The last two cover subagent requests too; aside, lookup, and authentication requests keep their own limits
    - `subagent_debounce` (`"5s"`) is how long the parent waits after one subagent reports, so others close behind arrive in the same turn
- `[tool]`, `[grant]`, `[skill]`, and `[bar.top]` with `[bar.bottom]` — see Tool Configuration, Sandbox Paths, Skills, and Bar

An empty setting is refused rather than worked out: leave out `ui.currency` to count in dollars, and `editor.command` to find an editor.

## Workspace Config

`<workspace>/oh.toml` covers sessions in that project alone. Omit `version`, and set only the keys that differ.

The file comes with whatever repository was cloned, so it may set only `[default]`, `[input]`, `[subagent]`, `[snippet]`, `[skill]`, `[bar]`, `[ui]`, `agent.model`, `agent.round_robin`, `agent.resync`, every `[grant]` list but `deny`, and new `[tool.<name>]` tables without `granted`. What it asks for under `[grant]`, `[tool]`, `default.caps`, and `skill.include` waits for the user's approval.

Anything else fails startup, naming the file and the setting: `[editor]`, `grant.deny`, `[provider]`, `agent.forward_hostname`, `[debug]` (which records and profiles sessions), `[experimental]`, and `[tool.<name>]` for a built-in tool or one of the user's own. Set those in the global config, where paths resolve relative to that file, with `~` expanded.

Text a workspace file supplies may hold nothing the terminal would obey rather than draw, such as control characters in a bar segment's options.

## Command-Line Settings

`-s` or `--set` sets one setting for one run of oh, over every file. Repeat it for more; they apply in the order written:

```bash
oh -s 'grant.read+=~/notes' 'summarise my notes'
oh -s 'grant.read=[]' -s 'grant.write=[]' -s ui.currency=GBP
```

- `setting=value` replaces the value as a file does, so `=[]` clears a list, along with what a project's `oh.toml` asks to add to it
- `setting+=value` appends one entry, or a list of them, to a list of text
- The value is read as TOML, or as plain text where it is not TOML, so `ui.currency=GBP` needs no quotes
- It may set anything, `[grant]` and `[tool]` included. Relative paths resolve against the workspace
- It stays on top through a reload, and `/new`, `/fork`, and a resume carry it into the next session
- The startup banner names what it sets after `--set:`

## Theme

oh asks the terminal for its background colour (OSC 11) once, at launch, and draws in the palette made for it. Each palette has a table of its own and shares nothing with the others:

- `[ui.theme.dark]` — backgrounds below about `#3c3c3c`, and terminals that do not answer
- `[ui.theme.grey-dark]` — below about `#7c7c7c`
- `[ui.theme.grey-light]` — below about `#cccccc`
- `[ui.theme.light]` — anything lighter

A terminal that changes its colours mid-session keeps its palette until oh restarts. `appearance` under `[ui.theme]` is `auto` by default, or a palette's name to force it.

A value is one colour and any number of decorations, separated by spaces, in any order:

- The colour is `#rrggbb`, or `default` for the terminal's own. A second colour, or anything else, fails startup
- The decorations are `bold`, `faint`, `italic`, `underline`, `blink`, `reverse`, `hidden`, `strikethrough`, and `overline`. The terminal decides what it can draw
- `underline` also takes a shape, `underline:` with `single`, `double`, `curly`, `dotted`, or `dashed`, and a colour of its own, `underline:#rrggbb`

```toml
[ui.theme]
appearance = "auto"

[ui.theme.dark]
danger = "#cc6666 bold"
warning = "#cfad00 underline:curly underline:#cc6666"
dim = "default faint"
```

The keys, what they paint, and their defaults, where `= accent` means the same colours as `accent` by default rather than a link to it:

```text
key            dark     grey-dark  grey-light  light    paints
text           default  default    default     default  answers, tool calls, typed input, plain code
dim            #969896  #cfcfcf    #383b3e     #6e7175  reasoning, tool results, rules, quotes
accent         #c08050  #ffc49a    #6a3210     #a65d2e  prompt, spinner, subject, bullets, chosen rows
user_bg        #343541  #46464e    #c4c4cc     #e8e8ef  the background behind a user message
note_bg        #303a43  #424b52    #bec8d0     #e2eaf0  the background behind a note from oh
success        #4c9a2c  #b4f09c    #1f4a0f     #3a7d1f  reads, a cheap turn, a clean git tree
info           #81a2be  #bcdcff    #1c3d63     #3d6d9a  shell, network, git, subagents, diff hunks
warning        #cfad00  #ffe27a    #563f00     #8f6a00  writes, changes, a stopped turn, a dirty git tree
danger         #cc6666  #ffb8b8    #761616     #b83c3c  failures, hazards, a costly turn, a troubled git tree
skill          #e0a0c0  #ffcce0    #6a1f48     #a83d72  skill names in a tool call
code_type      #f0c674  #ffe9a8    #573a00     #8a5f00  types in highlighted code
code_literal   #b5bd68  #e2f0a0    #3a4700     #5f7300  literals in highlighted code
code_operator  #8abeb7  #b0f4ea    #0e4741     #2c7870  operators in highlighted code
code_keyword   #c9a6d4  #f2d0ff    #562670     #8a4fa3  keywords in highlighted code
heading        = warning                                headings
link           = info                                   links
inline_code    = accent                                 inline code
code_function  = info                                   functions in highlighted code
code_number    = accent                                 numbers in highlighted code
code_comment   = dim                                    comments in highlighted code
diff_add       = success                                inserted lines
diff_del       = danger                                 deleted lines
```

`user_bg` and `note_bg` are backgrounds. Keep each about as dark or light as its default, since the text on it is the terminal's own. Every other key is a foreground. A decoration reaches everything its key paints, so `dim = "#969896 italic"` italicises tool results as well as reasoning.

### Tool Calls

`[ui.theme.tool.<tool>]` styles one tool's calls, a custom tool's included. Its `default` is the tool's own appearance, and every other key is one of its actions, so no action can be called `default`, `name`, `paint`, or `focus`. A tool with no actions takes only a `default`. For `task` and `forward`, `default` draws malformed calls alone, since valid ones use their action.

An appearance takes:

- `name` — replaces the displayed command name. An action without one is named after its key
- `paint` — colours that name
- `focus` — colours the focused part of its subject, such as the skill name within a path

An action inherits `paint` and `focus` from its tool's `default`, so `start = {}` says "the tool's paint, called start". Other fields left out inherit from the previous config layer, and ultimately the defaults. A paint is an ordinary theme value or one of `text`, `dim`, `accent`, `success`, `info`, `warning`, `danger`, and `skill`.

```toml
[ui.theme.tool.skill]
default = { name = "consult-chart", paint = "#e6a8ff bold", focus = "#e6a8ff" }

[ui.theme.tool.task]
default = { paint = "info" }     # every task action that sets no paint of its own
stop = { name = "scuttle", paint = "danger" }
```

By default a call is drawn under its own tool or action name, painted `text` and focused `accent`. The tools with no actions are `read`, `skill`, `ls`, `find`, `grep`, `write`, `edit`, `lookup`, `fetch`, `title`, and `draw`. Those with actions are `bash` (`proxy`), `task` (`status`, `output`, `restart`, `discard`, `stop`, `list`), `forward` (`add`, `remove`, `list`), and `subagent` (`start`, `send`, `stop`, `status`, `output`, `list`, `models`). The exceptions:

| Tool              | Action    | Name      | Paint    | Focus    |
|-------------------|-----------|-----------|----------|----------|
| `skill`           | `default` | `load`    | `skill`  | `skill`  |
| `bash`            | `default` | `$`       | `info`   | `accent` |
| `bash`            | `proxy`   | `$`       | `danger` | `accent` |
| `lookup`, `fetch` | `default` | their own | `info`   | `accent` |
| `task`            | `default` | `manage`  | `text`   | `accent` |
| `task`            | `output`  | `cat`     | `text`   | `accent` |
| `forward`         | `add`     | `forward` | `text`   | `accent` |
| `forward`         | `remove`  | `close`   | `text`   | `accent` |
| `subagent`        | `start`   | `spawn`   | `text`   | `accent` |
| `subagent`        | `output`  | `cat`     | `text`   | `accent` |
| `subagent`        | `models`  | `list`    | `text`   | `accent` |

`skill` themes a `read` of a skill, whose subject stays the complete linked path. A removed tool, or a custom one with no table, keeps its recorded name, in `text`.

A call records its semantic kind, the tool and action joined by an underscore as in `task_restart`, rather than its themed name. A live theme reload therefore redraws the whole conversation, old calls included, and resume, preview, and print use the active theme.

No theme key reaches the italics on reasoning and preview hints, the bold on a heading, or the simulation gradient, which has a form for each palette. `pkg/ui/style/theme.go` and `style.go` are canonical.

## Bar

The bar is the pair of rules above and below the input block. `[bar.top]` and `[bar.bottom]` each take `left`, `center`, and `right`, arrays of tables that each name a `segment` and set its options:

```toml
[bar.bottom]
left = [
    { segment = "mode-toggle" },
    { segment = "workspace-dir", type = "short" },
    { segment = "git-branch", rate = "10s" },
]
right = [
    { segment = "session-name", emoji = true },
    { segment = "scroll-overflow", direction = "down" },
]
```

A segment may appear in several of the six positions. One drawing nothing is left out, and ` ─ ` joins the rest.

The right side is drawn whole, and the left and centre are fitted into what remains. The centre must still sit centred against the full width, so give it something short and steady. Within a position the rightmost segment sheds detail first. Only once every segment is at its barest is one dropped, from the left. These shed detail, and every other segment is drawn whole or dropped:

- `grants`, `approvals`, and `forwards` trade their last entries for a `+3`
- `active-model` shortens to its capitals, then drops its squares
- `context-usage` sheds its window, then its count
- `subscription-usage` sheds its age, its gauges, its labels, then whole windows, keeping a limited one over an unlimited one, and that over a stale one

Any segment takes `priority`, `normal` or `important` (`normal`). Every important segment is fitted before any normal one, whichever position either is in.

`/info` draws every segment with its current value and names those drawing nothing. Judge a segment there before adding it.

- `active-model` — the model, its effort as a ladder of squares, and `⚡` when fast
- `activity-spinner` — `frames` in turn while a turn runs, `idle` otherwise. Options: `idle`, `frames`, `rate`, each with a default
- `approvals` — each remembered approval, with the minutes or hours it has left, or none for the whole session
- `cache-usage` — the share of the last request the provider read from cache
- `context-usage` — the context filled, as a percentage and as used over total tokens
- `fast-mode` — `⚡` for the fast model, `·` for the standard one
- `forwards` — ports as links, prefixed by their tasks
- `git-branch` — the workspace's branch, or a short hash when detached. Option: `rate` (`5s`)
- `git-status` — a dot for clean, dirty, or mid-operation, then `↑` ahead and `↓` behind. Option: `rate` (`5s`)
- `grants` — each granted path, grouped under its access flags and linked. Option: `type`, one of `base`, `short`, `full`
- `local-time` — the clock, refreshed as often as the format's finest field. Option: `format`, a Go layout (`15:04`)
- `mode-toggle` — the capability letters, lit where granted and dim where not
- `scroll-overflow` — how many input lines are hidden that way, if any. Option: `direction`, `up` or `down`, required
- `session-emoji` — the emoji drawn from the session name
- `session-name` — the session name, linked to its directory. Option: `emoji`, `true` to append it
- `session-spend` — what the session has cost, in `ui.currency`
- `stash-count` — `🗃️` and how many drafts are stashed, if any
- `subagents` — the emoji of each running subagent, lit while it is active, with a `…` while it stops, then `✗` and how many failed in the last 30 seconds
- `subscription-usage` — a gauge per subscription window, with its freshness and any limit. Option: `rate` (`5m`)
- `tasks` — `●` and how many live tasks have no forwarded port, if any. `forwards` shows the rest
- `turn-count` — `#n`, and nothing before the first turn
- `turn-timer` — minutes waited then minutes worked, the running one lit
- `view` — the shown view's icon, or `💬`, while a view other than the default is shown
- `workspace-dir` — the workspace directory, linked. Option: `type`, one of `base`, `short`, `full`

A `rate`, like any duration, takes Go's form, as `125ms`, `10s`, or `5m`. A refused option stops startup, naming its position and what it wanted.

## Capability Flags

`default.caps` (`rx`) applies when the command line names no flags. Read is always granted. A custom tool may add a flag through its `group`.

| Flag | Grants                                               |
|------|------------------------------------------------------|
| `r`  | Read files within the granted paths                  |
| `w`  | Write the workspace, excluding anything under `.git` |
| `x`  | Run shell commands                                   |
| `n`  | Network beyond the sandbox's private loopback        |
| `g`  | Write under `.git`                                   |
| `l`  | The `lookup` tool                                    |
| `s`  | The `subagent` tool                                  |

The user toggles capabilities at runtime, so `default.caps` is a starting posture, not a ceiling.

Grant the narrowest set that does the job. Leave `default.caps` to the user: propose a string and name the capabilities it adds. A workspace flag beyond the user's own `default.caps` waits for their approval.

## Tool Configuration

`[tool.<name>]` configures a built-in tool or, under a new name, declares a custom one. An unknown field fails startup rather than warning, and so does any field but these on a built-in tool:

- `[tool.lookup] permission` (`allow`)
- `[tool.fetch] permission` (`ask`) — asks about each new domain, redirects included, through the same check as the proxy: `github.com` for `api.github.com`, or `host.oh.internal` for the user's machine. An approval covers every subdomain, and any port but 443 asks separately. `allow` covers the internet only, so `fetch` still asks about the user's machine and local network unless `grant.host` names the host
- `[tool.bash] proxy` (`ask`) — asks about each new domain in a `network = "proxy"` call, which still requires `n`
- `[tool.draw] enabled` (`false`) — offers the `draw` tool, for the side panel, to new sessions

`permission` and `proxy` each take `"ask"`, `"allow"`, or a rule with how long its question waits:

```toml
[tool.fetch]
permission = "allow"

[tool.bash]
proxy = { rule = "ask", timeout = "2m" }

[tool.draw]
enabled = true
```

## Custom Tools

Put a tool that follows the user in the global config, and one that belongs to a project in its `oh.toml`, where it waits for the user's approval.

The table name is the tool's name: lowercase letters, digits, and underscores, starting with a letter, and not a built-in's. The model calls it like a built-in tool. Its command runs on the host, in the workspace directory, outside the sandbox.

| Key           | Holds                                                            |
|---------------|------------------------------------------------------------------|
| `description` | what the tool does, the one thing the model chooses by; required |
| `command`     | a bash script, or an array to run as a command; required         |
| `protocol`    | `jsonl` for the tool protocol (`argv`, for now)                  |
| `parameters`  | the arguments the model supplies, each one a table               |
| `subject`     | the parameter that leads the call row (the first)                |
| `timeout`     | the limit for one call (`30s`, and unlimited as a task)          |
| `concurrency` | maximum simultaneous calls (`1`)                                 |
| `background`  | permit background calls (`false`)                                |
| `permission`  | `ask` to ask before each call, showing its arguments (`allow`)   |
| `group`       | one lowercase mode flag that must grant access                   |
| `granted`     | grant its custom group at session start (`false`)                |
| `enabled`     | offer the tool to new sessions (`true`)                          |
| `version`     | positive compatibility version (`1`)                             |

```toml
[tool.weather]
version = 1
description = "report the weather for a city"
command = ["./tools/forecast"]
protocol = "jsonl"
subject = "city"
timeout = "10s"
concurrency = 4
group = "a"
granted = true
parameters = [
    { name = "city", kind = "string", description = "the city to report on" },
    { name = "days", kind = "integer", description = "how many days ahead to look", optional = true },
    { name = "units", kind = "enum", values = ["metric", "imperial"], description = "which units to report in", optional = true },
]
```

### Command

In an array, oh resolves the first word against the config file when it holds a `/`, and a later word when it starts with `./` or `../`. A bare word is left to `PATH`. A command oh cannot find stops startup, naming the config file and the tool.

A string holds a whole script, run with bash in the workspace under `set -euo pipefail`. Its first argument is `$1`. oh keeps standard input open, so take the `hello` with `read -r` and never read to the end:

```toml
[tool.sketch]
description = "show text beside the conversation"
protocol = "jsonl"
command = '''
read -r hello
jq -c '.arguments | {type: "frame", title, text}' <<< "$hello"
echo '{"type":"goodbye","text":"shown"}'
'''
parameters = [
    { name = "title", kind = "string", description = "the title" },
    { name = "text", kind = "string", description = "what to show" },
]
```

Give every new tool `protocol = "jsonl"`, since the `argv` default is temporary. An `argv` tool takes its arguments as `--name value` options. Its stdout and stderr together are the result, and a nonzero status fails the call. Status 75 asks the user, with the first output line as the question and the rest as its detail, and on approval oh runs the command again with `OH_APPROVED=1`.

### Parameters

Each has a `name`, a `kind`, and a `description`, with `optional = true` where the model can leave it out. The kinds are `string`, `integer`, `boolean`, `strings` (a list of text), `enum`, which needs `values` and refuses anything outside them, and `intent`.

An `intent` parameter, which must be named `intent`, asks the model to say what a call is for in a 5 to 7 word phrase. The phrase leads the call row, and goes under the question whenever the tool asks for approval. oh writes the parameter's description: `description` holds only the question the phrase answers, such as `what this commit is for`, and `example` a sample phrase. Leave either out to take oh's own. A `string` parameter named `intent` is shown the same way, with the description it is given.

### Concurrency

Above one, `concurrency` lets that many calls to the tool run together, within `experimental.maximum_running_tasks`: calls the model makes in one response, or background tasks. It neither splits a call nor makes the model batch. A call beyond the limit waits for a slot, shown as queued if it is a task, without using up its timeout. Leave it at one for commands that share mutable state without their own locking.

### Group

A group of `r`, `x`, `w`, `s`, `n`, `l`, or `g` follows that built-in capability and ignores `granted`, so a tool in group `r` is always available. Any other letter is a custom group. It appears after the built-in letters in the mode display, as in `rxw nglabc`, and ctrl+x then the letter toggles every tool in the group. `granted = true` on any of its tools, or the letter in `default.caps`, grants the whole group initially. An explicit `-c` overrides both.

### Version

A session freezes each tool's description, parameters, group, and version, so a new definition reaches new sessions only. Permission rules are checked again when oh restarts, on resume too. A resumed session shows the model its frozen definition and hands calls to the current implementation while the version matches. A changed version disables the tool for that conversation and tells the model both versions.

Keep the version when edits remain compatible with calls using the frozen definition. Increase it when the tool interprets a call differently or changes its effects or guarantees.

`-t` selects a session's tools, custom ones included. `-t weather` also offers `task` when `weather` permits background calls. To stop offering a tool in new sessions, remove its table or set `enabled = false`.

### The Tool Protocol

A command with `protocol = "jsonl"` exchanges JSON Lines with oh, one object per line, on its standard input and output. Every message has a `type`, and both sides ignore a type or key they do not know.

| Type        | From    | Keys                           | Meaning                                   |
|-------------|---------|--------------------------------|-------------------------------------------|
| `hello`     | oh      | `arguments`, `width`, `height` | the parameters, and the side panel's size |
| `frame`     | command | `title`, `text`                | a picture, its rows split by line breaks  |
| `animation` | command | `title`, `frames`, `interval`  | a list of pictures to play in turn        |
| `approval`  | command | `question`, `text`, `fields`   | ask the user, and wait for the answer     |
| `approval`  | oh      | `values`                       | the user approved, with these values      |
| `goodbye`   | command | `text`, or `error`             | `text` for the model, or `error` to fail  |

`hello` comes first, its parameters as typed JSON, and `goodbye` last. A shell script needs only to read the `hello` line and print a `goodbye`.

The fixed words of `command` arrive as its arguments, and its environment holds:

- `OH_TOOL` — the tool name
- `OH_SESSION` — the session name
- `OH_SCRATCH_DIR` — the host path of the session's scratch directory
- `OH_CAPS` — the built-in capability flags at the start of the call, such as `rxws`, without custom group letters. If it is absent, assume no additional capabilities

The call succeeds when the command sends a `goodbye` without an `error` and exits 0. It fails with the command's standard error when the command exits without a `goodbye`, writes anything but a message to standard output, or times out. Standard error is also the call's live output, which the model does not see. oh keeps its most recent 256 KiB and reports omitted bytes.

oh stops a command by closing its standard input and sending `SIGTERM`, then `SIGKILL` 2 seconds later.

#### Approval

A command that needs the user's word sends an `approval`, then reads the reply from standard input:

```json
{"type":"approval","question":"Commit these files?","text":"main.go\ntool.go","fields":[{"name":"branch","value":"main"},{"name":"message","value":"Fix the build","editable":true}]}
{"type":"approval","values":{"branch":"main","message":"Fix the build on arm64"}}
```

oh shows it in the same prompt as its own approvals. Only `question` is required. `text` goes under it and may have several lines. `fields` follow in order, a value of several lines under its name. A path that exists is a link in both. The user can press tab to change an `editable` one before approving, and can only read the others. A field with `"document":true` is what the user approves, such as a commit message. It is drawn as Markdown under the question, without its name or the `intent` of the call, and as plain text while the user edits it.

`values` holds every field, so use what it says, not what the command sent. oh tells the model which fields the user edited, so the command need not. oh replies only to a yes: a denial, or no answer in time, stops the command. The user's time does not count towards `timeout`. Allowing the tool for 5 minutes or for the session approves its later requests too, with the values they arrive with.

Under `permission = "ask"`, oh shows the arguments, bar any `intent`, as fields that cannot be edited.

#### Go Client

`crdx.org/oh/tool` is the client. `tool.Run` serves one call: it decodes the arguments into `call.Args`, sends the handler's result as the `goodbye`, and cancels the handler's context when oh stops the call. `call.Approve` asks for approval and returns the approved values. For tests, `crdx.org/oh/tool/tooltest` runs a handler against oh's side of the protocol, and `tooltest.RunWith` takes the answers to give.

```go
type Args struct {
    City    string `json:"city"`
    Message string `json:"message"`
}

func main() {
    tool.Run(func(_ context.Context, call tool.Call[Args]) (string, error) {
        values, err := call.Approve(tool.Approval{
            Question: "Post the weather for " + call.Args.City + "?",
            Fields:   []tool.Field{{Name: "message", Value: call.Args.Message, IsEditable: true}},
        })
        if err != nil {
            return "", err
        }
        return "posted " + values["message"], nil
    })
}
```

## Side Panel

The panel sits at the top right of the terminal, and shows what the `draw` tool or a custom tool's `frame` or `animation` last sent, until the next picture replaces it, even mid-animation. ctrl+o hides it and shows it again. A new picture shows it too.

- oh sets its size in columns and rows, the same whatever the terminal's size. It can differ from call to call, so read `width` and `height` from every `hello`, and never write them into a tool or its description
- A smaller terminal shows less of the panel, and marks what it cuts
- `title` goes in the top border, cut if too long. The tool's name stands in for a missing one
- Text is drawn as it is, never wrapped. One line break at the start or the end adds no row
- Text may hold ANSI colour and style codes, `ESC [ … m`, which take no width. A colour left open carries on to the next row, never to the border
- A frame wider or taller than the panel, any other control character in a row, any control character in a title, or a frame sent with no panel fails the call. A size failure names the panel's size, so the model can try again

An `animation` holds pictures in `frames`, each like the `text` of a `frame`, and `interval` is how long each stays, from 50 to 60000 milliseconds. It plays once and stops on the last frame. The command does not wait for that, so send `goodbye` straight after. A frame that does not fit fails the call before any shows, and the failure names it.

The `draw` tool draws text or ASCII art, as one frame or several, over and over when the call sets `loop`. It can read the frames from a text file that `read` could open, each drawn as it will look, with a line of only `%` between them.

An animation pauses while the panel is out of view. While one of five seconds or longer plays, the right of the top border shows the time played and the whole time, as in `0:49 / 2:01`. A loop starts it again on each pass. It goes on the last frame, or when the loop is stopped. The rest of the time that corner shows the frame's place among every frame so far, as in `2 / 5`, dim on the latest and in the accent colour on an earlier one.

While the panel shows, alt+left and alt+right step through every frame shown since the conversation began, wrapping at either end. alt+up and alt+down stop only at the first frame of each drawing and the last frame of the latest. None of them does anything while an animation plays. alt+esc returns to the latest frame, stopping any animation, and the next picture returns there too.

A resumed session shows the last frame without playing the animation again, and keeps the frames of the last picture each call sent.

## Background Calls

A task is a call running in the background. Tasks need an interactive terminal: print mode and sessions without one offer no `task` tool and no `background` argument.

- `background = true` starts one. `bash`, `find`, `grep`, and custom tools that permit it take the argument. Every `lookup` starts in the background without it, and other built-in tools stay in the foreground
- A foreground call to one of those tools becomes a task after `experimental.background_after_seconds` active seconds, or when the user sends a message that interrupts the turn. Any other interruption, such as esc or ctrl+d, stops it
- A task runs until it exits, it is stopped, the session closes, or its tool reaches an explicit `timeout`. Time spent queued or awaiting approval does not count towards that
- `experimental.maximum_running_tasks` caps how many run at once. The rest queue
- Completion reports the result and wakes the conversation, so end the turn to wait for a task
- A resume does not restart a task. `task restart` does
- `respawn = true` beside `background = true`, for `bash` alone, starts the task again after each exit under the same identity

`task` offers `status`, `output`, `restart`, `stop`, `discard`, and `list`:

- `output` reads a shell or custom command while it runs, from a buffer of the most recent 256 KiB that reports omitted bytes. A finished task keeps its final result and up to eight earlier ones. The session's tool-output limit still applies
- `restart` reuses the saved arguments, after a resume too. It stops a running call first, and checks access and approvals again
- `stop` kills a `bash` task's whole process group at once with `SIGKILL`, so its `TERM` and `EXIT` traps do not run. A custom tool gets `SIGTERM`, then `SIGKILL` 2 seconds later
- `discard` stops and removes one task. oh keeps only the newest 100 finished tasks

The user does the same in `/tools`, or ctrl+t, which lists every tool call: running ones first, then finished ones, newest first. s, r, and d stop, restart, and discard the chosen task, foreground `bash` calls included, and do nothing on a call that is not a task, such as a `read`. A call that never backgrounded stays out of the bar and the `task` tool. A stop or discard there tells the model.

### Task Names

`task_name` gives a task a short role, such as `build` or `docs`, in 1–10 lowercase letters, digits, or hyphens. It has no effect on a call that finishes in the foreground. Without one, oh assigns `task-1`, `task-2`, and so on.

- Reusing a finished task's name makes the new task its next run, and the receipt names the run. Each earlier run keeps its command and result, and `task output` names its arguments where they differ. `/tools` gives each kept run a row, `build` then `build (2)`, with that run's command and output. s, r, and d act only on the latest run's row
- While a running task holds the name, the new one takes a numbered suffix, such as `build-1`. The whole name is kept
- A foreground call takes a numbered suffix for any name already in use

### Forwarded Ports

`forward_port` beside `background = true` on a `bash` call exposes a server's fixed TCP port. It is offered where the `forward` tool is, or under `--yolo`.

- A confined session forwards the sandbox port once the command has started, through the `forward` tool and its permission. The receipt gives the user's URL when the forward opens within 30 seconds; otherwise a notice gives it later
- Under `--yolo` the server is on the host network, so oh returns its host URL directly
- A failed publication stops the command, and the run fails
- Removing the forward also removes the port from the task, so a restart does not forward it again. Stopping or discarding the task leaves its forward open

## Sandbox Paths

`[grant]` decides which user paths exist; capabilities decide what may be done with them. The path tools (`read`, `ls`, `find`, `grep`, `write`, and `edit`) share one mounted root. A confined shell uses the same grants in the background as in the foreground.

| List    | Path tools              | Shell commands                               |
|---------|-------------------------|----------------------------------------------|
| `read`  | read                    | read                                         |
| `write` | read and write          | read and write                               |
| `exec`  | read                    | read and execute                             |
| `path`  | read                    | read and execute, and appended to its `PATH` |
| `home`  | read, in private `HOME` | read, in private `HOME`                      |
| `deny`  | nothing                 | nothing                                      |

- `write` excludes any `.git` within it, which only `g` makes writable
- `exec` makes a directory runnable by full path alone, since the shell inherits the `PATH` oh was launched with. Use `path` for a directory of binaries. It is appended, so nothing there shadows a host tool of the same name
- `home` exposes a real-home file at the same relative location in private `HOME`
- `deny` takes absolute paths that must exist when oh starts, and a directory denies its whole tree, even inside a granted path. Path tools check it directly, and a confined shell sees each one as an empty, unreadable file or directory. No symlink provides another route
- `host` lists hosts that `fetch` and `network = "proxy"` commands access without asking, as `example.com`, `*.example.com`, or `example.com:443`. A bare name matches any port, `*.` matches subdomains only, and `host.oh.internal:5432` is a port on the user's machine, or every port without the number

A path named more than once combines its access: `write` adds writing, and `exec` or `path` adds execution.

```toml
[grant]
deny = ["~/.ssh", "~/.gnupg"]
read = ["~/src/reference"]
write = ["~/.config/org.crdx/oh/skills"]
exec = ["/opt", "~/.local/share/toolchains"]
path = ["~/.local/state/org.crdx/toolbox/bin"]
home = ["~/.config/git/ignore"]
host = ["proxy.golang.org", "*.example.com:443"]
```

`/grant` gives temporary access, as `r` or `rw`. Both let the shell execute files at or under the path while it has the shell capability.

oh reads `[grant]` once, when it starts, so an edit changes nothing in the running session, in either direction. Tell the user it waits for oh's next run, and that resuming this conversation there is enough to collect it.

### Implicit Access

Beyond `[grant]`, whatever the capabilities, only these are reachable:

- Path tools and the shell can read the system paths commands need, such as `/usr` and selected runtime configuration under `/etc`, and the existing directories inherited through `PATH`. The shell can also execute the executable ones
- Path tools and the shell can write private `.cache` and `/tmp`
- A confined shell also gets its namespaced `/proc`, pseudoterminals, synthetic resolver files, the host language-package proxy cache, and writable runtime devices
- Path tools alone get clipboard drops, and the prompt says so
- Each enabled global skill's directory is open to path tools, and to a confined shell to read and execute, so its bundled scripts need no grant. A project skill gets only the workspace's own access

The shell stays on private loopback networking. Only a call that asks for `network=proxy` gets a proxy out of it, which asks before each new domain on the internet, or `host.oh.internal` on the user's machine.

Under `--yolo`, shell commands are unconfined and `deny` applies to no tool, but path tools keep their mounted root.

### Project Approval

A workspace `oh.toml` may ask for `read`, `write`, `exec`, `path`, `home`, and `host`, which add to the global lists, and for `default.caps`, `skill.include`, and new `[tool.<name>]` tables. Asking grants nothing: when oh next starts, it shows the user what they have not yet approved for that project, in the usual approval prompt, and applies only what they allow. `skill.exclude` applies without asking. To propose access a project needs, add it there and tell the user they will be asked.

- A path is approved as the place it resolves to, so a symlink that later points elsewhere needs approving again
- A tool is approved together with the contents of the files its command names. When any of them changes, calls are refused until the user approves it again. Files that those files run are not covered. Name an output file inside a script rather than in the command, since writing it would count as a change
- Approvals live in oh's state directory, outside every sandbox
- Where nobody can answer, as with `-p`, unapproved access is left out with a warning

## Skills

A skill is a directory holding `SKILL.md`, and the directory name is the skill's name. oh finds them in:

- `<workspace>/.agents/skills/`, for a workflow confined to one repository
- `<workspace>/.agents.local/skills/`, scanned next, for project skills kept out of version control
- `~/.config/org.crdx/oh/skills/`, and every directory in `skill.include`, for global skills. Roots deduplicate by resolved symlink

`skill.exclude` takes an individual skill's directory, not a root, and drops global skills, the built-in one included. A project skill cannot be excluded.

```toml
[skill]
include = ["~/src/dotfiles/oh/skills"]
exclude = ["~/.local/state/org.crdx/oh/skills/oh"]
```

Discovery warns and skips rather than failing. A skill with no description is dropped, and a `name` disagreeing with its directory loses to the directory. Remove a duplicate name rather than relying on which root wins.

This skill is built in. Change it at `internal/app/skill/skills/oh/SKILL.md` in the repository: at startup oh overwrites `<state>/skills/oh/SKILL.md` wherever it differs from the binary's. `<state>` is `OH_STATE_DIR` or `~/.local/state/org.crdx/oh`.

## Source

Read the source to settle a question this skill leaves open. oh is built from the root of the `crdx.org/oh` module, with importable primitives under `pkg/` and command-only packages under `internal/app/`.

`GOPROXY` points at the module cache on disk, so an installed version extracts without network:

```bash
go mod download -json crdx.org/oh@latest
go version -m "$(command -v oh)"
```

`Dir` is the extracted tree, read-only. `Version` is the newest the cache holds, not the newest released. Confirm the running version with the second command before trusting what you read. Where they disagree, the source is older than the running oh and may lack its behaviour. Name the version read.

Where the cache holds no `crdx.org/oh`, ask whether a checkout is granted. One named `oh` is the front page and carries no code; the code is in one named `io`.

Read a dependency's source the same way, by its own module name. `go env GOMODCACHE` names oh's shared module cache rather than the user's, so download rather than looking by hand.

Each session has its own Go build cache, and its shell sets `GOFLAGS=-trimpath` unless the project sets its own. Binaries built there, and tests that find their files through `runtime.Caller`, see module paths, such as `crdx.org/oh/internal/app/shell/policy.go`, rather than absolute ones.

## Changing A Setting

### 1. Choose Layer

Use the global `config.toml` for a setting that follows the user everywhere, and the project's `oh.toml` for one true of that project alone. Capability defaults belong at workspace level.

### 2. Verify Key

Confirm the table and field here first, then in `defaults.toml` and `config.go` where the source is granted.

### 3. Write File

Write only the keys that differ. Comment a capability grant with what it withholds.

### 4. Report Change

Name the capabilities the change adds, and say that a workspace file persists into every future session in that project. Say when it applies: live now, when oh next starts, or in a new session.

## Session Layout

Each session is a directory under `<state>/sessions/`, holding some of:

| File            | Holds                                                       |
|-----------------|-------------------------------------------------------------|
| `chat.md`       | the conversation, human-readable — read this first          |
| `session.jsonl` | the journal, one record per line, and the source of truth   |
| `meta.json`     | the listing metadata, including when it was last written to |
| `debug/`        | optional diagnostic recordings, including `wire.http.zst`   |
| `drops/`        | pasted images and saved tool output                         |

A session records `debug/wire.http.zst` only when `[debug] wire = true` was set as it was created. Resuming never starts or stops it, and its subagents follow it.

A session's scratch directory, `<state>/farm/<name>/`, holds the tree copy and patches of an agent working in a read-only workspace.

`/fork` and `--from` keep the source's provider, model, effort, and fast mode unless `-m` chooses another model, and do not advance `agent.round_robin`. A new session previews its round-robin model when it opens, and advances the rotation only when it is first saved, which stashing a draft does even before its first turn. Sessions opened at the same time can preview the same slot, and saving an older preview never rewinds the rotation.

## Session Liveness

Only `oh --ctl sessions` says whether a session is running or ended:

```bash
oh --ctl sessions              # every stored session
oh --ctl sessions --running    # only the ones still going
oh --ctl sessions -w .         # only the ones in this workspace
oh --ctl sessions --json       # the same listing, with the session and scratch directories in it
```

It reads the lock the running process holds on the journal. Nothing in the directory settles it: an old last message may mean the session ended or is still working, a thinking session has not written recently, and inside a sandbox every modification time may be when the tree was mapped. Read `touched` in `meta.json` only where `oh --ctl` cannot run.

`oh --ctl` finds the state directory through `OH_STATE_DIR`, which oh sets inside its sandbox. It needs the sessions path granted; ask the user where it is not.

Describe a running session as running, and its scratch directory as work in hand. The end of a transcript is only where the record stops, since nothing marks a clean close. Check liveness before drawing any conclusion from a scratch directory, including whether its work has landed.

## Reading Sessions

### 1. Determine Scope

Take both from the invocation rather than asking:

- `N`, how many sessions: the number the user named, or 5
- The query, if any, which is the focus of every summary. With none, summarise generally

### 2. Find Sessions

`oh --ctl sessions --json` lists the newest first, with each one's status, title, workspace, and directories. Take the top `N`, dropping your own session, which is listed as running.

Read `session.jsonl` for a session with no `chat.md`.

### 3. Size Sessions

`wc -l` each. Read a transcript under a few hundred lines whole, and anything larger by range.

### 4. Read Sessions

Work newest first, reading only what answers the question:

- `tail -n 200` for what the session is doing now
- `head -n 60` where the tail leaves the subject unclear, for what it set out to do and in which project
- With a query, `grep -n -i` for it, and `sed -n '<start>,<end>p'` around each hit

Read the next session before deepening the last. Note a session unrelated to the query and move on.

### 5. Report Findings

Digest newest first: a heading per session naming it, its status, and its subject, then what was done or decided and any loose ends. With a query, lead with the cross-session answer.

Where catchup precedes another task, carry the context straight into it.

## Drawing oh

`oh --ctl render <file>` draws oh as a settled screen, for documentation. The drawing is styled rows with no cursor motion, so any renderer that appends can show it, if it handles a scene's sized text and pictures (see below). The file decides what is drawn:

| File     | Drawn as                                                                       |
|----------|--------------------------------------------------------------------------------|
| `.jsonl` | a journal, stored or written by hand, as a resumed session draws it            |
| `.toml`  | a scene: oh runs in a terminal of its own, and the scene's keys are typed in   |
| other    | a stream of terminal output, raw or with `\e` escapes, played until it settles |

- `--width` sets the columns (100). Give a stream the width it was drawn at, the only one that settles it correctly
- `--height` sets a scene's rows (24)
- `--pass` takes one pass of a stream that holds several `=== label ===` passes, as oh's golden captures do

A rendered journal leaves out pictures, and marks each run of rows with the event that drew it, as `ESC ] 7700 ; region=<name> BEL`, closed by `ESC ] 7700 ; BEL`. Terminals ignore the marks. Names are `banner`, `user`, `answer`, `reasoning`, `tool:<name>`, `failure`, `interruption`, `retry`, or the event's kind.

A scene resumes a session in a directory of its own, against the simulator, so the drawing is the same every time. Its oh runs no commands, so it needs no sandbox, and draws a confined session even on a machine that cannot sandbox:

```toml
journal = "conversation.jsonl"            # optional, relative to the scene
model = "claude-opus-5"                   # the model the bar names
effort = "high"                           # the effort the bar lights, one of none to max
history = ["git status", "run the checks"]
keys = ["<ctrl+r>", "run"]                # <name> is a key; anything else is typed
replies = ["Done."]                       # answers to messages the keys send
config = '''
[ui.theme]
appearance = "dark"
'''
settle = "400ms"                          # how long the screen must stay still
yolo = false                              # draw a --yolo session
session = "fluffy-otter"                  # the session's name, tame-impala by default
workspace = "forecast"                    # the workspace directory's name, workspace by default
cell = [16, 38]                           # a cell's width and height in pixels, for pictures

[[usage]]                                 # a subscription usage window for the bar, one table each
window = "5h"
percent = 31
resets_in = "3h20m"                       # from when the bar fetches it, within the window
scope = "opus"                            # optional: the window governs only models naming it
limited = false                           # optional: the window's limit is reached
```

The named keys are `<enter>`, `<alt+enter>`, `<tab>`, `<shift+tab>`, `<escape>`, `<backspace>`, `<delete>`, `<ctrl+delete>`, the arrows, `<ctrl+left>`, `<ctrl+right>`, `<home>`, `<end>`, `<ctrl+.>`, `<ctrl+,>`, `<ctrl+shift+s>`, and `<ctrl+>` with any letter.

Without `[[usage]]`, the bar's usage segment reads "usage n/a", since the simulator has no subscription to report.

A scene's terminal answers as kitty does, so oh draws every feature it has:

- The banner takes its two-row form. The drawing writes the emoji as `ESC ] 66 ; s=2:w=2 ; <emoji> ESC \` on its top row, and leaves its cells out of the row below, since a terminal moves text past them
- Pictures, such as the usage gauges, are drawn. The drawing writes each run of a picture's cells as one PNG, `ESC _ G a=T,f=100,q=2,c=<cells>,r=1 ; <base64> ESC \`, in place of the placeholder cells
