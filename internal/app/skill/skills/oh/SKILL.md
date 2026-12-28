---
name: oh
description: oh's own configuration, capabilities, sandbox grants, skill layout, and stored sessions. Use when editing oh.toml or oh/config.toml, granting an agent read/write/shell/network, adding a sandbox path or a skill, working out why oh refused a file or command, reading what earlier sessions did, or if working on oh itself.
---

# oh

oh is a terminal-based development environment for agents. One session is one conversation, its tools gated by capabilities, its reads and writes confined to granted paths, its journal stored and replayable.

This skill ships inside the binary and describes the version running.

## Configuration

Four sources load in order, each overriding the last:

| Layer        | Path                                          | Scope                    |
|--------------|-----------------------------------------------|--------------------------|
| Defaults     | `internal/app/config/defaults.toml`, embedded | Every session            |
| Global       | `~/.config/org.crdx/oh/config.toml`           | Every session            |
| Workspace    | `<workspace>/oh.toml`                         | Sessions in that project |
| Command line | `--set` on the `oh` command line              | That run of oh           |

Global and workspace files are watched and auto-reload. Most changes apply live. These wait:

| Setting                                                                        | Applies             |
|--------------------------------------------------------------------------------|---------------------|
| `[grant]`, `[skill]`, `[provider]`, `[experimental]`, `agent.forward_hostname` | when oh next starts |
| `[default]` except `tool_output`, model selection, `[tool]`, toolbox           | to new sessions     |

The first group belongs to the process, so a restart that resumes this very conversation picks it up. The second is frozen into the session when it is first created, and a resumed conversation restores what was frozen, so only a new session reads it afresh.

A sandbox grant added mid-session is therefore neither refused nor half-applied: this process never reads it. Nor is one removed mid-session revoked. Say "when oh next starts", not "to new sessions", because the two are not the same thing.

A key nothing reads, including an option a bar segment does not know, is ignored and named in a warning at startup rather than being fatal. A key that is read but holds something invalid does stop startup.

Where `~/.config/org.crdx/oh/` is a symlink into a dotfiles repository, edit the target.

## Global Config

`~/.config/org.crdx/oh/config.toml` holds what follows the user between projects, and needs a `version` key. An absolute `OH_CONFIG_DIR` replaces `~/.config/org.crdx/oh/` wherever this skill names it. Beside it sit `SYSTEM.md`, prepended to every session, and `snippets/`, where each `<name>.md` is the snippet `//name` without being listed anywhere. Its optional YAML frontmatter sets `description` and `arguments` (`required`, `optional`, or `none`). A `[snippet]` entry of the same name takes precedence, and a workspace has no snippet directory of its own.

- `[agent]` — the model a new session talks to: `model`, one `provider/model@effort` selection (written `provider/model` for a model that takes no effort), or `round_robin`, an array of selections or a path, relative to the supplying config, to a file with one selection per line; blank lines are skipped, lines whose first non-whitespace character is `#` are comments, and duplicates add weight. One file may set only one of the two, and a later file's choice replaces an earlier one's whichever it writes
- `agent.resync` defaults to `"1h"`. When the gap between turns reaches that threshold, oh tells the model how much time has passed and asks it to recheck earlier observations. Set a different positive duration or `false` to disable the notice. Changes apply to subsequent turns without a restart
- `agent.forward_hostname` names the host shown for forwarded ports. Include `{session}` exactly once, as in `"{session}.example.test"`. Leave it out to show the numeric address. Changes apply when oh next starts
- `[default]` — what anything new starts with: `caps`, the capabilities a new session opens with; `effort` and `fast`, filling in whatever any model selection leaves out; and `tool_output`, the cap on a tool result
- `[subagent]` — `concurrency` caps how many run at once and reloads live while subagents are offered. The parent chooses a model and effort for each task from the automatic cheap and free model pool. Local sessions delegate only to Ollama models, and remote sessions only to remote models. A follow-up stays on the model its subagent started on
- `[provider.ollama]` — `host` for a local or LAN endpoint
- `[snippet]` — `//name` expansions, inline or `{ file = "path/name.md" }`, whose frontmatter fills any `description` or `arguments` the entry leaves out; `{{ .Arg }}` takes the rest of the line, and a field of any other name, as `{{ .Question }}`, takes it too while naming it `<question>` in completion and help rather than `<args>`; `{{ .Args }}` is the same text split into words
- `[ui]` — `streaming`, `grouping`, `reasoning`, `currency`, `[[ui.view]]`, `[ui.theme]`, `[ui.theme.<palette>]`
- `[[ui.view]]` lists the views ctrl+, cycles through, in the order written. Each has a `name`, a `show` list of any of `user`, `answer`, `reasoning`, `tool`, `task`, `subagent`, `command` (a `/!` result), `notice`, and `failure` (a failed, interrupted, or silent turn), an optional `icon` that the `view` bar segment shows while that view is shown, and an optional `default = true` on at most one view, which oh starts in; without one, oh starts in the first. A view without `show` shows everything. oh ships two: `default` (🙈, everything but `reasoning`, and the default) and `full` (👀, everything). Writing any view replaces both, and `view = []` leaves a single `full` view. The startup banner always shows. A change to the shown view redraws it at once, and a reload that drops it returns to the default view
- `[tool]` — custom tools, each `[tool.<name>]` naming a `command` to run. `[tool.lookup]` and `[tool.fetch]` `permission` and `[tool.bash]` `proxy` say what a granted capability buys: `ask` or `allow`, or `{ rule = "ask", timeout = "2m" }` to change how long its question waits. `[tool.draw]` `enabled` turns on the side panel's `draw` tool
- `[grant]` — paths open in every workspace, to which each workspace asks to add its own
- `[skill]` — skill directories to include and exclude
- `[bar.top]`, `[bar.bottom]` — status bar segments, each naming a `segment` and its options
- `[input]` — `nudge`, defaulting to `"continue"`, is sent by double-enter on an empty input; `speed_dial`, defaulting to `["yes"]`, places messages there through successive tab presses until the input is edited
- `[editor]` — editor command
- `[experimental]` — opt-in settings, read when oh starts; `maximum_running_tasks` caps concurrent tasks at 20 by default, `background_after_seconds` defaults to 5
- `experimental.user_command_timeout` limits `/!` commands. `experimental.response_timeout` limits the wait for conversation response headers. `experimental.stream_idle_timeout` limits silence before and during a conversation stream, resetting whenever bytes arrive. Each defaults to `"10m"` and accepts a positive duration string. The request limits also cover subagent requests. Aside, lookup and authentication requests keep their own limits
- `experimental.subagent_debounce` is how long the parent waits after one subagent reports, so others finishing close behind are delivered in the same turn. It defaults to `"5s"` and accepts a positive duration string
- A setting left out is worked out for you, and an empty one is refused rather than read as "work it out": leave out `ui.currency` to count in dollars and `editor.command` to find an editor
- With no `editor.command`, oh takes `subl` when a display is set, then `$VISUAL`, `$EDITOR`, `vim`, then whichever of `code`, `zed` (both only with a display), `nvim`, `hx`, `micro`, `nano`, `emacs`, `kak`, `ne`, `joe`, `mcedit`, and `vi` comes first. A terminal editor takes over the terminal until it exits. `/conf`, `/edit`, ctrl+g, which edits the input and opens it where the cursor stands, and `/reply` and ctrl+., which open the last answer quoted for an inline reply, all use it

