# Using crook

How cards, async decisions, decision history, pull request merges, and the CLI work. For the underlying decision table, press model, and merge rules, see [`ARCHITECTURE.md`](../ARCHITECTURE.md).

## Async decisions (`crook ask`)

When an agent needs a decision from you without ending its turn, it runs:

```bash
crook ask <question> --about <work> [--option <answer>]... [--recommend <answer>] [--go-ahead] [--expires <duration>]
crook wait <id> [--timeout <duration>]
crook withdraw <id>
```

* `crook ask` prints a decision id at once and creates a card beside the agent's regular one. The card shows what the agent recommends and whether it is waiting or going ahead with that recommendation (`--go-ahead`).
* **Reply** answers the decision; **Dismiss** withdraws it without an answer. Unless `--expires` was given, the card stays open even after the agent exits.
* `crook wait` blocks until the decision is settled and prints JSON with `state` (`answered`, `withdrawn`, or `expired`), `answer`, and `settledBy`, which is `assistant` for one that [the assistant](#the-assistant) answered, with its reason as `why`. With `--timeout`, it returns earlier, prints the `open` decision, and exits `3`. Any agent can wait on an id for 30 days after it settles.

crook tells your harnesses' agents about `crook ask` at session start.

## The assistant

Have your agents go on without you: turn the assistant on, and say what it may answer. In the [web app](web-app.md) and the [Android app](android-app.md), the **Assistant** tab sets it for all your machines at once, and shows what it did on each. So does a terminal on any of them, once each is introduced to each of the others with [`crook peer`](android-app.md#peering):

```bash
crook assistant on "use your judgment on naming and tests; no product choices" --merge owner/repo
crook assistant        # what you set, and what it did last on this machine
crook assistant off
```

`on` without words, `--merge` or `--wait` keeps those you gave before, and `--merge none` takes every repo back.

* **What it does:** it reads each card, also those already waiting, and answers what your words clearly cover, also while you are at your desk. It merges a pull request only in a repo you named, only when the agent plainly asks for that merge and nothing else, and only while GitHub calls it clean and it goes into the default branch. When something is unclear, it asks the agent once.
* **What you see:** a card that it may act on waits for it, up to 60 seconds. You see it, and your phone notifies you, as soon as the assistant leaves it to you, or once that time is up, and never when it was answered or merged by then. A card still unanswered then may be answered or merged later, as when its checks pass, and leaves your list. The **Assistant** tab and `crook assistant on --wait 2m` change the time, up to 10 minutes; `--wait 0` shows every card at once.
* **Suggested replies:** on a question it leaves to you that came without choices, it may add up to three replies under **Your assistant suggests**. Picking one fills the answer box, where you can edit it, and nothing is sent until you press **Send**. The agent gets it as your answer, and `crook decisions` says that it was suggested. A card shown before the assistant is done with it, as with `--wait 0`, has none.
* **What waits for you:** everything else, on its card at once. That includes question prompts and permissions in an agent's terminal, and anything you are asked to check or review.
* **Turning it off** takes effect at once: also what it was about to do does not happen.
* **A machine that was asleep, or whose server was stopped,** does nothing for you until all your other machines have told it what you changed meanwhile. Until then, its cards wait for you, and the tab says so; `crook assistant on` there has it go on without them. For this, each machine has to be introduced to each of the others with `crook peer`, and each needs a crook that shares the setting; remove one that is gone for good with `crook peer remove`. One that was awake but offline asks them before each answer or merge, but goes on if they can't be reached.
* **To change something it did**, tell the agent, on its next card or in its terminal. A merge has to be reverted. `crook decisions` keeps all of it.
* **What it needs:** crook's server (`crook setup --phone`), and [Claude Code](https://code.claude.com), signed in. Each card, with what the agent said before it, goes to Claude under your login and counts as your usage. To use a program of your own instead ([`protocol/assistant.md`](../protocol/assistant.md)), set `"assistant": "<program>"` in `~/.config/crook/config.json` and run `crook setup`.

The agents are told each time that the answer is the assistant's and not yours. The limits on the merges it makes are checked by code. Whether your words cover a question is the assistant's judgment, which can be wrong, and an answer can lead an agent to do something you would not have wanted, so keep your words narrow where that matters.

## Looking back (`crook decisions`) and reactions

To review what agents asked you on this machine and what came of it:

```bash
crook decisions [<words>...] [--last <n>] [--reacted] [--json]
crook decisions <id>
```

* The first form lists the last 20 decisions (newest first), or those matching every word given: what was asked, for which work, what came of it, and how long it waited.
* The second shows one decision in full, including options, recommendation, and what the agent said when asking.

It records turn-end questions, checks, and merges, question prompts, `crook ask` decisions, and, in [some harnesses](harnesses.md#per-harness-details), permissions. Where crook cannot tell something, it says so: it records the next message you typed, not whether it answered that decision, and no harness reports how a permission was answered in its terminal. Any other prompt appears only when answered from a card.

History is local to each machine (`ssh <machine> crook decisions` checks another) and is stored in `~/.local/state/crook/decisions.jsonl`, readable only by you and safe to delete. A permission's command or tool input prefix is stored as-is, including any secrets in it.

To flag a noisy or awkward card without telling the agent, press **React** (the face icon in the card corner in Herdr, or in the **⋮** menu in the Android app) and pick any of `"Didn't need me"`, `"Needed more context"`, or `"Card format could be improved"`. The card stays open. `crook decisions --reacted` lists reacted decisions and counts each reaction.

## How cards work

### Replies and prompts

* **Multiple asks:** Answering several asks on one card sends the agent a single message quoting the full text of each answered ask above your answer.
* **Context:** A card shows only what the agent asks. **Context** (the speech bubble in the card's corner in Herdr and the Android app) opens what it said before that, above the question, with its headings, lists, bold, code and tables formatted. In the web and Android apps, a table too wide for a phone shows each row as a short list under its columns' names. The button is dim, and its bubble empty, when there is nothing to read, and then says which it is: the agent said nothing more, or crook can't tell. In Claude Code you see everything the agent wrote since you last sent it a message or answered its questions, also before a question prompt or a permission. Other harnesses give crook only a turn's last message, so there it never says that nothing is missing. `crook ask` cards and the prompts of subagents always say that crook can't tell. If the agent asks the same again after its background work, you see what it said as it first asked, then the latest.
* **Code and links in the text and the context:** Pressing what the agent put in backticks copies it, in Herdr by the ⧉ after it, and a code block has a copy button. Pressing a web link opens it in your browser.
* **Selecting text:** What an agent wrote can be selected to copy, but for the choices of a question, which a press picks. In Herdr a selection stays within one text or code block, and includes the ⧉ of code it runs over.
* **Typing an answer:** **Enter** starts a new line. In Herdr, **Cmd+Enter** (**Ctrl+Enter** on Linux) goes to the next question without an answer, or sends the card when there is none; while a merge is ticked it sends nothing, and you press the button. **Tab** goes from box to box and on to **Send**, which **Enter** or **Space** then presses.
* **Choices:** A question with a `?` and a list beneath it renders those options on the card alongside a free-text box, unless the text right above the list ends in `:`.
* **Multi-question prompts (Claude Code and Antigravity CLI):** A card for a prompt with several questions (or a single multi-select question) shows all questions, option descriptions, and custom text boxes; one **Send** fills in the whole prompt in the agent's terminal from whichever question is active. If someone moved the prompt at the terminal, Send stops, reports which questions it filled, and does not submit. In Claude Code, multi-select prompt filling needs 2.1.355 or a version drawing prompts the same way; older versions show the prompt text for you to answer in the terminal.
* **Single pickers:** Pressing a picker option a second time before the agent redraws its screen types that option's number into the agent's input.

### Pull request facts and merges

A card whose subject is a GitHub pull request shows its title, state, base branch, review decision, checks, mergeable state, diff size, and closed issues (read with your `gh` login). Clicking its reference opens it in your browser.

A `merge` ask displays a `gh pr merge` command composed from GitHub's live state (or why it cannot merge), regardless of what command the agent wrote:

* **Commit and method:** Pinned to the commit the agent named with `--match-head-commit` (or the PR's head when listed). Uses the method the agent named (e.g. `--rebase` or "rebase and merge"), or else your default on GitHub for that repository (last used there, or repo default, or first allowed of squash/merge/rebase). If the agent named a method disallowed by repo settings or branch rules, the card shows `method-not-allowed`.
* **Pressing Merge:** Re-reads GitHub and merges that pinned commit under your `gh` login only if it is still the PR's head and mergeable now. Once accepted, crook tells the agent in its terminal so the card clears and the agent continues. A status line reports whether GitHub merged it or accepted it (e.g. auto-merge or merge queue, whose later landing crook does not follow). If the agent could not be told, the card returns; press **Merge** again (or **Reply** if in a merge queue) to notify the agent. Deleting merged branches is left to the repository's "Automatically delete head branches" setting.
* **Multiple merges on one card:** When a card asks for a merge alongside another ask or another merge, each merge becomes a tick (checked by default until unchecked or answered otherwise). **Send** shows how many merges it will make, runs them in card order, and tells the agent once what happened to each along with your other answers. It stops at the first merge GitHub refuses (though not at one queued or waiting on checks — make ordered merges separately). If the first merge cannot proceed, nothing is sent and the card stays.

### Ending and limit asks

* **`done`:** Indicates the agent has done or answered what you asked, and nothing it started is still running. Reply if there is more, or close the session.
* **`limited`:** Indicates the agent stopped at its account usage limit (showing the reset time when the harness provides it).
* **Exit agent / Close terminal:** Shown on cards with a `done` ask or fallback cards for stopped agents without the contract (when stopped/idle). **Exit agent** stops the agent and leaves its terminal at your shell (unavailable if the agent is the terminal's own program; outside Herdr, [some agents have limits](harnesses.md#ending-an-agent-outside-herdr)). **Close terminal** is there only in Herdr. It requires holding the button briefly and ends the agent and removes its terminal.

## CLI commands

### Setup and diagnostics

* `crook setup [--hooks|--no-hooks] [--phone|--no-phone] [--layout <name>] [--dev <dir>]` — Installs or updates the Herdr mod, agent hooks, and phone server, remembers `--hooks`/`--phone` choices, and prints `crook status`.
* `crook status` — Reports crook's version, Herdr status, installed hooks, phone server status, and any `PATH` or state-folder mismatches. Makes no changes; exits `1` when something needs attention.
* `crook self-upgrade` — Upgrades a Homebrew or curl-installed release binary and runs the new build's `crook setup`. Refuses `dev` builds, non-writable install paths, or copies not first on the login shell's `PATH`.
* `crook version` — Prints the build version (`dev` for source/`go install` builds).

### State directory

crook keeps its state in `~/.local/state/crook` (or `$XDG_STATE_HOME/crook`). Hooks use the `XDG_STATE_HOME` of the terminal that launched the agent, `crook serve` uses the environment where `crook setup` ran, and Herdr's mod uses Herdr's environment. `crook setup` and `crook status` warn if those differ.

### Surfaces and scripts

```bash
crook ls [--json]
crook act <item-id> <action-id> [--ask <key>] [--text <text>] [--answer <key>=<text>]... [--choose <key>=<option>]... [--tick <key>=<action-id>]... [--tell-later]
crook tell <item-id> <text>
crook react <request>
crook serve
```

* `ls` prints current cards (`--json` matches [`protocol/item-list.schema.json`](../protocol/item-list.schema.json)).
* `act` invokes a card or ask button from `ls --json` and prints [`protocol/act-result.schema.json`](../protocol/act-result.schema.json) (`"result":"stale"` if the card, ask, or button changed). `--tell-later` returns after a merge without notifying the agent, returning `untold` for `crook tell`.
* `serve` runs the Tailscale HTTPS backend directly (normally managed as a service by `crook setup --phone`).
