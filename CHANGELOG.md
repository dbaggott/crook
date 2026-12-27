# Changelog

<!-- releases below -->

## 7.31.1 — 2026-12-27

- **The web app in Chrome on a Mac closes the notifications you have seen**, and its badge counts a new one. Chrome lost track of each one as it was shown.

## 7.31.0 — 2026-12-27

- An agent that runs in tmux can now be answered from its card outside Herdr. Codex, started with `--no-daemon`, and Antigravity CLI take a reply and the options of a permission to run a command, and Antigravity CLI also the answers to its questions. A draft in the agent's input box is sent together with the reply. Nothing is typed once the agent has exited or is suspended. The buttons come with the agent's first turn after the upgrade.

## 7.30.0 — 2026-12-27

- The card of an agent that is done now offers Exit agent outside Herdr too, for Claude Code and Antigravity CLI. It ends the agent and leaves its terminal open at the shell you started it from. Codex has no such button there, since it leaves its terminal unusable when another program ends it, nor has OpenCode, since crook can't tell whether a command of yours still runs in it. Neither does an agent that no shell started. Nothing is ended while something still runs that you started in the agent since its last turn ended, such as a `!` command of Claude Code.

## 7.29.0 — 2026-12-27

- While your assistant is on, a question it leaves to you that came without
  choices can show replies it suggests, in the Herdr mod, the web app and the
  Android app. Pick one to fill the answer box, edit it if you like, and send it.

## 7.28.0 — 2026-12-27

- The web app can pop out of the browser to a small window that stays above the others, in Chrome, Edge and Firefox 151 or later on a computer: press the icon at the top right of the Inbox, or **Pop out** in Settings.

## 7.27.2 — 2026-12-27

- A question's choices are on its card to pick from also when the agent writes another sentence between the question and its list. A list beneath a line that ends in `:` stays part of the text.

## 7.27.1 — 2026-12-27

- In Herdr, **Send** shows a clear ring around it when **Tab** reaches it. The outline it had was too faint to see.

## 7.27.0 — 2026-12-27

- With the assistant on, a card that it may act on waits for it before you see it. What it answers or merges in time never shows or notifies, and what it leaves to you appears once, right then. A card waits 60 seconds at most, also when the assistant or crook's server is slow or down. Change that in the **Assistant** tab, or with `crook assistant on --wait 2m`, up to 10 minutes; `--wait 0` shows every card at once, as before. Upgrade crook on all your machines for the time you set to hold on each.

## 7.26.0 — 2026-12-27

- Your machines share the assistant's setting: whether it is on, your instructions, and the repos it may merge in. Whichever you set last holds on all that `crook peer` introduced, also when you set it in a terminal. A machine that was asleep does nothing for you until all the others have told it what you changed. Upgrade crook on all of them: one with an older crook can't tell the others.

## 7.25.0 — 2026-12-27

- The Android app has the **Assistant** tab too: turn the assistant on or off for all your machines from your phone, say what it may answer and where it may merge, and see what it did, and why.

- In the web app's **Assistant** tab, a machine that was on and now gives no answer no longer keeps the switch on, so the others can be turned on again; an edit you take back no longer hides what is set elsewhere; and empty instructions are refused by every machine.

## 7.24.0 — 2026-12-27

- The assistant that answers your agents is now a setting, on or off, in place of `crook away`: turn it on for all your machines from the web app's new **Assistant** tab, or on one with `crook assistant on "<what it may answer>"`. The tab also shows what it did, and why. It runs in crook's server, and stays on until you turn it off.

## 7.23.1 — 2026-12-27

- **Wide tables in a card's context can be read in the web app and the Android app.** A table too wide for a phone shows each of its rows, on a computer too, as a short list under the columns' names, wrapped to the card, instead of running off its side.

## 7.23.0 — 2026-12-27

- `crook away "<what is fine without you>"` answers your agents while you are away, until you press Ctrl-C. An assistant reads each card and answers what your words cover, and merges pull requests in the repos you name with `--merge`. Everything else waits for you as before, agents are told that the answer is not your own, and you get a list of what was done and why. It uses Claude Code, or a program of yours with `--assistant`.