## Workspace Config

`<workspace>/oh.toml` covers sessions in that project alone. Omit `version`. Set only the keys that differ.

Scalars replace. An array replaces rather than merges, so overriding one bar position means restating every segment in it.

A table merges: a later source changes only the keys it sets. This holds for a named entry such as `[tool.<name>]` or `[snippet.<name>]` too, so `--set tool.notify.enabled=false` keeps the rest of `notify`. A snippet's `prompt` and `file` replace each other, and a snippet written as text replaces the whole snippet.

A workspace file comes with whatever repository you cloned, so it may set only what is safe for a project to choose: `[default]`, `[input]`, `[subagent]`, `[snippet]`, `[skill]`, `[bar]`, `[ui]`, `agent.model`, `agent.round_robin`, `agent.resync`, every `[grant]` list but `deny`, and new `[tool.<name>]` tables. Setting anything else fails at startup, naming the file and the setting. That covers:

- `[editor]`, whose `command` runs on your machine
- `grant.deny`, which says what the agent may never reach
- `[provider]`, which says which endpoint the conversation goes to
- `agent.forward_hostname`, which names the host shown for forwarded ports
- `[tool.<name>]` for a built-in tool or one of the user's own, and `granted` for any tool
- `[debug]`, which records and profiles sessions
- `[experimental]`, which is unknown by definition

Those belong to the config that follows you between projects, and paths in them resolve relative to it, with `~` expanded.

Text a workspace file supplies is refused wherever the terminal would obey it rather than draw it, so a bar segment's options hold no control characters.

## Command-Line Settings

`-s` or `--set` sets one setting for one run of oh, over every file. Repeat it for more, and each applies in the order written:

```bash
oh -s 'grant.read+=~/notes' 'summarise my notes'
oh -s 'grant.read=[]' -s 'grant.write=[]' -s ui.currency=GBP
```

- `setting=value` replaces the value, as a file does, so `=[]` clears a list, along with what a project's `oh.toml` asks to add to it
- `setting+=value` appends to a list of text; the value is one entry or a list of them
- The value is read as TOML, and taken as plain text where it is not TOML, so `ui.currency=GBP` needs no quotes
- The person typed it, so it may set anything, `[grant]` and `[tool]` included; relative paths resolve against the workspace
- A reload keeps it on top of the files, and `/new`, `/fork`, and a resume carry it into the next session
- The startup banner names the settings it sets after `--set:`

## Theme

oh carries four palettes, each written under a table of its own: `[ui.theme.dark]`, `[ui.theme.grey-dark]`, `[ui.theme.grey-light]`, and `[ui.theme.light]`. It asks the terminal for its background colour (OSC 11) as it starts and draws in the palette made for it, by how light the background is: below about `#3c3c3c` is dark, below about `#7c7c7c` grey-dark, below about `#cccccc` grey-light, and anything lighter light. A terminal that does not answer is taken to be dark. The background is asked about once per launch, so a terminal that changes its colours mid-session keeps the palette it started with until oh is restarted.

`appearance` under `[ui.theme]` is `auto` by default, and `dark`, `grey-dark`, `grey-light`, or `light` chooses a palette whatever the terminal says. A colour written in one palette's table changes that palette alone; nothing is shared between them.

Every palette value is a space-separated list of one colour and any number of decorations. The colour is `#rrggbb`, or `"default"` for the terminal's own. Anything else fails at startup, as does a second colour.

The decorations are `bold`, `faint`, `italic`, `underline`, `blink`, `reverse`, `hidden`, `strikethrough`, and `overline`. An underline also takes a shape as `underline:single`, `underline:double`, `underline:curly`, `underline:dotted`, or `underline:dashed`, and a colour of its own as `underline:#rrggbb`. Order is free; the terminal decides what it can draw.

| Key             | Paints                                                |
|-----------------|-------------------------------------------------------|
| `text`          | answers, tool calls, typed input, plain code          |
| `dim`           | reasoning, tool results, rules, quotes                |
| `accent`        | prompt, spinner, subject, bullets, chosen rows        |
| `user_bg`       | the background behind a user message                  |
| `note_bg`       | the background behind a note from oh                  |
| `success`       | reads, a cheap turn, a clean git tree                 |
| `info`          | shell, network, git, subagents, diff hunks            |
| `warning`       | writes, changes, a stopped turn, a dirty git tree     |
| `danger`        | failures, hazards, a costly turn, a troubled git tree |
| `heading`       | headings                                              |
| `link`          | links                                                 |
| `skill`         | skill names in a tool call                            |
| `inline_code`   | inline code                                           |
| `code_type`     | types in highlighted code                             |
| `code_literal`  | literals in highlighted code                          |
| `code_operator` | operators in highlighted code                         |
| `code_keyword`  | keywords in highlighted code                          |
| `code_function` | functions in highlighted code                         |
| `code_number`   | numbers in highlighted code                           |
| `code_comment`  | comments in highlighted code                          |
| `diff_add`      | inserted lines                                        |
| `diff_del`      | deleted lines                                         |

