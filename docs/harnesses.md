# Harnesses and hooks

crook's hooks write [the contract](../protocol/contract.md) from [the closing line](../protocol/closing-line.md) that they inject at session start. Any workflow that runs `crook report` directly gets the same cards without crook's hooks.

## How hooks behave across harnesses

Hooks report for the agent whose session ran them — in Herdr, in any other terminal, or in Claude Code's VS Code extension (each VS Code session gets its own card). For subagents, hooks only record permissions for `crook decisions`. Outside Herdr, crook ignores scripted runs without an operator (`claude -p`, the Claude Agent SDK, `codex exec`, `codex review`, and `agy -p`), while scripted sessions with an operator (such as `codex exec --remote`) still get cards.

Outside Herdr, prompts waiting mid-turn currently create a card only in Claude Code ([crook#172](https://github.com/dbaggott/crook/issues/172)).

If an agent ends its turn without a closing line:
* **Claude Code and Codex** ask the agent once to continue and declare whether it needs you.
* If it still doesn't — or in **OpenCode** and **Antigravity CLI**, which cannot be prompted to continue — the card shows that the agent stopped without declaring next steps, along with the end of its last message.

Outside Herdr, you can answer Claude Code directly from its card: **Reply** works for 24 hours after a turn ends, and prompts support **Allow**, **Deny**, or question options while the terminal still shows the prompt. Cards that can only be answered in the terminal (such as subagent permissions or Codex prompts) say so on the card. Claude Code only notifies crook after a terminal "Yes" tool run finishes, so the card remains until then.

### Per-harness details

* **Claude Code:** Reports turn start, turn end, new/cleared session start, and session end, plus `prompt` before `AskUserQuestion` via `PreToolUse`. Account usage-limit stops produce a `limited` ask. `PreToolUse` on `AskUserQuestion` and `PermissionRequest` capture questions, options, tool inputs, and answers (`PostToolUse`) for `crook decisions`, including subagent permissions.
* **Codex:** Reports turn start, turn end, new/cleared session start (including `/new`), and session end — **only when started with `codex --no-daemon`**. By default Codex runs hooks inside one shared background daemon in its own process group, where crook cannot match sessions to terminals (`daemon_auto_start = false` in Codex config does not keep sessions out of an already-running daemon). A new session inside the daemon prints a notice explaining the `--no-daemon` fix. Prompt and permission hooks are not yet hooked ([crook#172](https://github.com/dbaggott/crook/issues/172)).
* **OpenCode:** Uses a crook plugin loaded by OpenCode 2.5.1+ in each window (since OpenCode's built-in hooks run in a shared server). A window's card reflects the last turn of the displayed session: `/new` or switching sessions swaps cards cleanly, and undoing a turn restores the prior one. Failed or interrupted turns keep their started report. The server portion instructs non-subagent sessions (including `opencode run`, which has no window and no card). Mid-turn pickers and permission prompts are not yet hooked ([crook#172](https://github.com/dbaggott/crook/issues/172)).
* **Antigravity CLI:** Reports turn start and turn end (reading the transcript's final reply, since its turn-end hook carries no message; turns without a reply keep their started report). Session start is skipped because the hook fires just before the first turn starts. Reports the questions of its question tool, `ask_question`, before they show, so that in Herdr one card holds them all. Antigravity CLI runs no hook for a permission prompt, and outside Herdr neither prompt makes a card yet ([crook#172](https://github.com/dbaggott/crook/issues/172)).

## Hook installation and configuration

`crook setup` asks once whether to install crook's hooks for each harness found (`claude`, `codex`, `agy`, or `opencode` on the login shell's `PATH`, or previously run on the machine). Your choice is saved under `hooks` in `~/.config/crook/config.json` so later `crook setup` runs keep hooks updated automatically.

```bash
crook setup --hooks      # install hooks regardless of prior choice
crook setup --no-hooks   # remove crook's hook entries
```

Setup edits only the entries that run `crook hook` in each harness's user-level config:

| Harness | Location |
| :--- | :--- |
| Claude Code | `~/.claude/settings.json` (or `$CLAUDE_CONFIG_DIR`) |
| Codex | `~/.codex/hooks.json` (or `$CODEX_HOME`) |
| Antigravity CLI | `~/.gemini/config/hooks.json` |
| OpenCode | `~/.config/opencode/plugins/crook` (or `$OPENCODE_CONFIG_DIR/plugins`) |

In Codex, new or updated hooks only run once you trust them (when prompted in your next session, or via `/hooks`). Because each agent should have only one contract writer, omit crook's hooks where a custom workflow writes the contract itself.

## Disabling or scoping crook

* **For one agent:** Start it with `CROOK_OFF=1` (e.g. `CROOK_OFF=1 claude`, or `CROOK_OFF=1 codex --no-daemon` for Codex). The agent gets no closing-line instruction and no card, even inside Herdr.
* **Only for agents in Herdr:** Set `"agents": "integrations"` in `~/.config/crook/config.json` (`"closingLine": "herdr"` is an accepted alias). In OpenCode, whether sessions receive closing-line instructions depends on the environment that started OpenCode's shared server, while card visibility still follows each window.