## 7.22.3 — 2026-12-27

- An agent that needs nothing from you no longer says that its session can be closed. Its card says what it did or answered and asks whether there is more to discuss or do, so you can reply, exit the agent or close the terminal.

## 7.22.2 — 2026-12-26

- A card gets its Merge button however the agent words the request, as long as it links one pull request and says "merge". It can now also appear when the agent asks you to hold a merge, so read the card before you press.

## 7.22.1 — 2026-12-26

* **Context** opens at the top of its card, under the icon you pressed, instead of beneath the card's buttons, where it could be out of sight. In a wide window, the web app still shows it beside the question.
* In Herdr, Enter in a card's box starts a new line, as in the Android and web apps, instead of sending the card, and the box grows as you type. Cmd+Enter (Ctrl+Enter on Linux) sends, and Tab reaches the **Send** button.

## 7.22.0 — 2026-12-26

- **The Android app can update itself.** Once one of your machines runs a newer crook, the Settings tab has an Update button, which installs that release from GitHub. This release still has to be installed as before.
- The Android app's Machines tab shows the version of crook on each machine, as the web app's does.
- The Android app says to update when a machine's crook is too new for it, where it said that something other than crook answered.

## 7.21.0 — 2026-12-26

- **Context is formatted, on every surface.** Its headings, lists, code and tables show as such, links open, and code in backticks or in a block copies with a press.
- **The text of cards can be selected in Herdr.** To copy code in a card's text there, press the ⧉ after it.

## 7.20.0 — 2026-12-26

- A press in a card's text now copies what the agent put in backticks and opens
  a web link, in Herdr, the web app and the Android app.
- More ways of asking for a merge get a Merge button: "merge the infrastructure
  PR: `<url>`", and "merge the app PR once CI passes: `<url>`".

## 7.19.0 — 2026-12-26

- OpenCode outside Herdr can now be answered from its card, as Claude Code can:
  reply once a turn has ended, allow or deny a command, an edit or a file
  to read, also for a subagent, and answer its questions. Other permissions,
  such as for an MCP tool, still need its terminal. A card says so when an answer did not reach the
  agent, such as when you had just answered in the terminal. Windows that are
  open now get the buttons once you start them again.

## 7.18.0 — 2026-12-25

- Outside Herdr, a permission or question that waits in Codex, OpenCode or
  Antigravity CLI now has a card, as in Claude Code. Run `crook setup` to update
  the hooks, trust the new ones in Codex, and start your agents again. What crook
  still can't see is in [Harnesses and hooks](docs/harnesses.md).
- `crook decisions` now records the permissions Codex asks for, in Herdr too, with
  each command as it is, including any secrets in it.

- **The web app now looks and works as the Android app does.** It has the same
  Inbox, Machines and Settings tabs, each card's icons are beside its title, options
  are round or square marks instead of buttons, and Send is at the bottom right.
- **In a wide window, the web app shows what the agent said beside its question**,
  without a press on Context, and has its tabs at the left.
- **The web app's Settings say how to install it as an app**, in a window of its
  own that fits beside a terminal or an editor.
- **Cards start in the same order everywhere.** The Android app now has them by
  machine name and then by the agent's place, as Herdr and the web app do, instead of in
  the order you added the machines.
- **Snooze is a moon in Herdr too**, as in the Android app.

## 7.17.0 — 2026-12-25

- **In Herdr, the Crook panel is open in every new space.** Close it in one and
  it stays closed there. The spaces you already have stay as they are.

## 7.16.0 — 2026-12-25

- **Every card has a Context button, and in Claude Code it no longer misses the
  explanation.** It shows everything the agent wrote since you last sent it a
  message or answered its questions, also when a tool call came between the explanation and the question, and
  before a question prompt or a permission. When there is nothing to read, the
  button is dim and says which it is: the agent said nothing more, or crook
  can't tell.
- **The Android app's cards have a ⋮ menu**, which holds the reactions and what
  crook read, to keep room for the title.

## 7.15.5 — 2026-12-25