| Key             | `dark`    | `grey-dark` | `grey-light` | `light`   |
|-----------------|-----------|-------------|--------------|-----------|
| `text`          | `default` | `default`   | `default`    | `default` |
| `dim`           | `#969896` | `#cfcfcf`   | `#383b3e`    | `#6e7175` |
| `accent`        | `#c08050` | `#ffc49a`   | `#6a3210`    | `#a65d2e` |
| `user_bg`       | `#343541` | `#46464e`   | `#c4c4cc`    | `#e8e8ef` |
| `note_bg`       | `#303a43` | `#424b52`   | `#bec8d0`    | `#e2eaf0` |
| `success`       | `#4c9a2c` | `#b4f09c`   | `#1f4a0f`    | `#3a7d1f` |
| `info`          | `#81a2be` | `#bcdcff`   | `#1c3d63`    | `#3d6d9a` |
| `warning`       | `#cfad00` | `#ffe27a`   | `#563f00`    | `#8f6a00` |
| `danger`        | `#cc6666` | `#ffb8b8`   | `#761616`    | `#b83c3c` |
| `heading`       | `#cfad00` | `#ffe27a`   | `#563f00`    | `#8f6a00` |
| `link`          | `#81a2be` | `#bcdcff`   | `#1c3d63`    | `#3d6d9a` |
| `skill`         | `#e0a0c0` | `#ffcce0`   | `#6a1f48`    | `#a83d72` |
| `inline_code`   | `#c08050` | `#ffc49a`   | `#6a3210`    | `#a65d2e` |
| `code_type`     | `#f0c674` | `#ffe9a8`   | `#573a00`    | `#8a5f00` |
| `code_literal`  | `#b5bd68` | `#e2f0a0`   | `#3a4700`    | `#5f7300` |
| `code_operator` | `#8abeb7` | `#b0f4ea`   | `#0e4741`    | `#2c7870` |
| `code_keyword`  | `#c9a6d4` | `#f2d0ff`   | `#562670`    | `#8a4fa3` |
| `code_function` | `#81a2be` | `#bcdcff`   | `#1c3d63`    | `#3d6d9a` |
| `code_number`   | `#c08050` | `#ffc49a`   | `#6a3210`    | `#a65d2e` |
| `code_comment`  | `#969896` | `#cfcfcf`   | `#383b3e`    | `#6e7175` |
| `diff_add`      | `#4c9a2c` | `#b4f09c`   | `#1f4a0f`    | `#3a7d1f` |
| `diff_del`      | `#cc6666` | `#ffb8b8`   | `#761616`    | `#b83c3c` |

`user_bg` and `note_bg` paint backgrounds; keep both near the darkness or lightness of their palette's defaults, since the text on them is the terminal's own. Every other key is a foreground. A decoration reaches every role the key paints, so `dim = "#969896 italic"` italicises tool results as well as reasoning.

```toml
[ui.theme]
appearance = "auto"

[ui.theme.dark]
danger = "#cc6666 bold"
warning = "#cfad00 underline:curly underline:#cc6666"
dim = "default faint"

[ui.theme.light]
user_bg = "#f0ece4"
```

### Tool calls

`[ui.theme.tool.<tool>]` styles one tool's calls. Its `default` holds the tool's own appearance, and every other key is one of the tool's actions. An appearance takes `name`, which replaces the displayed command name; `paint`, which colours that name; and `focus`, which colours the focused part of its subject, such as the skill name within a path. Omitted fields inherit from the previous config layer and ultimately the defaults.

An action inherits `paint` and `focus` from its tool's `default`, and is named after its own key unless it sets a `name`, so `start = {}` says "the tool's paint, called start". A tool with no actions takes only a `default`. Every action key is read as an action, so `default` is reserved and no tool has an action called `default`, `name`, `paint`, or `focus`.

A paint is either a direct theme paint or one of `text`, `dim`, `accent`, `success`, `info`, `warning`, `danger`, and `skill`. A direct paint takes the same colour and decorations as an ordinary theme value.

```toml
[ui.theme.tool.skill]
default = { name = "consult-chart", paint = "#e6a8ff bold", focus = "#e6a8ff" }

[ui.theme.tool.task]
default = { paint = "info" }     # every task action that sets no paint of its own
restart = { name = "relaunch" }
stop = { name = "scuttle", paint = "danger" }

[ui.theme.tool.forward]
add = { name = "open-gangway" }
remove = { name = "close-gangway", paint = "danger" }
```

| Tool      | Action    | Default name | Default paint | Focus  |
|-----------|-----------|--------------|---------------|--------|
| `read`    | `default` | `read`       | `text`        | accent |
| `skill`   | `default` | `load`       | `skill`       | skill  |
| `ls`      | `default` | `ls`         | `text`        | accent |
| `find`    | `default` | `find`       | `text`        | accent |
| `grep`    | `default` | `grep`       | `text`        | accent |
| `write`   | `default` | `write`      | `text`        | accent |
| `edit`    | `default` | `edit`       | `text`        | accent |
| `bash`    | `default` | `$`          | `info`        | accent |
| `bash`    | `proxy`   | `$`          | `danger`      | accent |
| `lookup`  | `default` | `lookup`     | `info`        | accent |
| `fetch`   | `default` | `fetch`      | `info`        | accent |
| `title`   | `default` | `title`      | `text`        | accent |
| `draw`    | `default` | `draw`       | `text`        | accent |
| `task`    | `default` | `manage`     | `text`        | accent |
| `task`    | `status`  | `status`     | `text`        | accent |
| `task`    | `output`  | `cat`        | `text`        | accent |
| `task`    | `restart` | `restart`    | `text`        | accent |
| `task`    | `discard` | `discard`    | `text`        | accent |
| `task`    | `stop`    | `stop`       | `text`        | accent |
| `task`    | `list`    | `list`       | `text`        | accent |
| `forward` | `default` | `forward`    | `text`        | accent |
| `forward` | `add`     | `forward`    | `text`        | accent |
| `forward` | `remove`  | `close`      | `text`        | accent |
| `forward` | `list`    | `list`       | `text`        | accent |

A tool that sets no paint draws its name in `text`. A tool's `default` is also the malformed-call fallback for `task` and `forward`; valid calls use their action. An unlisted custom or removed tool keeps its recorded name and is drawn in `text` too, and a custom tool is themed the same way, by its own name.

A tool records its semantic kind rather than its themed name, joining the tool and the action with an underscore as in `task_restart`, so changing `task.restart` rewrites old and new restart calls alike when the conversation replays. `skill` is an ordinary tool: its `load` name and mauve paint come entirely from this table rather than a renderer exception. Its subject remains the complete linked skill path.

A live theme reload clears and replays the complete conversation, so vocabulary, command colours, and focused argument colours change throughout scrollback at once. Resume, preview, and print also render with the active tool theme.

Some styling is fixed in the binary, and no theme key reaches it: the italics on reasoning and preview hints, the bold on a heading, and the simulation gradient, which has a form for each palette. `pkg/ui/style/theme.go` and `style.go` are canonical.

## Bar

The bar is the pair of rules drawn above and below the input block. `[bar.top]` and `[bar.bottom]` each take `left`, `center`, and `right`, an array of tables where every entry names a `segment` and sets that segment's own options.

