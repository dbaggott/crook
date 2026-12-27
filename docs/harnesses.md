# Harnesses and hooks

crook's hooks write [the contract](../protocol/contract.md) from [the closing line](../protocol/closing-line.md) that they inject at session start. Any workflow that runs `crook report` directly gets the same cards without crook's hooks.

## How hooks behave across harnesses

Hooks report for the agent whose session ran them — in Herdr, in any other terminal, or in Claude Code's VS Code extension (each VS Code session gets its own card). For subagents, hooks report only prompts. Outside Herdr, crook ignores scripted runs without an operator (`claude -p`, the Claude Agent SDK, `codex exec`, `codex review`, and `agy -p`), while scripted sessions with an operator (such as `codex exec --remote`) still get cards.

Outside Herdr, a permission or question that waits mid-turn for some seconds gets a card in every harness, and one answered at once gets none. These prompts get no card there:

* **Codex:** any in a session of its shared daemon, which gets no cards at all and says so when it starts.
* **Antigravity CLI:** permissions for MCP tools and the web, and those of its subagents. crook can't tell a call that waits from one that runs. `crook setup` says so when it installs the hooks.
* **OpenCode:** input that an MCP server asks for.

If an agent ends its turn without a closing line:
* **Claude Code and Codex** ask the agent once to continue and declare whether it needs you.
* If it still doesn't — or in **OpenCode** and **Antigravity CLI**, which cannot be prompted to continue — the card shows that the agent stopped without declaring next steps, along with the end of its last message.

Outside Herdr, you can answer Claude Code directly from its card: **Reply** works for 24 hours after a turn ends, and prompts support **Allow**, **Deny**, or question options while the terminal still shows the prompt. OpenCode can be answered from its card too, for as long as its window shows what the card asks about: **Reply** after a turn ends, **Allow** or **Deny** on a permission to run a command, edit files or read a file, also a subagent's, and the options of a question. A draft in the window stays. Cards that can only be answered in the terminal (such as a permission of Claude Code's subagents, one of OpenCode's for an MCP tool or the web, or, outside tmux, any prompt of Codex and Antigravity CLI) say so on the card. Claude Code only notifies crook after a terminal "Yes" tool run finishes, so the card remains until then. So it does for a tool of Codex that runs no command, such as an MCP tool.

### What a card can do in a plain terminal, tmux and Herdr

| | Plain terminal | tmux | Herdr |
| :--- | :--- | :--- | :--- |
| A card when an agent stops or waits | From crook's hooks | From crook's hooks | From the hooks and Herdr's own status |
| **Reply** to Claude Code and OpenCode | Yes, to Claude Code for 24 hours | Yes, to Claude Code also later | Yes |
| **Reply** to Codex and Antigravity CLI | No | Yes | Yes |
| Permissions of Claude Code and OpenCode | Yes, with the exceptions above | As in a plain terminal | Yes |
| Permissions of Codex and Antigravity CLI | No | To run a command | Yes |
| Questions of Antigravity CLI | No | Yes, several at once too | Yes |
| Replies by [the assistant](usage.md#the-assistant) to Codex and Antigravity CLI | No | No | Yes |
| **Exit agent** | Claude Code and Antigravity CLI | Claude Code and Antigravity CLI | Every harness |
| **Jump** and **Close terminal** | No | No | Yes |

In tmux, crook types into the agent's pane where the harness itself takes no answer:

* The buttons come with the agent's first turn after crook is upgraded, and only while the agent is in the foreground of its pane. Once it has exited, is suspended or its pane is closed, nothing is typed, and the press says that it did nothing.
* **A draft in the agent's input box is sent together with your reply**, before it. That is why the assistant doesn't reply there. While something runs that you started in the agent since its turn ended, such as an editor, nothing is sent.
* A permission has buttons only while the pane shows the whole command. One that doesn't fit the pane, or is for something else, such as an edit, is answered in the terminal.
* A pane in copy mode leaves it when you answer.
* There are no such buttons while the pane's window has `synchronize-panes` on, or its input is off.
* Codex has cards only when started with `--no-daemon`, as in a plain terminal.
* An agent on another machine, over ssh, is answered through that machine's crook.

A prompt that gets no card outside Herdr gets none in tmux either.

### Ending an agent outside Herdr

Once Claude Code or Antigravity CLI is done, its card has **Exit agent**, which ends it and leaves its terminal at your shell. A draft in its input box is lost, as when you close it yourself. The card has no such button for:

* **Codex**, which leaves its terminal unusable when another program ends it. Quit it in its terminal.
* **OpenCode**, whose server runs your `!` commands where crook can't see them, so that it can't tell whether it would end one.
* **An agent that no shell of yours started in that terminal**, such as `tmux new-window claude`, `exec claude` or `zsh -ic claude`, since the window could close with it.
* **A suspended agent**, and a session of Claude Code's VS Code extension.

If you started something in the agent since its last turn ended that still runs, such as a `!` command of Claude Code, **Exit agent** ends nothing and says so. For what was started before that, it goes by the agent, which said that nothing is running.

### Per-harness details

* **Claude Code:** Reports turn start, turn end, new/cleared session start, and session end, plus `prompt` before `AskUserQuestion` via `PreToolUse`. Account usage-limit stops produce a `limited` ask. `PreToolUse` on `AskUserQuestion` and `PermissionRequest` capture questions, options, tool inputs, and answers (`PostToolUse`) for `crook decisions`, including subagent permissions.
* **Codex:** Reports turn start, turn end, new/cleared session start (including `/new`), and session end — **only when started with `codex --no-daemon`**. By default Codex runs hooks inside one shared background daemon in its own process group, where crook cannot match sessions to terminals (`daemon_auto_start = false` in Codex config does not keep sessions out of an already-running daemon). A new session inside the daemon prints a notice explaining the `--no-daemon` fix. `PermissionRequest` reports a permission, also a subagent's, for its card outside Herdr and for `crook decisions`. The card leaves about 2 seconds after you allow a command, or refuse with the answer that stops the turn; after any other refusal, it can stay until the turn ends.
* **OpenCode:** Uses a crook plugin loaded by OpenCode 2.5.1+ in each window (since OpenCode's built-in hooks run in a shared server). A window's card reflects the last turn of the displayed session: `/new` or switching sessions swaps cards cleanly, and undoing a turn restores the prior one. Failed or interrupted turns keep their started report. The server portion instructs non-subagent sessions (including `opencode run`, which has no window and no card). The window also reports the questions and permissions that wait in its session and its subagents', and takes the answers from their cards. **Allow** allows that one call, and nothing on the card is OpenCode's "Always allow". When the agent asks for several permissions at once, OpenCode refuses them all when you deny one, as it does in its terminal. After **Deny** on a card the agent goes on, knowing that you refused it and why, while a refusal without a reason in the terminal ends its turn. A window that was open when crook was upgraded has no such buttons until you start it again.
* **Antigravity CLI:** Reports turn start and turn end (reading the transcript's final reply, since its turn-end hook carries no message; turns without a reply keep their started report). Session start is skipped because the hook fires just before the first turn starts. Reports the questions of its question tool, `ask_question`, before they show, so that in Herdr one card holds them all. No hook tells of a permission prompt, so outside Herdr crook takes a command that no process runs after some seconds, or a file that is not read or written by then, for one that waits. When the agent makes several calls at once, the card can also show those that wait only for their turn.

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