- The web app no longer loses a request whose machine went to sleep after it
  notified you: the notification stays until the machine answers, and one you
  tapped leaves a note on the page that says so.

## 7.15.4 — 2026-12-25

- Homebrew describes crook as one place to make the decisions your coding agents
  need from you, no longer as an inbox for agents running under Herdr.

## 7.15.3 — 2026-12-25

- In Herdr's inbox, a machine that is asleep or slow to answer no longer holds up
  the cards, banners and badge of the others.

## 7.15.2 — 2026-12-25

- A message with a line that starts with inline code in triple backticks no longer
  loses the card for its question.

## 7.15.1 — 2026-12-25

- crook's icon in the Herdr panel, and in Android's notifications and themed launcher icon, looks like a shepherd's crook rather than a candy cane.

## 7.15.0 — 2026-12-25

- Web app: turn off **Also when it can wait** under **Notifications**, and that device is no longer notified of an agent that finished, has a pull request ready to merge, or is at its usage limit. It starts on. Each machine needs this version of crook for it, and the page names one that is older.

## 7.14.0 — 2026-12-25

- Web app: snooze a card until 9 in the morning, and see under **Snoozed** when each card returns.

## 7.13.0 — 2026-12-25

- **Context on a card.** When an agent's last message says more than what the card asks, **Context** in the card's corner opens the whole message on the card, in Herdr, the web app and the Android app, so you can read why it asks before you answer. It starts with cards of turns that end after this update.

## 7.12.0 — 2026-12-25

- Web app: a machine that is asleep when you open the page shows the cards it last had, with the time they are from and their buttons off until it answers.

## 7.11.0 — 2026-12-25

- Web app: press the machines at the top to see how each is doing, what is likely wrong with one that fails and what to do about it, and how to add or remove one.

## 7.10.2 — 2026-12-25

- Android app: opening the app clears the notifications of the cards it shows,
  and a notification you answered from goes by itself half a minute after the
  answer went through. A press in the app that fails after you left it now
  notifies you.

## 7.10.1 — 2026-12-25

- `crook setup` now says that enabling HTTPS certificates makes your machine names public, what to enter in the Android app, and, when it installs Codex's hooks, to start Codex with `--no-daemon`. The README is much shorter and leaves the details to setup.

## 7.10.0 — 2026-12-25

- crook now works on an iPhone, and in any browser: `crook serve` serves a web app with the cards of a machine and its peers in one queue, and notifications without an app store, an Apple account or Firebase. Open `https://<machine-tailnet-name>:8738`, and on an iPhone add it to the Home Screen. It is experimental on iPhone. A machine now takes requests from the web app of each of its peers. See [The web app](docs/web-app.md).

## 7.9.0 — 2026-12-24

- Questions that an Antigravity CLI agent asks with its question tool are on one
  card, each with its options, and one Answer fills them all in. Questions that
  take several answers can now be answered from the card, which could show an
  earlier question's text for them.

## 7.8.2 — 2026-12-24

- Each Claude Code session in VS Code's extension now has a card of its own.
  Before, all of them shared one, which showed only the last to report.

## 7.8.1 — 2026-12-24

- Android app: the cards no longer jump when a notice comes or goes. What a merge
  said now shows over the bottom of the list for 10 seconds. What was not sent
  goes beneath the cards, and "Needs another look" at the top leads to it.

## 7.8.0 — 2026-12-24

- Android app: the inbox no longer looks empty while a machine has yet to
  answer. A line above the cards always shows each machine and whether it has
  answered, is still connecting, or can't be reached. With no cards, the inbox
  shows the machines in their colors until every one has answered, and only then
  says there are no messages. This replaces the loading screen and its "Show
  cards now". While the app is open, it tries a machine it can't reach again
  every 5 seconds, rather than up to a minute apart.

## 7.7.0 — 2026-12-24

- Herdr's inbox now shows every card, also those of agents outside Herdr, on
  this computer and on each of Herdr's machines, with a banner like any other.
  They have no Jump. Upgrade crook on every machine: from one with an older
  crook, such a card can take a minute to come, and comes only while that
  machine also has an agent in Herdr or a card in the inbox.