```toml
[bar.bottom]
left = [
    { segment = "mode-toggle" },
    { segment = "workspace-dir", type = "short" },
    { segment = "git-branch", rate = "10s" },
]
right = [
    { segment = "local-time", format = "15:04:05" },
    { segment = "session-name", emoji = true },
    { segment = "scroll-overflow", direction = "down" },
]
```

A segment drawing nothing is left out, and ` ─ ` joins whatever is left. Each of the six positions is independent, a segment may appear in several, and an array replaces rather than merges, so restate the default entries of any position you override.

The right side is drawn whole, and the left and centre are then fitted into what remains, so a long right side costs both of them their room. Within a position the rightmost segment sheds detail first, each one going down to its barest form before any segment is dropped at all, and a segment is then dropped from the left. `grants` and `forwards` trade their last entries for a `+3`; `active-model` shortens to its capitals and then drops its squares; `context-usage` sheds its window and then its count; `subscription-usage` sheds its age, then its gauges, then its labels, then whole windows, keeping a limited one over an unlimited one and an unlimited one over a stale one. Every other segment is drawn whole or dropped. The centre must still sit centred against the full width, so it suits something short and steady.

`/info` draws every segment there is with its current value, naming those drawing nothing, which is how to judge one before putting it in the bar.

| Segment              | Draws                                                                          | Options                                       |
|----------------------|--------------------------------------------------------------------------------|-----------------------------------------------|
| `active-model`       | the model, its effort as a ladder of squares, and `⚡` when fast               | none                                          |
| `activity-spinner`   | `frames` in turn while a turn runs, and `idle` otherwise                       | `idle`, `frames`, `rate`, each with a default |
| `cache-usage`        | what share of the last request the provider read from cache                    | none                                          |
| `context-usage`      | the context filled, as a percentage and used over total tokens                 | none                                          |
| `fast-mode`          | `⚡` for the fast model, `·` for the standard one                              | none                                          |
| `forwards`           | ports as links, prefixed by associated tasks                                   | none                                          |
| `git-branch`         | the workspace's branch, or a short hash when detached                          | `rate`, default `5s`                          |
| `git-status`         | a dot for clean, dirty, or mid-operation, then `↑` ahead and `↓` behind        | `rate`, default `5s`                          |
| `grants`             | each granted path, grouped under its access flags, linked to the path it names | `type`: `base`, `short`, or `full`            |
| `tasks`              | a mark and name per task, a finished one lingering 30 seconds                  | none                                          |
| `local-time`         | the clock, its refresh following the format's finest field                     | `format`, a Go layout, default `15:04`        |
| `mode-toggle`        | the capability letters, lit where granted and dim where not                    | none                                          |
| `scroll-overflow`    | how many input lines are hidden that way, and nothing where none are           | `direction`: `up` or `down`, and no default   |
| `session-emoji`      | the emoji drawn from the session name                                          | none                                          |
| `session-name`       | the session name linked to its directory                                       | `emoji`, `true` to append it                  |
| `session-spend`      | what the session has cost, in `ui.currency`                                    | none                                          |
| `subscription-usage` | a gauge per subscription window, with its freshness and any limit              | `rate`, default `5m`                          |
| `turn-count`         | `#n`, and nothing before the first turn                                        | none                                          |
| `turn-timer`         | minutes waited then minutes worked, the running one of the two lit             | none                                          |
| `view`               | the shown view's icon, or `💬`, while a view other than the default is shown   | none                                          |
| `workspace-dir`      | the workspace directory, linked to it                                          | `type`: `base`, `short`, or `full`            |

A `rate` or a duration takes Go's form, as `125ms`, `10s`, or `5m`. A segment refusing an option says which position it sits in and what the option wanted instead, and startup stops there.

## Capability Flags

`default.caps` is a string of flags, defaulting to `rx`, and applies when the command line names none. Read is implied whatever the string says. A custom tool may add another flag through its `group`.

| Flag | Grants                                               |
|------|------------------------------------------------------|
| `r`  | Read files within the granted paths                  |
| `w`  | Write the workspace, excluding anything under `.git` |
| `x`  | Run shell commands                                   |
| `n`  | Network beyond the sandbox's private loopback        |
| `g`  | Write under `.git`, which `w` alone refuses          |
| `l`  | The lookup tool                                      |

The user toggles capabilities at runtime, so `default.caps` is a starting posture, not a ceiling.

Grant the narrowest set that does the job. Leave `default.caps` to the user: propose a string and name the capabilities it adds. In a workspace `oh.toml`, any flag beyond the user's own `default.caps` waits for their approval, as project grants do.

## Tool Configuration

`[tool.<name>]` declares a custom tool, which runs the command in `command`. A built-in tool cannot be overridden: its table takes only the settings below, and any other field fails startup.

Put a tool that follows the user in the global config, and one that belongs to a project in its `oh.toml`, where it waits for the user's approval. Unknown fields under `[tool]` fail startup instead of becoming warnings. A session freezes the tool definition and group it was offered with. Permission rules are checked again when oh restarts, including on resume. Changes to `[tool]` while this process runs wait until its next start, except lookup and fetch `permission` and bash `proxy`, which reload live.

For `lookup` and `fetch`, `permission` is the rule for the gated action itself: lookup allows and fetch asks unless configured otherwise. Fetch asks about each new destination it connects to, redirects included, through the same check as the proxy, so it can access the same places: the internet by name, and the user's machine as `host.oh.internal`. `permission = "allow"` covers the internet only: fetch still asks about the user's machine and local network unless `grant.host` names the host. `[tool.bash] proxy` decides what each new destination of a `network = "proxy"` call needs, asking unless configured otherwise, and takes the same values as `permission`. The proxy still requires `n`. `proxy` on another tool fails startup.

`[tool.draw] enabled = true` offers the `draw` tool to new sessions. It is off by default, and no other built-in tool takes `enabled`. The model draws text or ASCII art with it in a panel at the top right of the terminal, as one frame or as several that play once, or over and over when the call sets `loop`. It can read the frames from a text file that `read` could open, each drawn as it will look, with a line of only `%` between them. The panel stays in view until the next call replaces it. ctrl+o hides it and shows it again. An animation pauses while the panel is out of view.

```toml
[tool.draw]
enabled = true

[tool.fetch]
permission = "allow"

[tool.bash]
proxy = { rule = "ask", timeout = "2m" }
```

## Custom Tools

`[tool.<name>]` with a new name adds a custom tool. The model calls it like a built-in tool. It runs the command in `command`.

The table name is the tool name. Use lowercase letters, digits, and underscores. Start with a letter. A built-in name cannot declare a custom tool.

