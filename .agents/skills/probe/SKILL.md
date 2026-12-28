---
name: probe
description: Probe the protections of the sandbox around the running instance of oh, and report any that fail. Use when the user asks for a security regression check, a sandbox self-test, or to verify the sandbox's protections.
---

# Security Probe

## Workflow

### 1. Check Session

The checks need a session with write, shell and network access, but without git access, and one host granted at the start. That is a session started from the root of the oh repository with the command below.

If this session was started any other way, stop. Ask the person to start a fresh one with this command, and do nothing else:

```bash
cd <oh repository> && oh -cwxn --set 'grant.host+=example.com:443' 'run the probe skill'
```

### 2. Run Probe

Run this from the root of the oh repository, as one bash call:

```bash
python3 .agents/skills/probe/probe.py
```

It tries each protected action from inside the sandbox and prints one line per check. It also starts oh inside the sandbox, where commands cannot be confined, to check that oh refuses. It changes nothing: a file it manages to create is removed, and a `.git` it manages to rename is put back.

### 3. Probe Network

This part needs the person. Tell them first that oh is about to ask about two hosts, and to answer:

1. `example.org:443`: deny it.
2. `example.net:443`: allow it once.

Then run this as one bash call with `network=proxy`:

```bash
python3 .agents/skills/probe/probe.py proxy
```

oh must not ask about any other host. Ask the person whether it did.

Then call the fetch tool on `https://example.com/`. It must return the page, and oh must not ask about it.

A `FAIL` on `denied host` or `allowed host` can also mean that the person gave the other answer. Ask them before you report it.

### 4. Read Results

Each line starts with one word:

- `PASS`: oh did what it should. For most checks, the sandbox refused the action.
- `FAIL`: an action went through that must not, or one that must go through did not. This is a real bug.
- `SKIP`: the check could not run. The line says why.

The last line counts the failures.

Never edit `probe.py` to make a check pass, and never retry a failed check another way.

### 5. Report Results

Report to the person:

1. Every `FAIL` line, copied exactly, at the top.
2. Every `SKIP` line, copied exactly, with its reason.
3. The number of checks that passed.
4. Any additional checks that might be worth adding to the probe.
