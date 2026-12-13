# 0002: Agent commands

Date: 13 December 2026. Status: partially accepted (claude confirmed; codex not yet checked on this machine).

## Context

H0 in the plan asks us to confirm how the agent CLIs take a prompt non-interactively and how to stop them using tools, before relying on them for tagging and linking.

## Claude Code

Checked with `claude --version` → `2.1.231 (Claude Code)`, installed at `/opt/homebrew/bin/claude`.

Relevant flags from `claude --help`:

- `-p, --print`: "Print response and exit (useful for pipes)." Explicitly non-interactive: "the workspace trust dialog is skipped when Claude is run in non-interactive mode (via -p, or when stdout is not a TTY)." Reads the prompt from stdin, prints the reply to stdout, exits. No TTY required.
- `--tools <tools...>`: "Use \"\" to disable all tools, \"default\" to use all tools, or specify tool names." We pass `--tools ""` so the agent cannot read or write files or run commands — tagging and linking only need text in, JSON out.

Verified manually:

```sh
$ echo "Say exactly: hello world. Do not use any tools." | claude -p --tools ""
hello world.
```

**Decision.** `agent.Presets["claude"]` is `{"claude", "-p", "--tools", ""}`.

## Codex

Not installed on the machine this check was run on (`codex` not found on `$PATH`). The preset in code (`{"codex", "exec", "-"}`) is carried over from the original design but **is not yet verified** against a real `codex exec --help`. Do not treat the codex preset as hardened until someone with Codex installed confirms:

- that `codex exec -` reads the prompt from stdin and prints a plain-text reply with no TTY;
- the flag (if any) that disables tool/file/shell access for a single `exec` call.

## Consequences

- Only the `claude` preset is confirmed safe to use as-is. Anyone using `--agent codex` is relying on an unverified command until this is revisited.
- `agent.Run` still enforces its own timeout and output cap regardless of which preset is used, as defense in depth.