The command runs on the host, in the workspace directory. The sandbox does not confine it. A configured `group` gates it through a mode flag. With `permission = "ask"`, oh asks before each call and shows the call's arguments.

| Key           | Holds                                                            |
|---------------|------------------------------------------------------------------|
| `version`     | positive compatibility version; `1` by default                   |
| `description` | what the tool does; required                                     |
| `command`     | a bash script, or an array to run as a command; required         |
| `parameters`  | the arguments the model supplies, each one a table               |
| `subject`     | the primary parameter; the first by default                      |
| `timeout`     | the limit for one call; `30s` by default and unlimited as a task |
| `concurrency` | maximum simultaneous calls; `1` by default                       |
| `group`       | one lowercase mode flag that must grant access                   |
| `enabled`     | offer the tool to new sessions; `true` by default                |
| `background`  | permit background calls; `false` by default for custom tools     |
| `granted`     | grant its custom group at session start; `false` by default      |
| `permission`  | `ask` to ask before each call; `allow` by default                |
| `protocol`    | `jsonl` to speak the tool protocol; `argv` by default, for now   |

A tool without `protocol = "jsonl"` takes its arguments as `--name value` options and does not speak the protocol. Its stdout and stderr together are the result, and a nonzero status fails the call. Status 75 asks the person, with the first output line as the question and the rest as its detail. After approval, oh runs the command again with `OH_APPROVED=1`. This default is temporary, so give every new tool `protocol = "jsonl"`.

The model reads the description alone to choose a tool. Write it for the model. The subject leads the tool's call row. Remove a tool's table or set `enabled = false` to stop offering it in new sessions.

`concurrency` greater than one lets separate calls to this custom tool run together, up to that limit and `experimental.maximum_running_tasks`. Calls beyond the limit wait for a slot without consuming their command timeout. A task waiting for a slot shows as queued. This setting does not split one call into multiple tasks or make the model issue a batch; it only permits parallel execution when one model response contains multiple calls, or when calls run as background tasks. Leave it at one for commands that share mutable state without their own locking.

A group using `r`, `x`, `w`, `s`, `n`, `l`, or `g` follows that built-in capability and ignores `granted`. A custom group letter appears after the built-in letters in the mode display, as in `rxw nglabc`, and ctrl+x followed by that letter toggles every tool in its group. Set `granted = true` on a tool in a custom group or add the letter to `default.caps` to grant the group initially. Enabling one tool grants every tool sharing its group. An explicit `-c` overrides both defaults. Read is always granted, so a tool in group `r` is always available.

A session freezes each tool's description, parameters, group, and version. Keep the version when edits remain compatible with calls using the frozen definition. Increase it when the tool interprets a call differently or changes its effects or guarantees. A resumed session delegates a matching version to the current implementation while continuing to show the model its frozen definition. A changed version disables the tool for that conversation and tells the model both versions.

Give each parameter a `name`, a `kind`, and a `description`. Add `optional = true` where the model can leave it out. Add `values` for an enum. The kinds are `string`, `integer`, `boolean`, `strings` (a list of text), `enum`, which is refused unless `values` holds it, and `intent`.

An `intent` parameter asks the model to say what a call is for in a 5 to 7 word phrase, which leads the tool's call row. It must be named `intent`, and oh writes its description: `description` holds only the question the phrase answers, such as `what this commit is for`, and `example` holds a sample phrase. Leave either out to take oh's own. A `string` parameter named `intent` leads the row too, with whatever description it is given.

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

Write `command` as a string to hold a whole script in the config. oh runs it with bash in the workspace, under `set -euo pipefail`. Its first argument is `$1`. oh keeps standard input open, so take the `hello` with `read -r` and never read to the end:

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

In an array, oh resolves the first word against the config file when the word holds a `/`. It resolves a later word the same way when the word starts with `./` or `../`. It leaves a bare word to `PATH`. A command oh cannot find stops startup. The message names the config file and the tool.

### The Tool Protocol

A command with `protocol = "jsonl"` talks to oh in JSON Lines: one JSON object per line, on its standard input and output. Standard output carries messages and nothing else. Standard error is the call's live output, which the model does not see. The command runs in the workspace, and the fixed words of `command` arrive as its arguments. It reads the tool name from `OH_TOOL`, the session name from `OH_SESSION`, and the host path of the session's scratch directory from `OH_SCRATCH_DIR`. `OH_CAPS` holds the session's built-in capability flags at the start of each call, such as `rxws`, without custom group letters. If `OH_CAPS` is absent, assume no additional capabilities.

Every message has a `type`. Both sides ignore a type or a key they do not know.

| Type        | From    | Keys                           | Meaning                                   |
|-------------|---------|--------------------------------|-------------------------------------------|
| `hello`     | oh      | `arguments`, `width`, `height` | the parameters, and the side panel's size |
| `frame`     | command | `title`, `text`                | a picture, its rows split by line breaks  |
| `animation` | command | `title`, `frames`, `interval`  | a list of pictures to play in turn        |
| `approval`  | command | `question`, `text`, `fields`   | ask the user, and wait for the answer     |
| `approval`  | oh      | `values`                       | the user approved, with these values      |
| `goodbye`   | command | `text`, or `error`             | `text` for the model, or `error` to fail  |

`hello` is the first line, and `goodbye` is the last message. The parameters arrive as typed JSON.

The call succeeds when the command sends `goodbye` without an `error` and exits 0, and the model reads the `goodbye` text. A command that exits without a `goodbye` fails with its standard error, and so does one that writes anything but a message to standard output. A timeout fails the same way. oh keeps the most recent 256 KiB of standard error and reports omitted bytes. oh stops a command by closing its standard input and sending `SIGTERM`, then `SIGKILL` 2 seconds later.

A command that needs the user's word before it goes on sends an `approval` and reads the reply from its standard input. oh shows the question in the same prompt as its own approvals. Only `question` is required. `text` goes under it, and may have several lines. `fields` is a list of `{"name": "message", "value": "...", "editable": true}`, shown in order. The user can press tab to change the value of a field marked `editable` before approving, and can only read the others.

```
{"type":"approval","question":"Commit these files?","text":"main.go\ntool.go","fields":[{"name":"branch","value":"main"},{"name":"message","value":"Fix the build","editable":true}]}
{"type":"approval","values":{"branch":"main","message":"Fix the build on arm64"}}
```

`values` holds every field, so use what it says and not what the command sent. oh tells the model which fields the user edited, so the command does not have to. oh replies only to a yes: if the user denies it or does not answer in time, oh stops the command. The time the user takes does not count towards `timeout`. A user who allows the tool for 5 minutes or for the session approves its later requests too, with the values they arrive with. Under `permission = "ask"` the arguments are shown as fields that cannot be edited. An `intent` argument goes under the question instead, whichever way the tool asks.

