# Architecture

The inbox shows the operator every place an agent needs them, as a queue of
cards with buttons, one card for each agent at most and one for each open
decision, and nothing else. This document is its design: where it is going, how
the parts fit together, who owns each choice, how cards are decided, named, hidden and pressed, and the principles a change
follows. Where the code does not yet follow a principle, Departures says so,
with the issue that removes it. How to install and use the inbox is in
`README.md` and [`docs/`](docs/usage.md). A `D<n>` cited as a reason is a decision of the inbox-contract
project, https://github.com/dbaggott/dnbg-plugins/issues/266.

## Direction

crook is where decisions get settled, whoever asks and whoever answers. An agent
needs the operator, crook notices, keeps a record, shows a card, and gets the
answer back. Its job is that no question is lost, and that each is easy to
answer.

A decision has several ways in and out:

| | How | Relies on |
| --- | --- | --- |
| **In** | An agent stops or shows a prompt, and a hook notices | The harness |
| **In** | An agent runs `crook ask`, and keeps working | The agent choosing to |
| **Out** | The operator types in the terminal, and a hook sees it | The harness |
| **Out** | The operator answers on a card, and crook tells the agent | A way to reach that agent |
| **Out** | The operator's assistant answers, while they have it on ("The assistant") | A way to reach that agent |

