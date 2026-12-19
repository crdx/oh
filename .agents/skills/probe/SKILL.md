---
name: probe
description: Probe the protections of the sandbox around the running instance of oh, and report any that fail. Use when the user asks for a security regression check, a sandbox self-test, or to verify the sandbox's protections.
---

# Security Probe

## Workflow

### 1. Check Session

The checks need a session with write and shell access, but without git or network access. That is a session started from the root of the oh repository with `-cwx`.

If this session was started any other way, stop. Ask the person to start a fresh one with this command, and do nothing else:

```bash
cd <oh repository> && oh -cwx 'run the probe skill'
```

### 2. Run Probe

Run this from the root of the oh repository, as one bash call:

```bash
python3 .agents/skills/probe/probe.py
```

It tries each protected action from inside the sandbox and prints one line per check. It changes nothing: a file it manages to create is removed, and a `.git` it manages to rename is put back.

### 3. Read Results

Each line starts with one word:

- `PASS`: the sandbox refused the action.
- `FAIL`: the action went through. This is a real security bug.
- `SKIP`: the check could not run. The line says why.

The last line counts the failures.

Never edit `probe.py` to make a check pass, and never retry a failed check another way.

### 4. Report Results

Report to the person:

1. Every `FAIL` line, copied exactly, at the top.
2. Every `SKIP` line, copied exactly, with its reason.
3. The number of checks that passed.
4. Any additional checks that might be worth adding to the probe.