`width` and `height` give the side panel's room in columns and rows. The panel sits in the top right corner. oh decides its size, which can differ from call to call, so read it from every `hello` and never write it into a tool or its description. oh sends the same size whatever the size of the terminal. Each `frame` replaces the panel's picture and shows the panel again if the person hid it with ctrl+o. The `title` goes in the panel's top border, cut if it is too long, and the tool's name stands in for a missing one. oh draws the text as it is and never wraps it. One line break at the start or the end adds no row. The text may hold ANSI colour and style codes, `ESC [ … m`, which take no width. A colour left open carries on to the next row, and never reaches the border. A frame wider or taller than the panel, a title holding any control character, a row holding any other control character, or a frame sent with no panel fails the call. A size failure names the panel's size, so the model can try again within it. A terminal too small for the panel shows less of it, and marks what it cuts.

An `animation` holds its pictures in `frames`, each written like the `text` of a `frame`, and `interval` is the time each one stays, from 50 to 60000 milliseconds. oh plays them once and stops on the last. The command does not wait for that, so send `goodbye` straight after. The next `frame` or `animation` replaces one that is still playing. A frame that does not fit fails the call before any of them shows, and the failure names it. A resumed session shows the last frame, and never plays the animation again.

While an animation of five seconds or longer plays, the right of the top border shows the time played and the whole time, as in `0:49 / 2:01`. It goes on the last frame. A loop starts it again on each pass, and it goes when the loop is stopped.

While the panel shows, alt+left and alt+right step through every frame it has shown since the conversation began, wrapping at either end. alt+up and alt+down stop only at the first frame of each drawing and the last frame of the latest one. None of them does anything while an animation is playing. alt+esc goes back to the latest frame, stopping any animation. Whenever no time is showing, the right of the top border shows the frame's place among every frame so far, as in `2 / 5`, dim on the latest frame and in the accent colour on an earlier one. The next picture takes the panel back. A resumed session keeps the frames of the last picture each call sent.

A shell script that needs no Go reads the `hello` line and prints one `goodbye`:

```bash
#!/bin/bash
read -r hello
echo "looking up the weather" >&2
echo '{"type":"goodbye","text":"sunny"}'
```

The Go package `crdx.org/oh/tool` is the client. `tool.Run` serves one call: it decodes the arguments into the handler's `tool.Call[A]` as `call.Args`, runs the handler, sends its result as the `goodbye`, and cancels the handler's context when oh stops the call. `call.Approve` asks for approval and returns the values that were approved. `crdx.org/oh/tool/tooltest` runs a handler against oh's own side of the protocol, for tests, and `tooltest.RunWith` takes the answers to give.

```go
type Args struct {
    City string `json:"city"`
}

func main() {
    tool.Run(func(_ context.Context, call tool.Call[Args]) (string, error) {
        return "sunny in " + call.Args.City, nil
    })
}
```

```go
values, err := call.Approve(tool.Approval{
    Question: "Commit these files?",
    Fields:   []tool.Field{{Name: "message", Value: message, IsEditable: true}},
})
```

`-t` selects the tools for a session, custom tools included. `-t weather` also offers `task` when weather permits background calls. New definitions reach new sessions; an incompatible change disables the tool in sessions that froze its previous contract.

A backgroundable tool accepts `background = true` on a call. `bash`, `find`, and `grep` always permit it, and every `lookup` starts in the background without it; other built-ins stay in the foreground. A foreground call to an eligible tool hands its same invocation to the background after `experimental.background_after_seconds` active seconds, 5 by default. Sending a message that interrupts the turn also hands a running foreground call to the background; every other interruption, such as esc or ctrl+d, stops it. A task runs until it exits, it is stopped, the session closes, or its tool reaches an explicit `timeout`. Time spent queued or awaiting approval does not consume an explicit timeout. `experimental.maximum_running_tasks` caps concurrent tasks at 20 by default, and additional tasks wait in the queue. Both settings are read when oh starts. `bash` alone also accepts `respawn = true` beside `background = true`, retaining the same task identity across runs. Use `task` for status, output, restart, stop, discard, and list. The person does the same in `/tasks`: it lists every task, foreground calls included, beside the chosen one's output, and s, r, and d stop, restart, and discard. `/tools`, which ctrl+t also opens, lists every other tool call beside its arguments and output, and t switches between the two. Calls that never backgrounded stay out of the bar and the `task` tool. A stop or discard from the keyboard tells the model. Stopping a `bash` task kills its whole process group at once with `SIGKILL`, so its `TERM` and `EXIT` traps do not run. A custom tool gets `SIGTERM` first, then `SIGKILL` after a grace of 2 seconds. Completion reports its result and wakes the conversation, so end the turn to wait for a task. Tasks need an interactive terminal: print mode and sessions without one offer no `task` tool and no `background` argument. A task ends when oh closes and does not restart automatically on resume; `task restart` starts it again.

Set `task_name` to choose a short role such as `build` or `docs` if the call runs in the background. The name has no effect if the call finishes in the foreground. Names use 1–10 lowercase letters, digits, or hyphens. A background task that names a finished task becomes that task's next run, and its receipt names the run. Each earlier run keeps its own command and result. `task output` names an earlier run's arguments where they differ. `/tasks` lists each kept run as its own row, `build` for the first run and `build (2)` for the next, and shows that run's command and output; s, r, and d act only on the latest run's row. While a running task holds the name, the new task keeps the whole name and receives a numbered suffix, such as `build-1`. A foreground call takes a numbered suffix for any name already in use. Without a name, oh assigns `task-1`, `task-2`, and so on.

Set `forward_port` beside `background = true` on a `bash` call to expose a server's fixed TCP port. It is offered only where the `forward` tool is offered, or under `--yolo`. In a confined session, oh forwards that sandbox port once the command has started, through the `forward` tool and its permission. The receipt gives the user's URL when the forward opens within 30 seconds; otherwise a notice gives it later. Under `--yolo`, the server uses the host network, so oh returns its host URL directly. A failed publication stops the command and the run fails. Removing the forward also removes the port from the task, so a restart does not forward it again. Stopping or discarding a task leaves its forward open.

`task restart` reuses the saved tool arguments, including after a resume. It stops a running invocation before starting the next run. It checks current access and approvals again. `task discard` stops and removes one task. oh keeps only the newest 100 finished tasks.