## 7.6.0 — 2026-12-24

- A card that asks for several merges, or for a merge and something else, is now
  settled in one go. Each merge has a tick, on at first, and Send, which says how
  many it merges, merges those in the card's order and tells the agent once what
  was merged and what was not, with your other answers. It stops at the first
  that GitHub refuses, but not at one that waits on its checks: when the order
  matters, make those merges separately. A card that asks for
  one merge and nothing else works as before. Update the phone app for the ticks:
  an older one still shows a Merge button for each.

## 7.5.0 — 2026-12-24

- You can react to a card, in Herdr and the Android app: "Didn't need me",
  "Needed more context" and "Card format could be improved", any of them at
  once. Only crook gets it, never the agent, and the card stays as it is.
  `crook decisions --reacted` lists the decisions you reacted to and counts each
  reaction.

## 7.4.0 — 2026-12-23

- An agent that ends its turn without saying whether it needs you is asked once, in Claude Code and Codex, and when it still doesn't say, or can't be asked, its card shows what it last said. An agent that merely finishes and says so alerts no one, as before.
- You can answer Claude Code from its card when it runs in an ordinary terminal: Reply, for a day after a turn ends, and Allow, Deny or a question's answers while a prompt waits. A card you can only answer in the terminal says so.
- The Android app waits as long for a press as the server does. Before, a slow Merge could show an error while it went on.

Run `crook setup` after upgrading, or upgrade with `crook self-upgrade`, to install the hooks this needs. Start sessions again that were open before.

## 7.3.0 — 2026-12-23

- `crook decisions` looks back at what your agents asked of you and what came of it: questions, checks and merges at the end of a turn, question prompts, `crook ask` and Claude Code's permissions, with the work, the recommendation, the answer and how long it waited. You and your agents do nothing extra for it, and it says so where crook can't tell something. It starts empty, on each machine, once you upgrade crook there and run `crook setup`.

## 7.2.0 — 2026-12-23

- An agent can ask you for a decision and keep working: `crook ask` puts it on a card of its own, with what the agent recommends and whether it waits or goes ahead meanwhile, and `crook wait` gives the agent your answer. The card stays until it is settled, also when the agent has ended, and another agent can pick up the answer. Agents are told of this at the start of a session, once crook is upgraded on the machine they run on.

## 7.1.0 — 2026-12-23

- Agents in an ordinary terminal have cards too, and crook works on a machine without Herdr. Their cards are in the phone app and `crook ls`, with Dismiss, Open and Merge. Run `crook setup` on each machine to update the hooks, and trust the changed ones in Codex. Scripted runs, such as `claude -p` and `codex exec`, are left alone, and no longer end on a closing line. Start an agent with `CROOK_OFF=1` to turn crook off for it, Codex with `--no-daemon` too, or set `"agents": "integrations"` in `~/.config/crook/config.json` to have crook only for agents in Herdr. `"closingLine": "herdr"` now does the same.
- A card goes as soon as its Claude Code or Codex session ends.
- `crook setup` and `crook status` say when Herdr's `hc` fails, and when the phone's server or Herdr's inbox reads another state folder than your terminal, with what to do.

## 7.0.0 — 2026-12-23

- crook keeps what it knows of each agent itself, and no longer in labels on the
  agent's Herdr terminal, so cards stay, without the buttons that need Herdr,
  while Herdr can't be read. Upgrade crook on every machine and the app together.
  Your cards, dismissals and snoozes carry over, and nothing alerts again.
  An agent's workflow of your own that wrote the `crook` label now pipes the
  same document, without its `pid` and as version 8, to `crook report <pid>`,
  from any process, in Herdr or not.

## 6.3.0 — 2026-12-23

- A question's choices are on its card to pick from, in the Herdr mod, the Android app and a lone question's notification, when an agent lists them beneath a question that ends in `?`. Pick one and press Send, or type your own answer. crook now tells agents to put the whole question on their closing line, and a list there is no longer lost when a blank line comes before it. Restart your agents to give them the new instruction.