What a change keeps true, beyond the [principles](#principles):

- **Nothing crook needs relies on an agent following instructions.** They only
  make a card better, and an agent that ignores them all is still noticed.
- **Talking to an agent directly always works.** Whoever works in the terminal
  can ignore crook, and its cards clear as they type.
- **Who may answer is the operator's to say.** An answer given for them is never
  presented as their own, and code checks the limits they set
  ([The assistant](#the-assistant)). It can't tell who
  presses otherwise: any program that runs as the operator can press a card's
  buttons, or change the assistant's setting.

crook doesn't start or direct agents, and doesn't follow transcripts to notice
decisions: hooks say when something happened, and Claude Code writes a reply to
its transcript only after the hook for the turn's end. It reads Claude Code's
transcript for one thing alone, what the agent said before it asked, which no
card waits for.

What is left to do is in the [open
issues](https://github.com/dbaggott/crook/issues). The label `parked` marks what
is not to be started now.

## The system

**What runs where.** Every machine with agents runs them, in Herdr or not, and
the inbox core. The core is one command used in two ways: *inbox-cli*, `crook
ls` and `crook act`, run for one call, and *inbox-server*, `crook serve`, always
running. Each machine's server serves that machine's agents alone (D1). Each
server has an identity of its own, an id and a signing key pair, and knows its
peers: the operator's other machines, introduced to it once with `crook peer`.
The operator's laptop runs Herdr's app with the Herdr mod, which shows the cards
of every machine its Herdr has added. The phone runs the Android app, which
shows the cards of every machine whose server it was given. A browser, or an
iPhone's Home Screen, runs the web app, a page that any machine's server hands
out, which shows the cards of that machine and its peers. No surface
needs another, and the mod does not need the server, so a laptop needs a
server for its own agents to show on the phone, and to tell the phone whether
someone is at it, which keeps the phone quiet while they are. Each server also
sends that report, signed, to each of its peers, and keeps the latest each peer
sent it. Every card event carries the server's own report and the latest it
holds from each peer, so the phone decides a card's sound from the reports the
card carries, whichever machine the operator is at, even when it has held the
standalone reports back.

```mermaid
sequenceDiagram
    participant A as Agent (Claude Code + crook's hooks)
    participant H as Herdr (machine M)
    participant S as inbox-server on M
    participant G as Google's push service (Firebase)
    participant P as Android app
    participant D as Herdr mod (laptop)
    participant C as inbox-cli on M
    participant R as crook's records on M
    A->>R: turn end: crook hook (the report, with its asks)
    A->>H: crook.changed
    R-->>S: a record changed
    H-->>S: hc events: status or turn changed
    S->>R: read every record
    S->>H: read terminals, screens
    Note over S: recompute the cards, read their facts
    S->>G: sealed event: this agent's card is now this
    G-->>P: event, kept until the phone can take it
    Note over P: closed: notify; open: read the list
    P->>S: GET /v3/cards (when opened, at an event, after a press, at a pull)
    S-->>P: item list
    P->>S: POST /v3/act (Send, the answers)
    S->>H: recompute that card, then hc send to the agent
    S-->>P: result
    H-->>D: terminal status or labels changed
    D->>C: ls --json (over Herdr's exec on M)
    C->>R: read every record
    C->>H: read terminals, screens
    C-->>D: item list
    D->>C: act (Send, the answers)
    C->>H: recompute that card, then hc send to the agent
    C-->>D: result
```

**How the web app differs.** Its page asks each machine's server itself, so the
cards of the others stay while the machine it came from sleeps, and the browser
keeps a copy of the page for that. It reads the lists every few seconds while it
is looked at, as it gets no event. A notification reaches it through the browser
maker's push service, which takes one from any machine that holds the browser's
subscription and the key it was made for: the page makes that key and registers
both with each machine. A browser must show whatever is pushed to it, so here
the server, and not the surface, decides what alerts (`core/webpush/`): a request
once, a prompt each time it comes, and for a browser that asked for quiet, only
once every machine's presence says the operator is away, and only for cards that
still wait then. The page names the kinds of ask that its browser wants no
notification of, and the server sends none for a card with no other kind. So
which cards can wait is the surface's to say, and a kind it does not know
notifies. The page closes what was settled when it is opened, and
once the operator looks at it, each notification whose machine it has read since.
So one of a machine that sleeps stays, and as a tapped one is gone, a note on
the page stands in for it until that machine answers. A browser
hides from the page why a request to another machine failed, and that it was
refused. So after a failed read the page asks, with a request whose answer it may
not read, whether anything answers there at all. From that and from how the
other machines are doing, its Machines panel says whether the machine is up and
does not answer this page, is not there, or the trouble is likely on this device,
and what to do (`diagnose` in `surfaces/web/page.js`).

**How each part learns of a change.** The server watches the folder of crook's
records, and follows each integration, as `hc events` for Herdr, and lists again
when a record, an agent's status or turn changes, or a terminal ends. It also
looks every few seconds whether the processes of the records still run, of those
agents whose end no integration reports. The mod watches Herdr's terminals, on
which crook sets the label `crook.changed` to another number whenever the record
of the agent there changes, and runs `ls` on this computer, and on each machine
that has an agent, or still has cards in its list and is among Herdr's machines,
when they change, and once a minute for GitHub's facts. It asks each machine by
itself and shows its answer as it comes, so one that is slow or asleep holds up
no other's cards. No terminal tells of an
agent outside Herdr, so the mod also keeps `crook outside` running on this
computer and on each of Herdr's machines. It reads the records alone, and ends
once the cards that no change in Herdr announces are others than at its last
run, or after a minute; only then does the mod run `ls` for them, so a machine
where nothing changed is not asked.
Where it can't run, as on a machine that is offline or has an older crook, the
mod tries it again a minute later, and shows no failure. So a card leaves its
list only when its own machine's answer no longer has it or Herdr no longer has
the machine. Each
server publishes every change of an agent's card as an event: `card` when the
agent's card is another one, `gone` when it has none, `facts` when what was read
from GitHub for it changed, and, once after the server starts, `current`, which
names the agents that have one, sent only with a list whose every integration
could be read. While one can't be, no `gone` is sent for an agent that it may
have. A card made from a turn's asks carries the request they belong to, which
an agent repeating them after its own background work keeps, so a `gone` while
that work runs followed by a `card` of the same request alerts no one again, and
a snooze of the request holds over both. A Mac's server also publishes
`presence`: whether someone is at it, which is input within the last 2 minutes
and the screen unlocked, with when the last input was and whether the screen is
locked. The phone counts the operator as away only once its own "Away after" has
passed since that input, or at once when the screen locks. The server sends it
once after it starts, when that or the lock changes, and every 10 minutes while
someone stays, each lasting 30 minutes unless renewed, so that a Mac that sleeps
or stops can't keep the phone quiet for good. Each event is sealed for the
phone's own key and goes through Google's push service, which can see that
something changed and when, but not what. Each machine sends with a Firebase key
of its own. The app reads a server's list when it is opened, at each event about
its cards while it is in front, after a press, when the operator pulls to
refresh, and when they tap a machine on the Machines tab; a read that failed is
tried again with growing pauses, up to 5 seconds, while it is in front. The
Machines tab shows each read on its machine and when a failed one is tried
again, and the app shows a machine as failed only once two reads in a row have
failed, so that a failure the next read puts right is not shown. How a read
failed says where it most likely broke: a name that does not resolve or no
answer in time, a refused connection (nothing published at the port),
Tailscale's own 502 (no server behind it), a connection with no answer in time
(the server stuck), or the server's own error (its records unreadable, the phone
refused, another version). The app infers the phone's side from the other
machines, and when none answers, from whether Android routes its traffic through
a VPN. An event is applied only if it is newer than what it changes: its agent's
notification, a snooze, or the saved list. In front or not, it takes from the
saved list each card it says its agent moved on from, and turns no button on; a
new card still comes with the next read. Reading the list puts right whatever an
event got wrong.

The Inbox tab never hides that cards may be missing. A line above the cards
always names every machine with how it is doing, as a shape: answered, still
connecting, up but not giving all its cards, or not reached. The saved cards
show from the start, and an inbox with none says that nothing waits only once
every machine has answered with all it has; until then it shows each machine in
the color of how it is doing, and says that it is checking them or that cards may
be missing.

| Seam | What crosses it | When it fails |
| --- | --- | --- |
| Agent → core | A decision, by `crook ask`, and how it was settled, by `crook wait` ("Decisions") | The command says why and exits 1; the decision stays as it was |
| Agent → core | A report at each turn start and end, and with its `prompt` before a question prompt, by `crook report` or `crook hook` (`protocol/contract.md`) | No report, or one crook cannot read, which it refuses with why: the fallback card, or a prompt's card made from the screen |
| Core → integration, which is Herdr | `hc` reads of terminals and screens; keys and text written, a terminal closed, `crook.changed` set | The cards that the records make stay, without the buttons that need Herdr, and the list says what could not be read and why; `act` fails and sends nothing more. Where Herdr is not installed and no running agent was seen in it, it only has no agents. A `crook.changed` that could not be set fails nothing |
| Core → tmux | `tmux` finds the pane of an agent in no integration, reads its screen, and pastes text and presses keys there | The card has no buttons that need it, as where tmux is not installed; a press fails, and says whether anything was typed |
| Core → GitHub | `gh` reads of a pull request's facts, its merge state, and the merge settings and rules of its repo and base branch; the merge | A fact says what could not be read; Merge's result says why nothing merged |
| Server → app | The item list and a press's result, over Tailscale | The app keeps the last list, less the cards an event says are gone, its buttons off, marks its cards as from a machine it can't reach, and on the Machines tab says where the read most likely broke, and why; the line above the inbox marks the machine, and so does an empty inbox |
| Server → server | Each presence report a server makes, signed with its key, to each of its peers, over Tailscale (`protocol/peer-presence-request.schema.json`) | A peer that is unreachable, or answers with a server error, is tried again with growing pauses until it takes the report or a newer one replaces it. One that refuses it, not knowing the sender or its signature, or runs a crook without the request, is not tried again until the next report, and is logged once. Either way the receiver keeps the last report it took, and the phone ends that report's quiet as it would its own: a failure ends in the card sounding within the 30-minute lease |
| Server → server | The assistant's setting, signed with the sender's key, answered with the receiver's, signed with its own for that request (`protocol/peer-assistant-request.schema.json`, "The assistant") | All are asked again, after 2 seconds and then longer and longer waits, up to a minute, until each has answered. A peer that refuses it, runs a crook without the request, or does not prove that the answer is its own counts as one that gave no answer, and is logged once |
| Server → web app | The item list, a press's result and the list of peers, over Tailscale, from the page's own machine or, by the browser's leave, a peer | As for the app, but that the saved cards of a machine that did not answer since the page was opened show only after a few seconds, so that those of one that is awake never do. Where the browser keeps no list there are none, and the line above them says that the machine did not answer. The Machines panel says what is likely wrong, less exactly than the app |
| Server → a browser maker's push service → web app | A notice of one card, encrypted for that browser | Tried again with growing pauses, as long as the card waits. A machine whose crook is too old to skip what can wait sends everything, and the page says so. A browser that the service no longer knows is dropped, and one it refuses for another reason is logged and not tried again for that card |
| Server → Google → app | Sealed events, each card event carrying the server's latest report of whether someone is at it, and the latest it holds from each peer, and the phone's registration with each server | No key on the machine: no events, though it still shares its presence with its peers. An idle phone holds back `presence` events, which go at normal priority, but not card events, which go at high, so a card's sound is decided from the reports it carries. A card that does not fit with every peer's report goes without the oldest, rather than not at all. Google keeps an event until the phone can take it, and if it discards some, the app says that cards may have been missed, and keeps the cards a lost event would have taken away until the next read |
| App → GitHub | A release's `crook.apk`, when the operator presses Update, handed to Android's installer as it arrives. The app asks GitHub for nothing else: that there is a newer release it knows from its machines, whose servers name their crook's version in the `Server` header of every answer, also one the app can't read | The Settings tab says why, and offers the update again. Android keeps the app it has when the download is not whole or is signed with another key |
| Mod → core | `ls`, `act`, `tell` and `outside` run on each machine | The mod says which machine failed, or could not read Herdr, beneath its cards. Without `outside`, the cards of agents outside Herdr come and go within a minute on this computer and on a machine that has an agent in Herdr or a card in the list, and don't show from any other |

| Part | What it stores |
| --- | --- |
| crook's records (`core/store/`) | A file for each agent, in a folder beside the server's files, which only the user can read: its last report as written, the harness, title and session that its reports gave, what the agent said around the asks it waits on and before the prompt it shows, whether crook is off for it, whether its turn runs, stopped or failed, how many reports it made, the prompts that wait, the integration it was last seen in, the tmux pane it said it runs in, what names the dismissed card, the id of the turn's card a press was last refused on as stale, when its asks are shown at the latest while they wait for the assistant, the replies that suggested as it left them, and what crook 6 called it, while a surface may still know that. Each write is made under the agent's lock and replaces the file whole. A record goes once its process has ended. In the same folder, for each decision, a file with what was asked and when it is shown at the latest, one with the replies it suggested, if any, once the assistant left it ("The assistant"), and once it is settled, one with how ("Decisions") |
| The log of decisions (`core/store/log.go`) | One file beside the records' folder, readable by its user only, with a line for each thing crook saw of a decision that an agent put to the operator ("Looking back"). Nothing drops a line of it |
| Server | The assistant's setting, in a file of its own, and in another what the machine keeps of it by its own clock: when the server last ran, whether it may have missed a change, and since when it has its words ("The assistant"). Its identity, an id and a signing key pair, in a file of its own, made at its first start. Its peers, each with its id, public key, address and when it was added, in a file of their own, and its open invite, the SHA-256 of its secret, the address it gave, when it expires, and the machine it is bound to once one introduced itself, in another. The registered phones, in a file of their own. The browsers registered for notifications, each with its subscription, the key that signs its pushes, the peer whose page it was, and what it was last told of each agent, in another, with the last presence report of this machine and of each peer, so that a restart sends no browser what quiet holds back. Each file is readable by its user only. In memory only: the last list, the facts read, which cards have a press the list does not reflect yet, the cards last published, the refused reports it last logged, what its last read said of the Mac, and the latest presence report each peer sent it as cards carry it, all of it a copy it can lose |
| Herdr mod | Its snoozes, the request of each agent's card the operator knows waits on them, the requests a press of runs, the reactions kept to the last card reacted to of each agent, and which of Herdr's spaces were already shown, in values Herdr keeps for it |
| `crook notify`, on Linux | `$XDG_RUNTIME_DIR/crook/notify/`: a file for each banner posted and not yet closed, an expired one included, named for its group (escaped), holding the notification's id and the pid and bus name of the `crook` process that waits on it, the one process the notification service lets close it. Cleared at logout, with the notifications |
| Web app | In the browser's storage for its page: its machines, their last lists, each with when it was read, its snoozes, when a notification was tapped of each machine that has not answered since, the reactions kept, what is filled in, with its cards, and what was not sent, its id, the key its subscription was made for, and whether to notify, of what can wait too, and be quiet |
| Android app | Its machines, their last lists, its snoozes, each with its card, the request of each agent's card the operator knows waits on them, what the operator did not get through, what their presses said and has yet to be seen, the reactions kept to the last card reacted to of each agent, each machine's last presence, the latest presence a machine's card carried of a peer the app has no machine with that id for, with that peer's address, the time of each machine's newest card event newer than its list, each machine's identity as its registration answered, and the machines removed that have yet to drop the phone, in its saved file; its settings (theme, how each category of card notifies and with which sound, each machine's own of those, what a swipe each way does, how long a swiped or notification snooze lasts, and whether to keep quiet while someone is at a Mac, and after how long without input they count as away), in a file of their own; its key pair and id; each notification keeps its own card, the time of its event, and whether it was posted quietly |

**What the agents are given**, by crook's own writer, in each harness whose
hooks, or plugin, `crook setup` installed: at a session's start, the instruction
to end each turn on a closing line, which says what the turn asks of the
operator ([`protocol/closing-line.md`](protocol/closing-line.md)), and to put a
question that need not stop the work with `crook ask` ("Decisions"). The writer
reports, at each turn's start and end, what it read of that; before Claude Code
or Antigravity CLI shows a question prompt, the report's `prompt`; and when
Claude Code stops at the account's usage limit, an end of the turn with a
`limited` ask. Which sessions get this is one function's to say, `counts` in `core/writer/`: all in
an integration, and elsewhere those with an operator, unless the config limits
crook to integrations. A session has one unless its harness's definition can
tell that it has none, as in a script. With `CROOK_OFF` in its environment an
agent is given nothing and has no card, in an integration too. A workflow
may tell its agents more about when to end on which line, as dnbg-workflow's
skills do, and have them pin a merge to the head commit its review judged ready.
Any other workflow that writes the contract gets the same cards.

## Parts

```
 Agent + contract writer                crook core                                 Surfaces
 (crook hook = reference writer)                                                   (Herdr mod, web and Android apps)
 ─────────────────────────              ───────────────                            ──────────────────────
 turn start: ended=false  ──▶ record    one decision:                       ──▶    draw cards, badge;
 turn end:   ended=true,      of the ──▶  status × report → cards or none          Jump / Open;
             asks (empty =    agent     card keys from content                     call ls / act
             nothing owed)              buttons from ask + subject + abilities
 no contract ─────────────────────▶     fallback card
                                        stale check on every press
 Integration (Herdr)                    effects: dismiss, in the record;
 ─────────────────────────              merge, composed from GitHub ◀──▶ GitHub
 status, address, title   ──────────▶
 screen, text, keys, close  ◀───────    reply, answer, exit, close
```

- **The contract writer**: whatever reports an agent's turns to crook. It owns
  when a turn starts and ends, the turn's number, and what the turn asks of the
  operator, an empty list included, and for a merge, if it judged one commit
  ready, which. Each report names the process it is of. It may also hold a
  prompt's questions, before its harness shows them. The reference writer is
  `crook hook` (`core/writer/`), which a harness runs at its hooks. It ships in
  the `crook` binary, as the server does, and is not the core: it uses the
  report's types and the code of `crook report`, and nothing in the card
  decision, the buttons or the effects imports it or treats its reports
  differently (P4). It reports for the process that names the agent
  ([`protocol/contract.md`](protocol/contract.md), "Which agent"), in an
  integration or not, but not from a subagent's hook, nor from a process shared
  between sessions, which names no agent. Whatever goes wrong, it exits 0, since a harness can take a failed hook as a refusal of the prompt or
  of the turn's end. An agent that ends its turn without declaring what it needs
  is asked for that once, where its harness lets a hook have the turn go on and
  the session has an operator. If it still doesn't say, the record keeps its
  last words for the fallback card. `crook setup` installs the hooks, once the operator has
  said yes.
- **The store** (`core/store/`) is a folder with a record for each agent. An
  agent is a process, named by its pid and when it started, and only in a
  process that runs several sessions at once is it one session of it. Whichever
  command changes a record does so itself, so no agent waits on a server. A file
  that holds no record is an empty one, which the agent's next report fills. A
  new session in the same process replaces the old one's state, and the reports
  go on counting. A restart of the server or of Herdr's changes nothing in it.
- **An integration** (`core/integration/`) is something agents run in, of which
  crook knows one, Herdr. Its definition says which agents it sees, each with
  its process, status (`working`, `blocked`, `done`, `idle`, `error`), message,
  turn count, address and title; says when that changes; and says which
  abilities it has for one, and carries them out: read its screen, send it text,
  press keys, end it and keep its place, close its place, and go to it. An
  integration's agent and a record are the same agent when they are the same
  process, which each read finds anew. The core gives each read of one 3 seconds
  (`bounded`), for the list, a press and a report alike, and one that hangs
  longer is one that can't be read. Everything but the definition and Herdr's
  own part, `crook setup` and the mod, names no integration, and
  `TestOnlyHerdrsPartsKnowHerdr` holds that. tmux is none: it knows nothing of
  an agent, so one in a tmux pane is an agent in no integration, and the pane is
  only a way to answer it (`core/integration/tmux.go`). One function, `carrier`, chooses
  what carries out an ability for an agent.
- **The core** is the `crook` command on the machine the agents run on: `core/`
  but the writer above. It owns whether an agent has a card and what it holds,
  each card's id and buttons, the facts about a card's subject, dismissal, the
  stale check, and every effect a press has, the merge of a pull request
  included ("The merge"). What it needs between runs is in the store, and the
  server's own identity, peers and phones beside it. What differs between
  harnesses is in each harness's definition ("Harnesses" below).
- **The server**, `crook serve` (`core/serve/`), gives a surface on another
  device what `ls` and `act` give one on this machine, over HTTP. It is the
  core's own functions behind two requests, so it decides nothing about cards.
  It owns who may ask, when the list it holds is recomputed, which cards have a
  press that list does not reflect yet, and what to publish to the phones and
  when. On a Mac, it also owns reading whether someone is at it, from `ioreg`'s
  idle time and screen lock, and publishing that, to the phones when it has a
  Firebase key and to its peers either way. It keeps the latest report each peer
  sent it, taken only with that peer's signature and only when newer, and puts
  every report it holds on each card it publishes. It never expires a peer's
  report, nor passes one on to another peer: the phone decides which reports
  still count. It owns its identity (`core/identity/`), made at its first start
  and never replaced: it refuses to start on an identity file it can't use, and
  says how to fix it. It answers each phone's registration with it. It owns its
  peers (`core/peer/`), which it alone writes: `crook peer invite` opens a
  one-time invite carrying its identity, address and a secret. `crook peer add`
  with that invite on another machine takes two steps
  (`protocol/peer-invite.md`): it introduces that machine with the secret, which
  binds the invite to its id and key, and this one answers with its own
  identity; then it confirms, signed with its key, and only then does this
  machine keep it, and it keep this one. Until the confirm, the inviter holds
  the joiner in its invite, and the joiner holds the inviter in the `crook peer
  add` process alone, so an add that fails or is interrupted keeps nothing on
  either side. Each step repeats with the same answer until the invite expires,
  so `crook peer add` retries one whose answer was lost. The one case left
  one-sided is a confirm's answer lost for good, and its error says how to
  finish it. `crook peer ls` and `crook peer remove` read and change this
  machine's peers only. The server and those commands change the peers file and
  the invite under one lock. The phone plays no part. The list is a copy it can
  lose. While an agent cannot be read, it keeps the agent's last card and
  publishes nothing for it. While an integration can't be read at all, its list
  has the cards that the records make, and says so.
- **The surfaces** draw the cards: `surfaces/herdr-mod/` in Herdr,
  `surfaces/web/` in a browser and `surfaces/android/` on a phone, both from the
  server of each machine. The web app takes its card logic, `cardLayout`
  included, from the mod's `inbox.js`, and what is said of the mod's cards and presses
  below holds for it where it follows from that file. It holds the spaces of cards
  that left as the app does, until the list is dragged, its Inbox tab is chosen,
  or the page comes to the front and has read every machine, and popped out, while
  no pointer is over it. A surface owns the drawing, the badge, which notifications show and which sound (on the
  phone, from the machines' presence), when to list again, the navigate actions,
  such as Jump and Open, and snoozes, which reach no core. It decides no card
  and runs no effect. Each card says which integration its agent is in, if any,
  and every surface shows every card, without the buttons that it can't carry
  out: the mod has no Jump to an agent outside Herdr. Both show an
  integration that a machine could not read as they show a machine that failed,
  beside the cards that stay. A card's structure, which parts it shows and in
  what order, is each surface's `cardLayout` (`surfaces/herdr-mod/inbox.js`, the
  app's `CardLayout.kt`), held to the golden files in `surfaces/card-layout/`,
  one per item-list example: a change to the structure changes the golden files,
  and fails the other surface's tests until it follows. The web app's test holds
  what its page really draws to the same files, so a new part fails it until the
  page draws it. A surface owns how each part looks, but the same thing has the
  same place and the same icon on each, since the operator switches between them
  ([operator's request](https://github.com/dbaggott/crook/pull/234)): the corner
  row is beside the title, with the reactions and the info in one menu but in
  the Herdr mod, which has the room for an icon each; what ends an ask is at the
  bottom right, and the first list of cards is by machine and then by the
  agent's address. The web app is laid out as the Android app in a window of any
  device, and only one 64rem wide or more has more: the tabs at its left, and a
  card's context open beside its asks. Popped out above the other windows, it is
  the same page moved there whole, not a second one, so that a card and what is
  typed on it are in one place. When no card is waiting, both surfaces
  show the same empty screen:
  the app's icon, `Baa-ram-ewe, baa-ram-ewe` over `There are no messages for
  you`, and how many machines did not answer. The Herdr mod prints its version
  at the bottom right of its pane. For half a second after a button appears or
  moves other than by scrolling, a surface ignores presses on it, and the app
  swipes that start on its card, so that a list change does not put another
  button or card under a press. The Herdr mod also keeps its cards in place
  (`placeCards` in `inbox.js`): an agent keeps its slot in the list while it has
  a card, a new agent's slot goes at the end, and while the pointer is over the
  pane, a slot whose card left stays, empty and at its height, for that agent's
  next card alone. The slots close once the pointer leaves or has rested for 10
  seconds, or no card is left. What it has to say outside the cards, what was
  not sent, what a press said, a machine that failed and its own warnings, is in
  a strip pinned beneath the list, so that it moves no card. The strip is there
  only while it has something to say, takes at most 40% of the pane and then
  scrolls, and keeps its lines in place with the same slots (`placeSlots`), a
  new one on top. The app keeps its cards in place with the same slots
  (`arrange` in `Queue.kt`), and an agent's next card shorter than its slot
  keeps the slot's height. A card the operator acts on in the app takes its slot
  with it at the touch, and one that comes back after that arrives at the end,
  announced over the list until it has been in view. A swiped card's slot stays,
  taking no room, while its Undo is on offer. What was not
  sent goes beneath the cards, and what a press said is laid over the list, so
  that neither moves a card. The slots close when the operator
  drags the list, when the reads that a pull or coming to the front asked for
  have ended, when the Inbox tab is chosen, or when no card is left. The Herdr
  mod reaches the laptop, a Mac or a Linux computer, inside the `crook` binary,
  which embeds the files Herdr loads (`surfaces/herdr-mod/mod.go`): `crook
  setup` (`core/setup/`) writes them out, stamped with the build's version,
  links them into Herdr's mods folder and docks the mod, so the laptop's mod and
  core come from one build. The mod's banners go through terminal-notifier's
  Crook.app copy on a Mac and `crook notify` (`core/notify/`) on Linux, which
  take the same calls, so only the notifier differs; which banners show is the
  mod's alone. While the stamp and the `crook` beside the mod differ, as after
  an upgrade not yet followed by `crook setup`, the mod says so above its cards;
  the stamp decides nothing about cards or compatibility. `crook self-upgrade`
  (`core/selfupgrade/`) follows its upgrade with the new build's `crook setup`
  itself.

## The contract

An agent declares its next steps for the operator by giving `crook report` one
versioned document: it marks each turn started, then ended with its asks, and an
empty list means nothing is owed. In the same document a writer may put the
questions of a prompt its harness is about to show, which the core reads to draw
that prompt as one card. The contract is the only thing the core reads about an
agent's intent, so any agent that writes it works with the inbox, and the core
knows nothing of any writer, crook's own included. Its rules, the schema the
core validates a report against, and the closing line that crook's writer reads
a turn's asks from, are in [`protocol/`](protocol/).

## The card decision

One function decides an agent's card from its status and its last report. `ls`
and `act` both use it, and its test has one case per row. An agent has one card
at most. A decision is no agent's card, and has one of its own ("Decisions").

| Status | Report | Card |
| --- | --- | --- |
| `blocked` | any | the blocked card |
| `error` | ended, with a `limited` ask | one card with all of the turn's asks |
| `error` | any other | the error card |
| any other | ended, with asks | one card with all of them |
| any other | ended, no asks | none |
| `done` or `idle` | started, or invalid | the fallback card |
| `done` or `idle` | missing, at a turn above 0 | the fallback card |
| `done` or `idle` | missing, at turn 0 | none: no turn has run, as in an agent just started |
| `working` | started, missing, or invalid | none |

The status is that of the agent's integration, and the turn its count. An agent
that an integration sees has its card from there, with a record or without. For
an agent in none, or whose integration can't be read, the record says it, by
what crook was told of the turn and not by what the report declares: `working`
once a report starts a turn, `idle` once one ends it or is refused, or the
writer says it ended with nothing declared, `error` once the writer says it
failed, and `blocked` while a prompt waits that the
operator has left for some seconds, by the harness's word or the writer's own
watch, so that one answered at once alerts no one. The turn is then the number of
its reports, or, for an agent whose integration can't be read, the one it last
counted. A record and a status are read as of one moment, since a turn's end
changes both. An agent that an integration was seen to have, and which that no
longer has though it can be read, has no card: it is suspended, or behind
another program. Nor has one whose record says that crook is off for it,
whatever its status.

A new agent in a terminal is another process, so it inherits neither the
previous agent's asks nor its hiding (D14).

Herdr's turn does not reset when a new agent starts in a terminal another agent
ran a turn in. So an agent without the contract, just started in such a
terminal, gets the fallback card before its first turn ends, which dismissing
it hides until then. In a new terminal it gets none.

Every card also carries what the core read of its agent to decide it: on its
`agent`, its pid and the turn and message, beside the status; in its `report`,
the agent's last report as written, with why it was refused and what the
decision made of it. Each list names the crook release that made it,
`crookVersion`. A surface shows these, with the crook version, when the operator
asks, for a card that is not what they expect, and nothing decides by them.

A card holds one ask or more. The cards, with the ask kind each carries:

- **A turn's card** holds the turn's asks, in the report's order, each
  `question`, `check`, `merge`, `done` or `limited` as it says. A subject a
  provider claims, such as a GitHub PR, adds its facts to its ask.
  Its **context** is what the agent said, whole, when that says more than the
  asks do: in Claude Code everything since the operator last sent a message, by
  crook or not, or answered a picker, short notes included, and elsewhere the
  message the turn ended on. The writer hands it to the core beside the report,
  and the record keeps it, so it is no part of what names the card or its asks. While an agent repeats its
  asks, whose later messages often say only what changed, the context is what it
  said as it first raised the request, with the latest beneath it.
  The core passes it on as the Markdown the agent wrote, and each surface formats
  it, never as HTML and with only web links to follow. The web app and the Android
  app find the same blocks and pieces in it, by
  `surfaces/card-layout/context-blocks.json`, a table too wide for a phone as
  text and items, which wrap, and the Herdr mod leaves that to
  Herdr's Markdown view, the one text of a mod that can be selected.
  Every card has a Context button, which opens it straight beneath the card's
  header, above its asks, so that it shows where the operator pressed,
  and no pushed event carries it. With no context, `contextRead` tells an agent
  that said nothing more from one whose words crook couldn't read, and only the
  transcript can set it. A card made from neither a turn's asks nor a prompt in
  Claude Code says that crook can't tell: a decision's, an error's, a
  subagent's prompt's. The context goes back past a task's notification, and
  past a permission's answer.
- **The context of a prompt in Claude Code** reaches its card a moment after the
  card shows, since Claude Code writes what came before the prompt to its
  transcript only once the prompt's hooks run. The hook keeps that the prompt
  shows, and starts `crook read-prelude`, which outlives it, waits a few seconds
  at most for the transcript to have the tool call that shows the prompt, and
  then adds what came before that to the agent's record. Until then, and when it
  never comes, the card says that crook can't tell.
- **The blocked card**, `blocked`, has one ask, which shows the status's
  message. When the harness has a picker reader and the screen shows a picker,
  it carries the picker's question and one button per option that answers it. An
  option that types an answer, such as Claude Code's "Type something else", is
  one whose button takes text, in each harness where a live run has shown that
  to work (the `box` readers in `core/inbox/picker.go`), and has no button
  elsewhere or while its open box holds a draft. One that leaves the picker
  unanswered, "Chat about this", has none. When the question says in how long
  the harness will answer it, the card says "soon" for the time, which would be
  out of date. When the picker is a page of the `prompt` of the agent's report,
  the question comes from the report, where no terminal has wrapped it, and an
  option's button also shows its description, from there too. A picker whose
  options are check boxes has no option buttons, since one press can't answer
  it.
- **A prompt's card**, the blocked card of an agent at a prompt that one Send
  can fill in, has one `blocked` ask for each question, with its options and
  their descriptions, and whether it takes several of them, from the `prompt` of
  the agent's report. The prompt counts only while it is the prompt on the
  screen: in a valid report, with one of its pages on the screen as the
  harness's definition reads it. Send can fill in the prompt when its questions
  have different texts, the definition can fill in each, and there are two or
  more, or the only one takes several answers. A lone question that takes one
  answer needs no Send: its card is the blocked card above, as is any other
  prompt's.
- **The blocked card of an agent in no integration** is made from what its
  harness's hooks told of its prompts: one `blocked` ask for each permission,
  with what is asked for, or else a prompt's card as above, for any number of
  questions. Where nothing listens for the answers, and
  the agent's tmux pane shows a prompt that crook was told of, the card has the
  buttons of that one as in an integration, and stays the same card. For a
  permission, the pane has to show the whole command that the hook told of
  (`call` in `core/inbox/picker.go`), so that nobody allows what they can't read
  whole, or another prompt than the card's.
  A prompt leaves when it is answered through crook or refused, when
  the tool calls it was part of are done, when its subagent stops, or when the
  operator types a message.
  Claude Code tells no hook of a "Yes" in the terminal, so until then the card
  can show a prompt that was already allowed.
- **A harness that never says a prompt was left waiting**, Codex or Antigravity
  CLI, has the hook of a prompt outside an integration start `crook
  watch-prompt`, which outlives it. It gives the prompt a card once it has
  waited some seconds, and takes it away when the harness shows that it was
  answered: by a process that runs the command, or by the transcript, which alone has
  a refusal in Antigravity CLI and of a Codex subagent's prompt. A hook that tells of it sooner
  ends the watch. Antigravity CLI's hook runs before a call whether or not it
  needs a permission, so there only commands and files are watched, which show
  whether they run.
- **The error card**, `error`, shows the status's message, or "The agent
  reported an error" when there is none. It replaces any asks the report has,
  but those of a turn that ended with a `limited` ask: Claude Code reports a
  stop at the usage limit as an error, and the writer, not the status, knows it
  was the limit.
- **The fallback card**, `stopped`, is that of an agent waiting for a prompt
  with no ended report. When there is none, it says that the agent is waiting
  and has reported no next steps, which holds also for one that has run no turn
  yet. When the report was started or invalid, it says the agent stopped without
  declaring its next steps, with the end of what it last said when the record
  has that, and all of it as the context when that is longer, plus, for an invalid one, which side to update when
  it is of another version, older or newer than the core's, or its validation
  error otherwise. It shows no screen text.

One function builds every card's buttons, from its source, its asks' kinds and
subjects, whether a merge ask names a head and a method, and what can be carried
out for the agent: a button is there only when something can. So an agent in no
integration, or whose integration can't be read, has Dismiss, Open and Merge, a
decision's Reply, in no integration Exit agent, and while a hook or a window listens for it or its tmux pane takes it ("The press model"), Reply,
Answer, or Allow, Deny and "Deny and say why" on a permission. An ask there that
no button answers ends on a line that says to answer it in the terminal. One button waits on GitHub: Merge on an ask that
leaves either open is added with what was read of its pull request ("The
merge"). A card has its own buttons, and each ask the buttons of that ask alone:

- a turn's card: Reply, which sends the answer given to each ask, Jump and
  Dismiss, and Exit agent and Close terminal when it holds a `done` ask. Each ask has Open
  for a subject a provider claims, and a `merge` ask whose subject is a GitHub
  PR has Merge, once the commit to merge and the method are known. When a card
  with a Reply asks for anything besides that one merge, but for a `done` or
  `limited` ask, each Merge is a *tick* that Reply carries out, since the agent
  goes on, and its card goes, as soon as it is told of one answer;
- the blocked card: Jump, and on its ask its picker's options. It has no
  Dismiss, since hiding it would leave the agent stuck unseen;
- a decision's card: Reply, which types to no agent and so is always there, Jump
  and Dismiss;
- a prompt's card: Answer, which fills in the whole prompt, and Jump;
- the fallback card: Reply, which sends the agent its next prompt, Jump and
  Dismiss, and Exit agent and Close terminal when there is no report. A started
  or invalid one is a turn cut off before its end, or a writer of another
  version, and its agent may still owe work;
- the error card: Jump and Dismiss.

Exit agent and Close terminal are offered only while the agent is `done` or `idle`, so that they
end no work: never to an agent at work on what its turn started, and never on
the error card, whose terminal shows what failed. Exit agent also needs the
agent to have been started from a shell: the terminal's own program is then
another process than its foreground one, and stays when the agent ends. For an
agent in no integration crook asks the system: the agent is in the foreground of
its terminal, and what started it is in the same terminal and the operator's own
process, not the `login` that a terminal can start its program with, nor a shell
run for one command. It has no
Close terminal there, and no Exit agent when the process runs several sessions,
when SIGTERM would leave the terminal unusable, or when crook can't tell whether
the operator runs a command in it ("The press model").

Snooze is no core button: each surface keeps its own ("Card identity and
hiding").

## Decisions

A decision is a choice an agent puts to the operator without ending its turn.
It belongs to no turn, session or process: it stays when the agent that asked
has ended, and any agent that has its id can read how it was settled.

- **`crook ask`** keeps it and prints its id at once: what is asked, the work it
  is about, the options, what the agent recommends, whether the agent goes ahead
  with that or waits, when it expires, if ever, and the agent that asked. That
  is the nearest one crook knows among the processes the command runs in, and
  crook takes a decision from an agent it does not know too.
- **`crook wait`** looks at the decision until it is settled, then prints it.
  It keeps nothing, so one that was stopped can be run again, by anyone. No
  answer is typed to an agent: one whose harness wakes it when a background
  command ends waits so, and any other looks when it can.
- **It is `open` until it is settled, once**: `answered` or `withdrawn` by the
  operator, `withdrawn` by an agent with `crook withdraw`, or `expired` by time.
  It says which, and who settled it: `operator`, `assistant`, with why, `time`,
  or the agent's name.
  That is a record and no proof, since any process of the user can press.
- **The first to settle it wins.** What was asked is a file written once, and
  how it was settled another, which can be made only once (`core/store/`), so it
  takes no lock. The files' names alone say which are open, and what was asked
  is read once by a server, so a file that can't be read for a moment takes no
  card away. Whichever command or server first reads a decision whose time
  is up settles it, and the server looks every few seconds. A settled one goes
  after 30 days, and an open one never does.
- **Its card** has one `question` ask, with the recommendation and what the
  agent does meanwhile in its text. Reply answers it, and Dismiss withdraws it,
  so that no agent waits on what the operator has put away. Both only settle
  the decision, so they need neither an integration nor the agent. Jump is there
  while the agent that asked is in an integration that has it. The card says
  that agent's integration, also once the agent has ended.

Where a card names its agent, a decision's has `0-<id>`, which is no agent's
name, since no process has pid 0. So each decision has a slot, a notification
and a snooze of its own on every surface.

## Looking back

Every decision that an agent puts to the operator leaves a trace in the log of decisions,
which `crook decisions` reads, with nothing asked of them or of the agents for
it. The log is of one machine, as its records are.

- **It holds what was seen, as events, and no conclusion.** What was asked, by
  whom and in which words; then a press that did what it does, the answers a
  harness says its prompt got, the operator's next message to the agent, how a
  `crook ask` decision was settled, that the operator's assistant left it to
  them, or that the agent no longer asks. What the assistant did says so, and
  why.
- **One function finds what waits on the operator in a record** (`waiting` in
  `core/inbox/log.go`): the asks of a request, but `done` and `limited`, which
  want nothing decided; a prompt; and a turn that ended without saying what it
  needs. Where a report is taken, what waited before and what waits after are
  compared, so any writer's agents are in the log, and asks an agent repeats are
  one decision. A press logs itself in `act`, and a decision where the store
  keeps it.
- **What only a harness knows comes from its hooks**: crook's writer also gives
  the operator's message and the agent's final one, and from Claude Code, the
  answers to a question prompt and what each permission is asked for. Claude
  Code does not say how a permission was answered. In any other harness, a prompt
  is in the log only by a press on its card.
- **The reader guesses nothing** (`core/decisions/`). A message is "the next
  message to the agent" and no answer, since it may be about something else, and
  everything that came of a decision is shown, with none called the outcome. Only
  a message that a press is known to have sent is not shown beside the press. Why
  the decision needed the operator is "not stated", beside the agent's own
  words. Who merged a pull request that no press merged is asked of GitHub when
  the operator looks.
- **The operator can react to a card**, to say that it didn't need them, lacked
  context or was hard to use. A reaction is no press: it goes to the log alone,
  by `crook react` or `POST /v3/react`, never to the agent, and it changes no
  card, record or list. A surface sends what the card was with it and the core
  does not look for the card, so one made just before an answer is kept though
  the card has left. That also gives a reaction to a card the log has no
  decision of, such as one that says all is done, an entry of its own. The core
  names the reactions it takes in its list (`core/inbox/react.go`), and a
  surface offers those. A surface shows on a card, also when it left and its
  asks return, the ones it knows the core kept, with those on their way over them, and none set on
  another surface; one without an answer it sends once more, which sets the
  same. Only the reader shows and counts them later. A reaction to a prompt
  crook read off the screen is not tied to the permission its harness logged,
  since nothing says that they are the same, as with a press on its card.
- **It decides no card.** No card, button, dismissal or wait comes from it, and one
  that can't be written stops neither a hook nor the operator's press, and is
  told in the program's log. Only the operator's assistant goes by it, for what
  it did already, and it does nothing while it can't read or write the log.

## The assistant

While the operator has it on, their assistant (`core/assistant/`) answers cards
for them, on each machine that machine's own. It ships off, and off it does
nothing: no card is listed or judged for it, and none waits.

It sits between the agent and the card:

```mermaid
flowchart LR
    A[Agent asks] --> R[Its record, with the time it is shown at the latest]
    R --> S[Assistant, in crook serve]
    S -->|answers or merges| N[Agent told, and logged]
    S -->|leaves it, perhaps with suggested replies: ends the wait| C[Card shown and notified, once]
    R -->|that time is up| C
    R -->|never judged, or the assistant is off| C
```

- **A card that it may act on waits for it before it is shown.** Whoever takes
  the ask, a hook, `crook report` or `crook ask`, keeps beside it when it is
  shown at the latest (`core/inbox/wait.go`): in the agent's record, or in the
  decision. One function lists the cards, and gives those that wait apart from
  the others, for the assistant alone. So no surface knows of the wait, and none
  needs the server for it to end: that time passes by itself.
- **The assistant ends the wait of what it leaves**, and of what it can't go on
  with in time, such as a merge whose checks run, or a card it failed on. While it
  answers nothing here, for whatever reason, the server ends every wait. It looks
  every few seconds, apart from the judging, by the check that a new ask and each
  effect go by too (`stopped` in `core/assistant/scope.go`). One that it
  answers right before its time is up gets some seconds more, for the agent to
  start its turn. An agent's wait ends in its record, and a decision's by
  a file beside it.
- **It can suggest replies to a question as it leaves it**, for the operator to
  pick instead of typing. They are written in the same step that ends the wait,
  and dropped when the card may show by then, so no card changes in the
  operator's sight. They are kept beside the asks as the wait is, so they stay when the agent
  repeats the same asks, and go with them, and no other card shows them. On a card they are apart from the
  agent's options, under whose they are. One that is picked fills the ask's
  answer box, to be edited or sent, so the press is that of any typed answer and
  the answer is the operator's own. What the card showed is in the log of
  decisions, whose reader says when an answer is word for word one of those.
- **An ask waits once.** One that its agent repeats keeps its time, also when a
  writer gives the repeat no `request`, so none waits longer for that, and one
  already shown is not hidden again. A setting changes no card's time but that of
  the cards asked after it.
- **What it would not judge doesn't wait**, nor does any card where it answers
  nothing: on a machine whose server has not run for a minute, or that has yet to
  hear from its peers.
- **A surface lists again when a wait ends.** Ending one changes a record, which
  is told as any change is. For a time that passes, the server looks every few
  seconds, and `crook outside`, which the Herdr mod follows, gives another mark.
- **After the wait the card is as any other**, and the assistant may still
  answer or merge it, as may the operator.

- **The operator's setting is all it may do**: on or off, their instructions,
  the repos it may merge in, and how long a card waits for it, 60 seconds until
  they say and 10 minutes at most. It is one file on each machine, which `crook
  assistant`, `/v3/assistant` and what a peer's server gives write, and the
  assistant never does. One that can't be read is off. An agent can change the file, as it can press a card's
  buttons, so it guards against no program that sets out to get round it.
- **It runs in `crook serve`**, so it is there whenever the server is, and
  without a server it answers nothing. The web and Android apps show the
  setting that was made last on any machine, give every machine what the
  operator saves there, and say which gave no answer.
- **Peers have one setting.** Each part of it, whether it is on, the
  instructions with the repos, and the wait, has the time the operator last set it, and the
  later one wins (`core/assistant/sharing.go`). A server gives its setting to
  its peers when it changed, right before each effect, and every 5 minutes, and
  takes what is newer in theirs. So a peer can turn the assistant on or widen
  what it may do, as a page from a peer already could.
- **A machine that may have missed a change does nothing until it knows.** That
  is one whose server was still, asleep or stopped, for over a minute, by a time
  it keeps in a file every 10 seconds. It goes on once all its peers have
  answered, since any of them may be the one that knows, or once the operator
  turns the assistant on there. Its cards stay with the operator meanwhile, and
  the surfaces say why. One that never slept goes on while its peers sleep. It
  can't tell that they are out of reach for another reason, so one that was
  awake but offline learns of a change only if a peer that knows of it answers
  before its next effect.
- **A program judges, and crook acts.** The program gets one card and the
  operator's instructions, and prints a verdict: answer, merge, ask the agent to
  make something clear, or leave it
  ([`protocol/assistant.md`](protocol/assistant.md)). crook's own, `crook
  judge`, has Claude Code judge with no tools. It has nothing that another lacks,
  and the config's `assistant` names another, which no surface can set. crook
  does not confine it: it runs as the operator, as any program they start.
- **Code decides what a verdict can do.** It is a press like the operator's,
  with a `Standing` (`core/inbox/standing.go`), and `act` takes only Reply and
  the Merge of a card's only ask with one. Right before the effect it reads the
  setting again: it must be on and still the one the card was judged by, and for
  a merge, allow the repo. Such a merge also needs GitHub to call the pull
  request clean and its base to be the repo's default branch, and never turns on
  auto-merge. One that only has to wait, as for its checks, is tried again each
  minute for 2 hours, always at the commit that was judged, and any other failure
  leaves the card. An agent that repeats its ask meanwhile is judged again, by
  what it says then.
- **What it does is never the operator's.** Each message to an agent begins by
  saying whose it is, a decision is settled by `assistant`, and the log has it
  as the assistant's, with why. What a surface shows of what it did comes from
  that log.
- **Some cards are never judged**: a prompt in the agent's terminal, since what
  answers one reaches the agent as the operator's own, a `check`, a merge asked
  for with something else, and a card made from a status.
- **A doubt leaves the card to the operator.** So does an assistant that is slow,
  fails, or says what it can't, and a card shown stays pressable all the while:
  whoever is first, the other's press is stale. One that failed is asked again,
  after longer and longer waits, up to 6 times. What it left it judges again only
  once it has other instructions or repos. An agent is asked back once, until something of its
  is answered or merged. A card it sent anything for, or may have, it leaves
  alone under any setting. It knows all this from the log of decisions.

## Card identity and hiding

A card's id is `<agent>:<turn>:<key>`. Everything that is kept of an agent, on
every side, is kept by its name, never by where it runs.

- The agent is `<pid>-<start>`, the process and when it started, which no other
  process of the machine ever has, so a new agent starts with a new card (D14).
  A session of a process that runs several is `<pid>-<start>-<session>`.
- A decision's card is `0-<id>:0:decision`. The rest of this section is of
  agents' cards.
- The turn is the report's turn when that is valid, and otherwise the status's
  ("The card decision"). The report's turn carries a `w` prefix, so the two
  never match.
- A turn's card has the key `turn`. A writer gives every turn end a number of
  its own, so the turn names the card, and the next turn end makes a new one. It
  also carries its *request*, `<agent>:w<request>`, the turn that first raised
  its asks, which the report's `request` says (the turn's own when absent), and
  a digest of its distinct asks, each run of whitespace one space. Status cards
  have neither.
- A status card's key is its kind, then what names what it shows. For a blocked
  card whose report's `prompt` is the prompt on the screen, that is the prompt's
  `id`, the harness's id of the tool call, whatever the card shows, so the same
  prompt asked again is a new card. Otherwise it is a short hash of what the
  card shows: its text, and for a blocked card with a picker, the picker's
  digest. A countdown on the screen counts for neither, nor does a draft in a
  picker's text box, so the card and its buttons stay the same while the number
  changes and the operator types, and once it stops.

An ask's key names it on its card: the `id` its writer gave it, or otherwise a
short hash of its kind, subject, text, options, command, head and method. An ask that repeats an
earlier ask's `id` keys on the hash, so no ask is lost. Identical asks are one
ask. A picker option's id carries its picker's digest, so that an answer never
reaches the question after the one it was meant for.

**A request** is asks an agent repeats with no word from the operator in
between, named by the turn that first raised them. When a task notification
starts a turn, the writer carries the asks the operator has not answered in the
report's `open`, and at the turn's end, asks that repeat them keep its
`request`; one function in `core/writer/` decides that, by the rule
`protocol/contract.md` states. Anything the operator says or presses ends it: a
turn they start, a message they type, a prompt, a dismissal of other asks, and a
press `act` refused as stale, which the record keeps. So does any doubt, such as
a turn whose start the writer did not see.

Dismissal lives in the agent's record, in one field. For a card with a request
it holds the request and the digest, `<request>:<digest>`, so a dismissal lasts
while the agent repeats the same asks, and the same request in other words shows
again. For any other card it holds the card's id. A card is hidden while that
value is its own. It goes with the record, so there is nothing to prune, and
each write is made under the agent's lock, so two presses at once cannot lose
one (D7).

**Names from crook 6.** crook 6 named an agent by its Herdr terminal's address,
and kept its report, its dismissal and the refused press in labels there. An
agent in Herdr with no record starts from those, in Herdr's definition, and
crook then removes them. One that is suspended just then starts from them too.
As long as the request that was carried over lasts, or until the agent's next
turn when there was none, its card also gives the id, request and agent it had
then, as `former`. The id of a refused report's card ends there before its
digest, which was of crook 6's own words, and a surface matches by what an id
begins with. A surface that holds a notification, a snooze or a known request
under those moves it to the new name, and alerts for nothing it had. An event
that names agents alone says nothing of one the app still holds under an
address.

**Alerts.** A card of a turn's asks alerts unless the operator knows its
request waits on them. Each surface keeps, for each agent, the request they
know of: set when it alerts for it, they see its card arrive, or they wake
its snooze; cleared when they act on its card there, at the touch, by any
press or a snooze. A card a snooze hides, or whose request a press
runs for, does not alert. On the phone a card that does not alert posts
silently, so the shade shows the current card; the mod posts no banner. A
status card alerts as before. The phone's shade holds what the operator has not
seen: a list read with the app in front takes away the notification of each card
on it, but for one whose press runs, and a card of a turn's asks on the last
list read does not notify again, nor does an event older than that list. A
status card may, since the agent may have stopped at the same prompt again. A
press made in the app that did not go through posts its card with why, when the
app is no longer in front to show it.

A snooze is the surface's own. A surface keeps the card's id, its agent, whether
it is a blocked card, and when the snooze ends, and leaves the card out of its
queue and its count until then. A snooze of a card with a request is of the
request, and holds over its repeats with the same end; one with no time limit
only over the same asks, by the digest. A snooze ends when its time is up, when
the operator wakes it, or when its agent has a card it does not cover: for a
request's, a card of another turn's asks, since a status card neither ends it
nor is hidden by it. A card that is only missing ends nothing, because `ls`
leaves out an agent it could not read, and in the app a `gone`, or a `current`
without the agent, only takes away the card a request's snooze holds; one whose
time is up with no card posts nothing, and the request's next card alerts. While
a blocked card is snoozed, a blocked card of the same agent whose screen could
not be read, which the list marks `unread`, is hidden too and ends nothing,
since it may be the same prompt. The Herdr mod keeps its snoozes in a value
Herdr keeps for it, and the app in its saved file.

## The press model

```bash
crook ls [--json]
crook act <item-id> <action-id> [--ask <key>] [--text <text>] [--answer <key>=<text>]... [--choose <key>=<option>]... [--tell-later]
crook tell <item-id> <text>
crook react <request>
crook assistant [on [<words>] [--merge <owner/repo>]... [--wait <duration>] | off]
crook serve
```

- **`ls`** computes every card from the records, the open decisions and the integrations each time
  it runs. It reads the facts about each subject, and composes each merge ask's
  command, all at the same time and within `FactsTimeout` (10 s). A subject it
  could not read in time gets a fact saying so, and `ls` still succeeds.
- **Each button is an action**, either navigate or effect. A surface runs a
  navigate action, such as Jump to a terminal or Open of a URL, itself. An
  effect action goes to `act`: Reply, Answer, a picker option, Dismiss, Merge,
  Exit agent and Close terminal. A press names the card, the action, and for an ask's button, that
  ask's `key`.
- **Dismiss is done once the record holds it**, and needs no integration.
- **An agent in no integration is answered through what listens, a hook or a
  window, and otherwise in its tmux pane.** Claude
  Code runs one beside the end of a turn, which wakes the agent with the
  operator's reply, and one as it shows a prompt, which gives it the answer
  while the terminal still shows the prompt (`core/inbox/handover.go`). The
  record says which hooks listen, a press leaves the answer there, and it is
  `ok` only once the hook took it, within 5 s; otherwise the answer is
  withdrawn. A hook listens for a day at most, and stops when the agent moves on
  or its harness ends. None listens for a subagent's prompt, which Claude Code
  would not show meanwhile, nor for a permission too long for the card to show
  whole. A notification that cuts one leaves out its answers. The turn a reply starts counts as the operator's.
- **An OpenCode window listens itself.** crook's plugin there opens a socket in
  the state folder, which only the operator's user can reach, and each report names it, so the record
  says that the window listens for a reply to the turn that ended, and for an
  answer to each prompt it left waiting, also a subagent's. A press sends the
  answer there (`core/inbox/window.go`). The plugin gives it to OpenCode only
  while the window still shows that turn's end or that prompt
  (`core/setup/opencode/answer.js`), and the press is `ok` only once OpenCode
  took it. A window that is closed, has moved on, or whose prompt was answered in the
  terminal first makes it an error that says it was not sent. One that does not
  say within 5 s, or that lost OpenCode's server meanwhile, makes it an error
  that says to look there first. A permission can be answered only when it is
  one of the shapes known to say all that it is for (`wholeOf` in
  `core/setup/opencode/follow.js`): the patch of an edit, or the input of the
  shell or read call that asks. Of any other, OpenCode gives only a part, such as
  the script that makes a tool call. The window doesn't listen for those, for
  one that the card would cut or that has characters which hide others, or for
  the input an MCP server asks for. OpenCode refuses all the permissions of one message
  together, so the press that refuses one of several says so.
- **An agent in a tmux pane is typed to there**, where nothing listens. Its
  hooks run with the pane's id and its server's socket in their environment, and
  the record keeps them. That is only where to look: the pane counts while the
  agent leads the foreground of its terminal, it takes input, and it doesn't
  share its keys with other panes. This is checked before each key and text, as
  the shell that an agent leaves behind would run what it gets, and once more
  between a text and its Enter, so that a shell which has just come back holds
  the text and does not run it. Only the moment between a check and its key is
  left. The pane is first taken out of copy mode, which would take the keys and
  have the text not marked as pasted. A draft in the agent's input box is sent
  with the reply. A Reply is refused while a prompt waits, by the record or on the
  screen, which it would answer. A press that answers a prompt is done once that has gone from
  the screen. A turn takes one reply, which the record keeps before it is typed.
  Nothing is sent while a program runs that was started in the agent since its
  turn ended, as an editor takes what is typed. The operator's assistant doesn't
  reply there, since it would send the operator's draft.
- **`act`** recomputes the pressed card first (`core/inbox/act.go`), and prints
  `"result":"stale"` without acting when the card, the ask, an answer's ask or
  the action is gone. A
  picker option's id carries its picker's digest, so a press on a picker the
  agent has since replaced is stale. `act` reads no facts, so only a Merge
  press waits on GitHub, in the merge. The mod gives a press as long as the
  server does.
- **Reply sends one message for all the answers given.** An answer is a text or,
  where the ask has options, one of them, which is sent as its label. With one
  ask on the card, the message is the answer as typed. With several, it starts with a line saying
  these are the operator's answers, then gives, for each answer, the whole text
  of its ask, quoted and marked as the agent's own, and the answer beneath it.
  An ask's options, subject and command are quoted with it when another ask on the card
  has the same text. Asks without an answer are left out, and a Reply with no
  answer is refused. Numbering the answers instead would need the agent to count
  its asks as the card does, which it may not: identical asks are one on the
  card.
- **Reply makes the merges that are ticked, and then sends its one message**
  ("The merge"). A ticked Merge is an ask's whole answer. A surface shows each
  as ticked until the operator takes the tick off or gives that ask another
  answer, labels its Send with how many it merges, and keeps no tick as
  something they filled in, since most are not theirs. The app keeps what they
  unticked with what they filled in. Enter in an answer box adds
  a line on every surface. In the mod, Cmd+Enter, or Ctrl+Enter on Linux,
  goes to the next ask without an answer or sends, but sends nothing while a
  merge is ticked. A surface older than ticks
  shows Merge as a button, which merges that one alone and tells the agent.
- **No command runs agent-written text.** Text an agent wrote reaches a command
  only as a merge ask's PR URL, head and method, each checked before any `gh`
  runs, the method against its three values and the others against their
  patterns, as are a commit and a method that a press carries, that same URL in
  what a Merge tells the agent, and as the asks that a Reply to several, or a
  Merge on a card with several, quotes back to the agent that wrote them, without the control characters but
  a new line and a tab. The label of an option that the operator chose for Reply
  goes to that agent too, without the same characters. An ask's own command is shown and copied, never run,
  as is the code in its text and in a card's context, and the core takes the same characters
  out of them all, since the operator pastes them into a terminal. Other text typed into a terminal is the operator's
  own, and a picker option's key is its number.
- **A picker option's press goes by whether a text box is open on the screen**,
  since an open box takes a number as text. With none open, it presses the
  option's number. With one open, a plain option's press first leaves it, with
  the harness's key for that, and the press of the option whose box it is
  presses no number. A typed option's text is sent only once the screen shows
  the same picker with that option's box open and empty. When the screen does
  not show what the press waits for within `redrawTimeout` (2 s), the press is
  an error and sends nothing more. That text is the only one sent to a blocked agent: Reply is
  left for `hc` to refuse there, since it would answer the agent's dialog. Two
  option presses in one process take turns, so the second goes by the screen
  the first left. Two `act` commands at once do not.
- **Answer fills in a prompt, and submits it.** It
  carries an answer for every ask: one of its options or a text, or, where the
  ask takes several answers, any of its options, a text, or both. It is
  refused, with no key pressed, while an ask has no answer, or one that does not
  fit it, by the check that Reply's answers get too. It first goes
  back to the first question, then answers each page: it empties a draft in
  the page's text box, which the harness would otherwise send beside a chosen
  option, and then presses the option's number or types the text in that box.
  On a page that takes several answers, it empties the draft too, presses the
  number of each option whose tick is not as the answer has it, types the text,
  and confirms on the page's button, which submits a prompt with one question.
  On the page that submits the prompt it submits. It reads the screen before
  each key, presses it only when the page is the one expected, and waits for
  the redraw within `redrawTimeout`. Any other page stops it with an error that
  names the questions answered and those not, and says the prompt was not
  submitted. The card stays, and another Answer starts again from the first
  question. Someone at the terminal can still move the prompt between a check
  and its key.
- **Exit agent ends the agent and leaves its terminal**, back at the shell that
  started it, with SIGTERM to the agent's process group, which needs no text
  typed past a draft. A harness that does not give the terminal back in order on
  SIGTERM has a quit key in its definition instead, as Codex has, pressed until
  it ends, and not once it works again. The press is done once its integration
  no longer reports the agent, which has no card then, or in no integration, once
  its process has ended. crook can press no key there, so a harness with a quit
  key has no Exit agent. Nor does a hook tell crook of a command that the
  operator runs in the agent itself, so there a press ends nothing, and says so,
  while something runs that the agent's processes started after its last turn
  ended, or when that can't be told. For anything older, the `done` ask is the
  agent's word that nothing runs. The check finds only what the agent's own processes
  start, so a harness has Exit agent there only once its definition says that it
  runs the operator's commands so, which OpenCode, with its server, does not.
  It asks for no confirmation, since the terminal stays.
- **Close terminal ends the agent's program and removes its terminal**, with
  `hc kill` and then `hc rm`. Nothing brings either back, so a surface runs
  it only once its button has been held down, and shows the hold filling up.
  In the app, a press that can't be held, TalkBack's or a keyboard's, is
  confirmed instead.
- **`serve`** answers `GET /v3/cards` with the last list it computed, without
  waiting on GitHub, and runs the press in a `POST /v3/act` as `act` does. It
  recomputes the list when a record changes or its process ends, when Herdr
  reports a change to an agent's status or turn or the end of a terminal, after
  every press, and soon after a recompute that failed, and at no other time:
  Herdr reports nothing when a prompt moves to its next question, and a prompt's
  card does not need it. When the last recompute failed, it answers an error
  rather than an old list, but an integration that can't be read fails none.
- **`serve` reads facts apart from the cards**: for a card that has just
  appeared, for every card when a request for the cards carries `fresh`, and
  after a Merge press for its pull request. A recompute keeps the facts it has,
  and a card is served without its facts until they are read, so GitHub never
  holds up a card. A `fresh` request is answered at once from what is known,
  and the next one has what was read. The app sends it on its first request
  after it comes to the front.
- **The list `serve` answers names the cards whose press it does not reflect
  yet**, as `pressed`: from a press's start until a recompute that began after
  the press ended has succeeded. The second after a Reply, a Merge or a picker option
  counts as part of the press, since the agent takes a moment to start its
  turn. A surface keeps those cards' buttons disabled.
- **A press that settles its card takes it off the surface it was made on.**
  Every effect action does. The app takes the
  card off at the touch, so that nothing moves after it, and the mod once the
  press is known to have gone through, without waiting for the next list. The
  card stays off until a list
  that reflects the press, and that list decides, also when it still has the
  card, since a prompt named by a digest has the same id when it is asked
  again. An older list does not bring the card back, since its buttons would
  send the answer twice. In the app, a list reflects the press when it was
  asked for after the press ended and does not name the card in `pressed`. In
  the mod, which has no `pressed`, it is a fetch begun after the press ended
  and after the second the server also allows the agent to start its turn,
  which the mod asks for itself. A press that was stale or failed leaves the
  card, or in the app brings it back, as one that got no reply does, with the
  reason and what was filled in.
- **A swipe in the app is its card's button.** A swiped Dismiss is pressed
  only once its offer to undo ends, so that an undo sends nothing, and the card
  stays off while it is held and while its press runs. A held dismiss whose
  screen goes before its offer ends is not sent, since it could no longer be
  undone, and its card comes back. A dismiss swipe on a card whose Dismiss is
  missing or off, at the swipe or when its offer ends, snoozes it instead,
  since a snooze reaches no machine, with no time limit: such a card may be
  stuck, so it stays in Snoozed until its agent moves on or the operator wakes
  it.
- **What a press that went through said shows once its card has left**, as a
  line laid over the bottom of the app's list and in the Herdr mod's strip: of
  the actions, Merge says something. In the app it waits while the keyboard is
  up, whose field it would cover. It goes by itself once it has been in view for 10 seconds, or when the operator
  dismisses it, since it holds nothing to lose.
- **What the operator filled in and did not get through stays until a press of
  it goes through or they dismiss it**, with the reason when a press of it was
  stale or failed: on its card while the card is listed, and, once the card has
  left, as a line showing the text to copy, in the mod's strip or beneath the
  app's cards, where the app announces it until it has been in view. A list not
  yet read leaves every card in place.
- **A press on `serve` runs to its end**, whether or not its client is still
  there, unless it hangs for minutes. Told to stop, the server takes no new press and finishes the running
  ones first.
- **`serve` answers only the operator's own apps.** It listens on localhost, and
  `tailscale serve` publishes it on the tailnet. A request needs all of: the
  operator's login in `Tailscale-User-Login`, which Tailscale sets and strips
  from what a caller on the tailnet sent; this machine's tailnet name as its `Host`; and a `Crook-Client`
  header, with any value. A web page in the operator's browser carries their
  login too, but cannot add the header without a permission the server gives
  only to the page of a peer, by the address this machine keeps it at: its web
  app reads and presses here. That gives a peer nothing new when it is signed in
  to Tailscale as the operator, as any program on it can send such a request. The
  web app's own files need no header, which a browser can't send when it opens a
  page. They hold nothing of the operator's, may not be framed, and let the
  browser run no script but theirs. They may send requests to any https address,
  so that a peer added while the page is open can be read; which pages may read a
  machine is that machine's own decision, as above. A program on the agents' own machine can reach the localhost port and
  forge all three, so every local user and process is trusted. Four requests
  are the exception. `POST /v3/peer/presence` comes from a peer's server,
  which has neither the login nor this machine's name: it is taken only when
  signed by that peer's key, as this machine keeps it. So is `POST
  /v3/peer/assistant`, whose answer the peer takes only when this machine signed
  it for that request, as it may turn the assistant on. And `POST /v3/peer/introduce` and `POST /v3/peer/confirm`
  come from another machine's `crook peer add`, which has neither the login
  nor this machine's name. The secret of this machine's open invite
  authorizes them, within its 10 minutes, and once the introduce has bound
  the invite to a machine, only that machine, with a confirm signed by its
  key, can complete it: an invite completes once, for one machine. Tailscale is then the path between the
  servers, not what trusts them.

What `ls` prints and `act` returns are `protocol/item-list.schema.json` and
`protocol/act-result.schema.json`. `serve` answers in the same two forms, a
request it refuses or fails included, and takes a press as
`protocol/act-request.schema.json`. It answers a registration it took as
`protocol/register-result.schema.json`. A browser's registration is
`protocol/web-register-request.schema.json`, and the web app's machines are
`protocol/machine-list.schema.json`. A reaction is
`protocol/react-request.schema.json`. An introduction is
`protocol/peer-introduce-request.schema.json`, answered as
`protocol/peer-introduce-result.schema.json`, and its confirm
`protocol/peer-confirm-request.schema.json`, with the invite and the
handshake of `protocol/peer-invite.md`. A peer's presence report is
`protocol/peer-presence-request.schema.json`, and its setting of the assistant
`protocol/peer-assistant-request.schema.json`, answered as
`protocol/peer-assistant-result.schema.json`.

## The merge

The core composes and makes the merge of a pull request itself
(`core/github/merge.go`), from GitHub's state, and runs no workflow's code. The
writer decides that the operator should merge, and may decide which commit and
by which method: the ask's `head` and `method`. The core decides the rest.

- **The commit** is the ask's head when it names one, and otherwise the PR's
  own head when the card's command was composed, which a `commit` fact says.
- **The method** is the ask's `method` when it names one. Otherwise it is
  chosen once, when the card's command is composed: the operator's own on
  GitHub, `viewerDefaultMergeMethod`, which is the one they last used in the
  repo or else the repo's default, when it is allowed, and otherwise the first
  allowed of squash, merge and rebase. A `method` fact says which, also where
  there is no command to show it.
- **The allowed methods** are those the repo's settings allow, less every one
  that a rule on the PR's base branch forbids: a `pull_request` rule with
  allowed methods, a `merge_queue` rule, which merges by its own method
  whatever `gh` is given, a `required_linear_history` rule, which forbids
  `merge`, and classic branch protection's linear history, as it holds for the operator.
  Once the PR is no longer open, only the repo's settings count, since its base
  branch may be gone.
- **Merge's id carries what the ask leaves open.** The core keeps nothing of
  what a list said, so the button does: its id is `merge` when the ask names
  both a head and a method, and otherwise goes on with the commit, the method or
  both, as in `merge-<sha>-squash`, as a picker option's id carries its picker's
  digest. A press so merges the commit its card showed and no later one, by the
  method composed then, also when the operator's own has changed since, and a
  press that carries what its ask names is stale. Until the PR is read, an ask
  that leaves either open has no Merge, so a phone's notification, sent before
  the read, has none either, nor one for a tick, which would leave the others.
- **The form** comes from one read of the PR and one of what its repo and base
  branch allow, in this order: `none` with the PR's state, `merged` or `closed`, as the
  reason when it is no longer open, since that is final whatever its head;
  `none` with `head-moved` when the PR's head is not the commit; `none` with
  `method-not-allowed` when the method is not an allowed one; `plain` when
  GitHub says it is clean, has hooks or is unstable;
  `auto`, or `after-checks` where the repo has no auto-merge, when it is
  blocked only on checks running or not yet reported; and otherwise `none`,
  with the block's cause or GitHub's status as the reason. A caller without push
  access can merge nothing, so theirs is a failed read, and a failed read of the
  settings or of any rule is a failed composition.
- **The base** is the one the PR names, whichever branch that is: a `base`
  fact shows it, and the result of a merge that went through names it.
- **The command** is `gh pr merge` with the method, `--match-head-commit` and
  the commit, and `--auto` for `auto`. Whether the merged branch is deleted is the repo's
  setting alone. A merge ask shows it, composed when `ls` runs, in place of the
  ask's own `command`. A `none` form shows its reason as a `merge` fact, with
  no command, and so does a composition that fails or runs out of time, with
  its error.
- **A Merge press** reads it all again, waiting up to 30 seconds for a merge
  status GitHub is still computing, and runs the command under the operator's
  own `gh` login only at `plain` or `auto`. Otherwise it merges nothing, and
  its result gives the form and reason. GitHub refuses the merge if the head
  moved after the read. Merge does not check the review: the ask is the
  approval, and the commit is the one the agent judged ready or the card
  showed.
- **What came of it is what GitHub says after the command**, however `gh`
  ended, in one more read of the PR: merged, when it is; not merged, with
  `gh`'s error, when `gh` failed; auto-merge on, at `auto`; and otherwise only
  accepted, as when a merge queue took it, or when that read failed or took
  over 15 seconds. A `gh` and
  a read that both failed leave it unknown, which is an error. A PR that was
  merged before the press is already merged.
- **A merge that went through is the operator's answer to its ask.** `act` sends
  it to the agent as Reply sends an answer, in crook's own words with the PR's
  URL, which say "merged" only when GitHub does: also for a PR already merged,
  whose merge the agent may not know of. It goes to the agent that asked,
  whatever its card is by then, since a merge can outlast the card; when that
  agent has gone, there is no one to tell. When nothing can send to the agent,
  as in no integration with nothing that listens, the result is `ok` all the same, since pressing again
  would not help, and its message says that the agent was not told. Without
  `--tell-later`, below, the result is `ok` only once the agent is told: a send
  that fails is an error that says the PR merged and the agent was not told, and
  pressing Merge again tells it, except for a PR in a merge queue, which GitHub
  refuses to merge twice, where Reply does. A merge that did not go through, or
  is unknown, tells the agent nothing.
- **Several merges are made one after the other, in the card's order**, and the
  first that GitHub refuses, or that can't be confirmed, is the last one tried.
  One that GitHub merges later, by auto-merge or a merge queue, stops none:
  where the order matters, the operator makes the merges separately.
  Nor does one start later than 2 minutes after the press, and one after the
  first is given up on at 3, so that what came of them is told in time. The agent hears of all of them in one message, with the
  operator's other answers: merged, not merged, unknown, not tried and why, or
  for a merge ask with no answer, that the operator did not
  merge it from the card. The
  operator reads a line for each. When the first does not go through, nothing is
  sent, the other answers included, and the card stays. A tick that is stale
  stops the press before any merge.
- **The mod shows what came of a merge before the agent is told**, since `hc
  send` waits for a draft in the agent's terminal, which can take a minute or
  more. It presses with `--tell-later`, which an action that takes it says as
  `tellLater`: `act` then returns once the merge is made, with what the agent
  has yet to be told as `untold`, and `crook tell` sends that by the same rule,
  also when the panel has closed. The card stays off while `tell` runs. Only
  when `tell` fails does the operator hear of it: the card comes back, saying
  what came of the merge and that the agent may not have been told. If the mod
  stops in between, the card comes back too, and Merge again tells the agent.
  The app presses without `--tell-later`: the server tells the agent whether or
  not the phone is still there.
- **crook does not notice** a merge made elsewhere, or the later landing of one
  GitHub only accepted.

## Harnesses

Two parts know harnesses, each by definitions of its own: the core, for what a
harness draws and which keys it takes, and the writer, for what it sends its
hooks. Neither reads the other's.

In the core, a harness is an interface with a definition for each it knows
(`core/inbox/harness.go`). Shared code is written once and asks the definition
for what differs; a definition that gives no answer of its own gets the
default, and no shared code compares a harness's name. One function chooses
the definition by the app that the agent's status names.

- **The core's definition holds** how the harness draws a picker, if the core reads it;
  whether Send can fill in each question of a prompt; how it reads a page of a
  prompt; and the keys that fill one in. The default
  reads no picker and fills in no question. Claude Code's
  (`core/inbox/claude_code.go`) and Antigravity CLI's
  (`core/inbox/antigravity.go`) fill in every question. Claude Code's reads a
  prompt with a question that takes several answers only as the versions draw it
  whose keys a live run has shown to work, so an older one's card is made from
  the screen.
- **The core's shared code holds** the card decision, when a report's `prompt`
  counts, the card made from it, and the order of the steps that fill a prompt
  in.
- **A writer's definition** (`core/writer/harness.go`) holds the harness's
  command, the hooks that run `crook hook`, how to read what each sends (which
  moment of a turn or session it is, and whether it is a subagent's), how it
  tells a session with no operator, how to read from its transcript what the
  agent said, where crook does, how a hook has the agent go on with its turn and answers a prompt, where it can, whether crook must watch its prompts and how it shows that one was answered, the form
  in which a session-start hook hands the agent the instruction and the operator
  a notice, and, for a harness that can run every session's hooks in one process
  shared between them and in no terminal, how to start a session that runs its
  own. Shared code holds the turn numbers, the closing line's grammar, the
  agent's process, which sessions crook serves, the report, an agent's title
  where the harness gives none, and the notice that a new session in such a
  shared process gets no cards. Where the harness takes its hooks from is
  setup's (`core/setup/hooks.go`).
- **OpenCode runs its hooks in no process of the agent's terminal**, so crook
  has a plugin in each of its windows (`core/setup/opencode/`) that runs `crook hook` for the root session the window shows, and for the prompts left waiting there and in its subagents' sessions, and that takes the operator's answers for it ("The press model"). One function reads the session's
  state from its transcript, whatever changed it: a turn, an undo, or the
  operator's move to another session. It decides nothing about asks or the
  report. The plugin's part in OpenCode's shared server only gives the agents
  the instruction, which needs no terminal and must be in a session's first
  request.
- **Adding a harness** to the core takes a definition, whose picker reader is
  tested against screens recorded from it, and its entry in the function that
  chooses one. Adding it to the writer takes a definition there, tested on hook
  input recorded from it, and its hooks file, or plugin, in setup. The surfaces know no
  harness.

## Principles

Each principle keeps its number for good: departures and PRs cite them, so a
retired one leaves a gap.

- **P1. A card is a next step an agent declared, through the contract, for a
  turn its writer says has ended, or a decision it raised, which has a card
  until it is settled. While the operator's assistant is on, one that it may act
  on is shown once it leaves it, or a time the operator sets is up.** Only the agent knows whether its turn needs
  the operator, and its status cannot tell an agent that stopped from one
  waiting on its own background work (D1). A decision need not stop the agent,
  and may outlive it, so it can't share the agent's one card ([operator's
  sign-off](https://github.com/dbaggott/crook/pull/159)). The assistant spares
  the operator only what it settles before they see it ([operator's
  sign-off](https://github.com/dbaggott/crook/issues/263)).
- **P2. Its status makes a card only where the agent cannot declare: blocked at
  a prompt, failed, or stopped after a turn without the contract.** A blocked or
  failed agent needs the operator whatever its report says, so blocked and error
  override the report, except a `limited` ask the writer declared for the failed
  turn: only the writer knows a failure was the usage limit (D1, D4, [operator's
  sign-off](https://github.com/dbaggott/crook/issues/21#issuecomment-7874795999)).
- **P3. An ended turn with no asks gets no card, whatever its status.** Its
  agent's open decisions keep theirs. A main
  session ends turns to wait on its subagents, and only its writer can say it
  owes nothing then (D3).
- **P4. The contract is the interface, and the core knows nothing of any writer
  or workflow.** Any agent that writes the contract works with the inbox, and
  what a press does depends on the subject, not on who asked (D2, D10).
- **P5. Card text never comes from parsing the screen. The screen is read only
  for picker buttons, and to tell which labelled prompt it shows.** A per-harness screen grammar breaks whenever its harness
  changes its look, and the agent's own declaration is exact (D5).
- **P6. One function decides an agent's cards, and one builds every card's
  buttons.** "Does this agent get a card" decided in several places is how the
  card logic grew by patches (D13); one table can be tested row by row.
- **P7. A card made from a turn's asks is named by its turn, a decision's by the
  decision, and any other card by what it shows, never by its position.** A writer numbers every turn end,
  and a dismissal must never land on a card the operator has not seen (D6,
  [304-D20](https://github.com/dbaggott/dnbg-plugins/issues/304#issuecomment-7754546998)).
- **P8. A dismissal lasts while its agent repeats the same asks unanswered,
  and a snooze until its time is up, the operator wakes it, or its agent asks
  something else.** An ask re-raised after the operator's word is still
  needed, the same asks repeated after the agent's own background work are
  not, and a snooze is the operator choosing a time on the surface where they
  pressed it (D7, D12,
  [304-D22](https://github.com/dbaggott/dnbg-plugins/issues/304#issuecomment-7754786423),
  [crook 83](https://github.com/dbaggott/crook/issues/83)).
- **P9. Dismissal lives in the agent's record, holding what names the one
  dismissed card, its request and digest or else its id; a snooze lives on its
  surface. Dismissing a decision settles it.** The record goes with its agent, so nothing piles up (D8,
  [304-D22](https://github.com/dbaggott/dnbg-plugins/issues/304#issuecomment-7754786423)).
  The log of decisions outlives its agents, since looking back is its use.
- **P10. Merge runs no agent-written text, and merges one commit by one
  method: the core composes the merge itself, taking from the ask only the PR
  URL and, when it names them, the head and the method, the first two checked
  against their patterns and the method against its three values, and pins what
  the ask leaves open to the head and the method the card was read at; the card shows the command composed when it is listed, and Merge is
  offered whatever the state of the pull request.** An agent's command can be
  hours stale or carry injected content, what the operator reads should be
  what runs, and the merge refuses a merge that does not work now (D9,
  [304-D18](https://github.com/dbaggott/dnbg-plugins/issues/304#issuecomment-7754532613),
  [operator's sign-off](https://github.com/dbaggott/crook/issues/120)).
- **P11. Each fact has one home, and every other document links to it.** The
  contract's rules live in `protocol/`; the decision table, card identity and
  hiding, the press model and the merge live here. A copy that
  drifts is a document agents are told to follow (D13).
- **P12. crook asks agents only to say whether they need the operator. How they
  put it, and how the operator works, is theirs: crook reads what it is given,
  offers what it can, and the operator decides.** An agent follows no format
  every time, and the operator's own plugins and workflows have a say in it. So
  a missing detail, such as a merge's commit, is crook's to find or to show as
  missing, never a reason to offer less. A detail that is given is kept to, and
  crook acts on no guess: an ask that names two pull requests, and could mean
  either, gets no Merge. One that names a single pull request and says "merge"
  gets it however it is put, even to hold the merge, since a missing button costs
  the operator more than one to leave alone.
- **P13. crook stands on its own. Herdr and whatever else agents run in are
  integrations: each adds what it knows and can do, none decides a card, and a
  card offers only what can be carried out.** What an agent asks of the operator
  does not depend on what draws its terminal ([operator's
  sign-off](https://github.com/dbaggott/crook/issues/146)).

## Departures

Where the code does not yet follow a principle, each with the issue that
removes it, or why none can:

- **P2**: a prompt that waits in an agent in no integration makes no card where
  the harness gives crook no sign of it, which
  [`docs/harnesses.md`](docs/harnesses.md) lists. Only the harness can change
  that.