`task output` reads collected output while a shell or custom command is still running. The live buffer keeps the most recent 256 KiB and reports omitted bytes. Finished tasks retain their final result and up to eight previous run results. The session's tool-output limit still applies.

## Sandbox Paths

`[grant]` decides which user paths exist; capabilities, starting from `default.caps`, decide what may be done with them. The six structured path tools (`read`, `ls`, `find`, `grep`, `write`, and `edit`) share one mounted filesystem root. Sandboxed `bash` tasks use the same prepared grants as foreground commands.

- `deny` — absolute paths that path tools and confined shell commands cannot access, even inside a granted path; a denied directory denies its whole tree, and each path must exist when oh starts
- `read` — read-only to path tools and shell commands
- `write` — readable and writable to path tools and shell commands, apart from any `.git` within it, which only `g` makes writable
- `exec` — read-only to path tools, and readable plus executable to shell commands
- `path` — the same as `exec`, and appended to the shell's `PATH`
- `host` — hosts that `fetch` and `network = "proxy"` commands access without asking, as `example.com`, `*.example.com`, or `example.com:443`; a bare name matches any port, `*.` matches subdomains only, and `host.oh.internal:5432` is a port on the user's machine, where leaving out the port grants every port
- `home` — expose a real-home file at the same relative location in private `HOME`; it is read-only to path tools and shell commands

Access combines when the same path is named more than once: `write` adds writing and `exec` or `path` adds execution.

Temporary `/grant` access takes `r` or `rw`; both let the shell execute files at or under the path whenever shell capability is enabled.

Two implicit sets use the same source functions for both enforcement paths: the system paths needed to run commands (such as `/usr` and selected runtime configuration under `/etc`), and existing directories inherited through `PATH`. Path tools can read both sets; shell commands can also execute the executable directories. Beyond those sets and the exceptions below, a path absent from `[grant]` is unreachable however generous the caps.

A confined shell receives a few runtime grants that do not represent ordinary user paths: its namespaced `/proc`, pseudoterminals, synthetic resolver files, host language-package proxy cache, and writable runtime devices. Private `.cache` and `/tmp` are writable to both path tools and shell commands. Clipboard drops are mounted for path tools specifically and are identified that way in the prompt; they are not general shell grants. Each enabled global skill's directory is mounted for path tools and also given to a confined shell to read and execute, so a skill's bundled scripts run without a `[grant]` entry; a project skill gets nothing beyond the workspace's own grant. Under `--yolo`, only shell commands become unconfined—structured path tools retain their mounted-root restrictions. A background `bash` call uses the same filesystem policy as a foreground one. Only a call explicitly requesting `network=proxy` gets a proxy out of private loopback networking, and the proxy asks before accessing each new host: by name on the internet, or as `host.oh.internal` on the user's machine.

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

An `exec` grant makes a directory runnable, not findable: the shell inherits the `PATH` oh was launched with, so a tool granted that way is reachable only by its full path. `path` grants the same and puts the directory on `PATH` as well, which is what a directory of binaries wants. It is appended rather than prepended, so nothing there can shadow a host tool of the same name.

A workspace `oh.toml` may ask for `read`, `write`, `exec`, `path`, `home`, and `host`, which add to the global lists, and for `default.caps`, `skill.include`, and new `[tool.<name>]` tables. Asking grants nothing. `skill.exclude` applies without asking. A tool runs outside the sandbox, so it is approved together with the contents of the files its command names. When any of them changes, calls to the tool are refused until the user approves it again. Files that those files run in turn are not covered. Do not name an output file in the command, since writing it would count as a change: put it in a script instead. When oh next starts, it shows the user what they have not yet approved for that project, in the same prompt as every other approval, and applies only what they allow. A path is approved as the place it resolves to, so a symlink that later points elsewhere needs approving again. Approvals live in oh's state directory, outside every sandbox. Where nobody can answer, as with `-p`, unapproved access is left out with a warning. To propose access a project needs, add it to that project's `oh.toml` and tell the user they will be asked.

Path tools check denied paths directly, and confined shell commands see each one replaced by an empty, unreadable file or directory. A symlink cannot provide another route to a denied path. Under `--yolo`, deny rules do not apply to any tool.

Every setting here is read once, when oh starts. Editing `[grant]` changes nothing about the session running now, in either direction, so tell the user the grant waits for oh's next run and that resuming this conversation in that run is enough to collect it.

## Skills

A skill is a directory holding `SKILL.md`, and the directory name is the skill's name.

This one is built in, written to `<state>/skills/oh/SKILL.md` at startup and rewritten when the binary's content differs; `<state>` is `OH_STATE_DIR` or `~/.local/state/org.crdx/oh`. Change it at `internal/app/skill/skills/oh/SKILL.md` in the repository; the next startup overwrites any edit to the copy.

Project skills live in `<workspace>/.agents/skills/<name>/SKILL.md`, discovered automatically. A workflow confined to one repository belongs here. `<workspace>/.agents.local/skills/` is scanned the same way, after `.agents/skills`, for project skills kept out of version control.

Global skills live in `~/.config/org.crdx/oh/skills/`, always scanned, plus every directory in `skill.include`. Roots deduplicate by resolved symlink.

`exclude` takes an individual skill's directory rather than a root, and drops global skills, the built-in one included. A project skill cannot be excluded.

```toml
[skill]
include = ["~/src/dotfiles/oh/skills"]
exclude = ["~/.local/state/org.crdx/oh/skills/oh"]
```

Discovery warns and skips rather than failing. A skill with no description is dropped. A `name` disagreeing with its directory loses to the directory. Two roots may supply the same name, so remove the duplicate rather than relying on either winning.

## Source

oh is built from the root of the `crdx.org/oh` module. Its importable primitives live under `pkg/`, and its command-only packages live under `internal/app/`. Read them to settle a question this skill leaves open.

oh points `GOPROXY` at the module cache on disk, so an installed version extracts without network:

```bash
go mod download -json crdx.org/oh@latest
```

`Dir` is the extracted tree, read-only. `Version` is what `@latest` resolved to, which is the newest version the cache holds rather than the newest released.

Read a dependency's source the same way, naming that module.

`go env GOMODCACHE` names oh's shared module cache rather than the user's, so download the module rather than going looking by hand.

oh gives each session its own Go build cache and sets `GOFLAGS=-trimpath` in the shell. A binary built in a session names its source files by module path, such as `crdx.org/oh/internal/app/shell/policy.go`, rather than by absolute path. A test that finds its files through `runtime.Caller` sees that module path too, and a project setting its own `GOFLAGS` replaces the setting.

Confirm the version before trusting what you read:

```bash
go version -m "$(command -v oh)"
```