## 6.2.2 — 2026-12-22

- The Herdr inbox's notices no longer move the cards. What was not sent, what a press said, a machine that did not answer and the mod's own warnings are now in a strip at the bottom of the pane, there only while it has something to say, and a notice that goes while the pointer is over the pane leaves its space until the pointer leaves.

## 6.2.1 — 2026-12-22

- When an agent asks you to merge several pull requests in one sentence, its
  card now has each of them, with its own facts, command and Merge. It showed
  only the first.

## 6.2.0 — 2026-12-22

- Close terminal, in the Herdr mod and the Android app, no longer asks you to confirm: hold the button down until it fills up, and the terminal closes. Letting go early or sliding off the button closes nothing. With TalkBack or a keyboard, the app still asks.

## 6.1.1 — 2026-12-22

- In the Herdr mod, Merge says what came of it as soon as GitHub answers, instead of after the agent has been told, which waits while the agent's terminal holds an unfinished draft. A merge that worked no longer shows as `crook took longer than 30 s and was stopped`. If the agent could not be told, the card comes back and says so.

## 6.1.0 — 2026-12-22

- A card that offers Close terminal now also offers Exit agent, which ends the agent and leaves its terminal open at the shell you started it from. An agent that Herdr started directly, with no shell, has only Close terminal.

## 6.0.0 — 2026-12-22

- A Claude Code prompt with a question that takes several answers is one card, also when that is its only question: choose any of the options, write your own beside them, and one Send fills in the whole prompt. Cards for Claude Code's questions also show each option's description beneath it, in the Herdr mod and in the app, and a single question's text no longer breaks its lines where the terminal does. The protocol's version is now 6 and the `crook` label's is 7, so update crook on every machine, update the Android app, and restart your agents: until then, a card or the app says which side to update.

## 5.0.0 — 2026-12-22

- Merge uses the method the agent asks for, as in `gh pr merge --rebase` or "rebase and merge", and otherwise your own on GitHub for that repository: the one you last used there, or else its default. The card's command shows the method, and pressing Merge uses that one. A method the agent names that the repository or the base branch's rules do not allow merges nothing, and the card says so. A merge ask that names no method gets its Merge button once crook has read the pull request, so a notification sent before that has none. The `crook` label's version is now 6, so update crook on every machine and restart your agents: until then, a card whose agent writes the other version says which side to update.

## 4.3.0 — 2026-12-22

- Merge now tells the agent, as a Reply does: once the merge has gone through, crook types what came of it into the agent's terminal, so any agent goes on by itself, and the card goes. A line at the top of the list says whether GitHub merged the pull request or only accepted the merge, as with auto-merge. If the agent could not be told, the card stays and says so.

## 4.2.0 — 2026-12-22

- Merge works for a pull request into any branch, not only the repository's default one, and a pull request's card shows its base. crook no longer deletes the merged branch: turn on GitHub's "Automatically delete head branches" setting in a repository to have merged branches deleted.

## 4.1.0 — 2026-12-22

- A new Codex session whose hooks run in Codex's shared daemon now tells you, at its first message, that it will get no inbox cards and that starting Codex with `codex --no-daemon` gets them. It says nothing when Codex runs without the daemon, or when Herdr has no terminals on the machine.

## 4.0.0 — 2026-12-22

- An agent that asks the same things again after its own background work, such as a task it started finishing, no longer alerts you again: the phone shows its new card silently and the Herdr mod posts no banner, unless you acted on the earlier card. A snooze holds over such repeats until its time is up, and a dismissal while the asks stay the same. The label contract and the protocol are version 5: update crook on every machine, the Herdr mod and the Android app together with this release. The `crook` label gains `request` and `open`, cards gain `request` and `digest`, and crook writes a new `crook.refused` label when it refuses a press as stale.

## 3.10.0 — 2026-12-22

- The Android app's cards stay in place as others come and go, so another card is never under your thumb: a new card goes at the bottom, a card that goes by itself leaves a space until you scroll, pull to refresh or come back to the Inbox, and a card you answer, dismiss or snooze goes at the tap. One that comes back because the answer did not get through arrives at the bottom, and a notice over the list says so while it is out of view.