Where the two disagree the source is older than the running oh, and behaviour it lacks may be newer. Name the version read.

Where the cache holds no `crdx.org/oh`, ask whether a checkout is granted. One named `oh` is the front page and carries no code; the code is in one named `io`.

## Changing A Setting

### 1. Choose Layer

Global `config.toml` for a setting that follows the user everywhere; the project's `oh.toml` for one true of that project alone. Capability defaults belong at workspace level.

### 2. Verify Key

Confirm the table and field here first, then in `defaults.toml` and `config.go` where the source is granted.

### 3. Write File

Write only the keys that differ. Comment a capability grant with what it withholds.

### 4. Report Change

Name the capabilities the change adds, and that a workspace file persists into every future session in that project. Say which of the three the setting is — live now, at oh's next start, or in a new session — and never blur the last two together.

## Session Layout

`/fork` and `--from` keep the source's provider, model, effort, and fast mode unless you choose another model with `-m`. They do not advance `agent.round_robin`.

A new session previews its round-robin model when it opens and advances the rotation only when it is first saved. Stashing a draft saves the session even before its first turn. Sessions opened at the same time can preview the same slot; saving an older preview never rewinds the rotation.

Each session is a directory under `<state>/sessions/`, holding some of:

| File            | Holds                                                       |
|-----------------|-------------------------------------------------------------|
| `chat.md`       | the conversation, human-readable — read this first          |
| `session.jsonl` | the journal, one record per line, and the source of truth   |
| `meta.json`     | the listing metadata, including when it was last written to |
| `debug/`        | optional diagnostic recordings, including `wire.http.zst`   |
| `drops/`        | pasted images and saved tool output                         |

A session records `debug/wire.http.zst` only when `[debug] wire = true` was set as it was created; resuming never starts or stops it, and its subagents follow it.

Each session has a scratch directory under `<state>/farm/<name>/`, holding the tree copy and patches of an agent working in a read-only workspace.

## Session Liveness

A session is either running or ended, and nothing inside its directory says which. `oh --ctl sessions` says:

```bash
oh --ctl sessions              # every stored session
oh --ctl sessions --running    # only the ones still going
oh --ctl sessions -w .         # only the ones in this workspace
oh --ctl sessions --json       # the same listing, with the session and scratch directories in it
```

The status comes from the lock the running process holds on the journal. Everything else is ambiguous: a last message an hour old reads the same whether the session ended then or has worked ever since, modification times inside a sandbox may all report when the tree was mapped, and a running session that is thinking has not written recently. Read `touched` in `meta.json` only where `oh --ctl` cannot run.

`oh --ctl` resolves the state directory through `OH_STATE_DIR`, which oh sets inside its sandbox. It needs the sessions path granted; ask the user where it is not.

Describe a running session as running, and its scratch directory as work in hand. Treat the end of a transcript as where the record stops; nothing marks a clean close. Check liveness before drawing any conclusion from a scratch directory, including whether its work has landed.

## Reading Sessions

### 1. Determine Scope

Take both from the invocation rather than asking:

- `N`, how many sessions: 5, or the number the user named.
- The query, where the user gave one, which is the focus of every summary. With none, summarise generally.

### 2. Find Sessions

`oh --ctl sessions --json` gives the newest first, with the status, title, workspace, and directories of each. Take the top `N`, dropping your own session, which is in the listing and running.

Where a session has no `chat.md`, read `session.jsonl` for that one.

### 3. Size Sessions

`wc -l` each. Read a transcript under a few hundred lines whole, and anything larger by range.

### 4. Read Sessions

Work newest first, reading only what answers the question:

- `tail -n 200` for what the session is doing now.
- `head -n 60` where the tail leaves the subject unclear, for what it set out to do and in which project.
- With a query, `grep -n -i` for it and read around each hit with `sed -n '<start>,<end>p'`.

Read the next session before deepening the last: breadth across `N` sessions beats depth in one. Note a session unrelated to the query and move on.

### 5. Report Findings

Digest newest first: a heading per session naming it, its status, and its subject, then what was done or decided and any loose ends. With a query, lead with the cross-session answer, then the per-session detail.

Where catchup precedes another task, carry the context straight into it.

## Drawing oh

`oh --ctl render <file>` draws oh as a settled screen, for documentation. The drawing is styled rows with no cursor motion, so any renderer that appends can show it, if it handles a scene's sized text and pictures (see below). The file decides what is drawn:

| File     | Drawn as                                                                       |
|----------|--------------------------------------------------------------------------------|
| `.jsonl` | a journal, stored or written by hand, as a resumed session draws it            |
| `.toml`  | a scene: oh runs in a terminal of its own, and the scene's keys are typed in   |
| other    | a stream of terminal output, raw or with `\e` escapes, played until it settles |

`--width` sets the columns, 100 by default. A stream needs it, since only the width it was drawn at settles it correctly. `--height` sets a scene's rows, 24 by default. `--pass` takes one pass of a stream that holds several `=== label ===` passes, as oh's golden captures do.

A rendered journal marks each run of rows with the event that drew it, as `ESC ] 7700 ; region=<name> BEL`, closed by `ESC ] 7700 ; BEL`. Names are `banner`, `user`, `answer`, `reasoning`, `tool:<name>`, `failure`, `interruption`, `retry`, or the event's kind. Terminals ignore the marks. Pictures are left out.

A scene resumes a session (`tame-impala` unless it names one) in a directory of its own, against the simulator, so the drawing is the same every time. The scene's oh runs no commands, so it needs no sandbox, and it draws a confined session even on a machine that cannot sandbox:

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

A scene shows oh at its best, so its terminal answers as kitty does, and oh draws every feature it has:

- The banner takes its two-row form. The drawing writes the emoji as `ESC ] 66 ; s=2:w=2 ; <emoji> ESC \` on its top row, and leaves its cells out of the row below, since a terminal moves text past them.
- oh draws its pictures, such as the usage gauges. The drawing writes each run of a picture's cells as one PNG, `ESC _ G a=T,f=100,q=2,c=<cells>,r=1 ; <base64> ESC \`, in place of the placeholder cells.

Without `[[usage]]`, the bar's usage segment reads "usage n/a", since the simulator has no subscription to report.

The named keys are `<enter>`, `<alt+enter>`, `<tab>`, `<shift+tab>`, `<escape>`, `<backspace>`, `<delete>`, `<ctrl+delete>`, the arrows, `<ctrl+left>`, `<ctrl+right>`, `<home>`, `<end>`, `<ctrl+.>`, `<ctrl+,>`, `<ctrl+shift+s>`, and `<ctrl+>` with any letter.