## 3.9.0 — 2026-12-22

- The phone stays quiet while you are at any of your Macs, whichever machine's agent sent the card: each crook server sends its presence to its peers, and every card carries what its server holds of each. A quiet held by a peer the app has no machine for shows on the Machines tab, on the row of the machine whose card carried it.

## 3.8.0 — 2026-12-22

- `crook peer` introduces your machines to each other, once per pair: run
  `crook peer invite` on one and `crook peer add` with what it printed on the
  other. `crook peer ls` lists a machine's peers and `crook peer remove` removes
  one. Each machine's server now has an identity of its own, which the phone
  learns when it registers. Nothing uses the peers yet.

## 3.7.1 — 2026-12-21

- A card from the Mac you are at posts quietly on the phone, even when the phone
  has sat idle long enough to hold back the Mac's reports that you are there.
  Each card now carries the latest of those reports.

## 3.7.0 — 2026-12-21

- `crook setup` asks whether to set up the server for your phone, as it asks
  about the hooks, and remembers the answer. `crook setup --phone` sets it up
  without asking, in place of `--serve`, which still works, and the new
  `crook setup --no-phone` stops the server and removes it.
- `crook status` shows what is set up on a machine, and whether it works: the
  Herdr mod, the hooks, and the phone's server. `crook setup` ends by printing it.
- `crook --help` and `crook setup --help` say what each command and flag does.

## 3.6.0 — 2026-12-21

- A command on a card has a copy button, in the Herdr mod and the Android app.
- The Herdr mod draws a card's Jump, Snooze and Dismiss icons, and the line that
  says where its agent runs, in stronger colors.

## 3.5.0 — 2026-12-21

- OpenCode agents get real cards: `crook setup` installs a plugin that runs in
  each OpenCode window and says what the session it shows needs from you. If
  you said yes to crook's hooks before, the next `crook setup` adds it.

## 3.4.1 — 2026-12-21

- The Herdr mod keeps cards in place: a new card goes to the end of the list,
  and while the pointer is over the pane, a card that leaves keeps its space,
  so another card's button does not move under a press.

## 3.4.0 — 2026-12-21

- A card offers Merge whenever its agent asks you to merge a GitHub pull request, also when it only writes "merge" and the pull request's link, or gives a merge command without a commit. When the agent names no commit, Merge is pinned to the pull request's latest commit when the card was read, the card says so, and pressing it merges nothing if someone has pushed since. A commit the agent names is still the only one merged, and an ask that leaves open which pull request it means gets no Merge. Such a card's phone notification has no Merge button: open the card for it.

## 3.3.0 — 2026-12-21

- **Full cards without dnbg-workflow**: `crook setup` offers to install crook's own hooks in Claude Code, Codex and Antigravity CLI. They tell your agents how to end a turn, and turn that ending into the card's asks. `crook setup --hooks` installs them whatever you answered, and `--no-hooks` takes them out. Leave them out while an installed dnbg-workflow still writes the label itself.

## 3.2.0 — 2026-12-21

- The card of an agent that stopped without reporting its next steps takes a Reply, in the Android app, in its notification and in the Herdr mod, which goes to the agent as its next prompt. For an agent without crook hooks, the card now says "The agent is waiting for a prompt. It hasn't reported any next steps."

## 3.1.0 — 2026-12-20

- In the Android app, the inbox is covered while the app connects to the machines whose cards it expects, after a moment, with a line saying how each machine is doing and a "Show cards now" button, so an empty or stale inbox no longer looks final. Tapping a notification now always opens the app on the Inbox tab.

## 3.0.1 — 2026-12-20

- In the Android app, an event that says an agent moved on takes its card out of the inbox even while the app is in the background, so opening the app from a notification no longer shows cards whose agents finished or moved on hours ago until the list is read again. The event's new card still arrives with that read.

## 3.0.0 — 2026-12-20

- The protocol is version 4: update crook on every machine, the Herdr mod and the Android app together with this release. Across this one release, a part on the other version can't say which side to update: an older Android app reads a newer crook's list with no error and drops its pushes unseen, and a newer mod or app facing an older crook only says it can't read the list. A card's info now shows the version of the crook that listed it. Fields are renamed for what they are: `version` is `protocolVersion`, beside the new `crookVersion`; `debug` becomes `report` (`raw`, `error`, `state`), with the pid, turn and status message on the card's `agent`; `time`, `until` and `input` are `observedAtMs`, `presentUntilMs` and `lastInputAtMs`; and the register request's `public_key` is `publicKey`.

## 2.1.2 — 2026-12-20

- In the Android app, a reply or press that was not sent no longer goes unnoticed when the inbox is scrolled down: a "Not sent" notice appears over the top of the list without moving any card, and tapping it scrolls up to what was not sent.

## 2.1.1 — 2026-12-20

- The Herdr mod keeps the banners of cards still in the inbox when Herdr's app restarts or the mod reloads, instead of removing every banner on its first fetch. A banner goes once its machine answers without its card, or Herdr no longer has that machine.

## 2.1.0 — 2026-12-20

- The Herdr mod prints its version at the bottom right of its pane, and when no card is waiting shows the Android app's empty screen, its icon and line and how many machines did not answer.

## 2.0.3 — 2026-12-20

- A merge ask on a pull request that has merged or closed reads `nothing to merge: merged` (or `closed`) instead of `nothing to merge yet: indeterminate`, and a Merge press on it answers at once instead of after 30 seconds: `Already merged.` for a merged one.

## 2.0.2 — 2026-12-20

- `crook setup` no longer reports a TODO or exits 1 when docking worked and only switching Herdr's window to the layout failed, as when Herdr has no window open; it notes the layout to open instead, and still needs a running Herdr window only on the first run, which clones `main`.

## 2.0.1 — 2026-12-20

- A card's messages, what its presses did, are at its bottom in the Herdr mod as in the Android app, below its buttons, so one appearing moves none; on a card with several questions, a message about one starts with its number.

## 2.0.0 — 2026-12-20

- The `crook` label is version 4: each write carries its `time`. Update dnbg-workflow's hooks with this release. A label of another version gets a card saying which side to update, the agent's hooks or crook, instead of a validation error.

- Every card can show what crook read of its agent, from an ⓘ in its top-right corner in the Herdr mod and the Android app: when the agent last reported and when the cards were fetched, the pid and Herdr's turn, Herdr's status message, why a report was refused, and the raw report and card. The server logs each press, each refused request and each refused label, and logs more with `"log": "debug"` in its config.
- The Herdr mod's card is laid out as the app's: Jump is an icon in its corner, its place line ends in its machine with a dot that says whether reading it failed, and an ask's options are numbered.

## 1.2.0 — 2026-12-20

- The Android app's Settings tab chooses how long without input on a Mac counts as away, "Away after", 2, 5, 10 or 15 minutes, 5 to start with, and opening the app no longer ends the quiet. An app older than this release, paired with a server of this one, counts you away after 2 minutes.

## 1.1.0 — 2026-12-20

- The Herdr mod runs on Linux too, and posts its banners there as desktop notifications through the new `crook notify`; `crook setup` sets it up on either system.

- `crook self-upgrade` upgrades crook the way it was installed, through Homebrew or the curl installer, and then runs the new build's `crook setup`.

## 1.0.0

- crook's first release, one version for the `crook` command, the Herdr mod it carries and the Android app.
- Installs without Go or a checkout, on macOS and Linux, arm64 and amd64: `brew install dbaggott/tap/crook` on a Mac, which brings terminal-notifier, or the curl installer, `curl -fsSL https://raw.githubusercontent.com/dbaggott/crook/main/install.sh | sh`, on either. Then `crook setup` installs the mod, and, on a Mac, `crook setup --serve` the server.
- `crook version` prints the version, and the Android app's Settings tab shows its own.
- The Android app is `crook.apk` on each `v*` release, which installs over the earlier `crook-android-v<n>` releases.
