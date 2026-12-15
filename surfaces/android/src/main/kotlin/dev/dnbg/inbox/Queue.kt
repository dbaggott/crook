package dev.dnbg.inbox

// How the cards are grouped and worded, following
// dnbg-inbox/surfaces/herdr-mod/inbox.js, so that a card reads the same on
// both surfaces.

/** Names a card or an agent across machines: two can both have a terminal `t2`. */
data class Key(val host: String, val id: String)

/** One agent's cards under its own buttons. */
data class Group(
    val key: Key,
    val agent: Agent,
    val cards: List<Card>,
    val actions: List<Action>,
    /** The card an agent action is pressed on: any of the agent's does. */
    val actionItem: Item,
    val enabled: Boolean,
    val press: Press?,
    val drafts: List<Unsent>,
)

data class Card(
    val key: Key,
    val item: Item,
    val actions: List<Action>,
    val enabled: Boolean,
    val press: Press?,
    val drafts: List<Unsent>,
)

/** Every machine's cards as one queue, in the machines' order and then their lists'. */
fun queue(machines: List<Machine>): List<Group> = machines.flatMap { machine ->
    machine.items.groupBy { it.agent.address }.map { (address, items) ->
        val pressable = items.firstOrNull(machine::pressable)
        Group(
            key = Key(machine.host, address),
            agent = items.first().agent,
            cards = items.map { item ->
                Card(
                    key = Key(machine.host, item.id),
                    item = item,
                    actions = orderActions(item.actions.filter { it.scope == "item" }),
                    enabled = machine.pressable(item),
                    press = machine.presses[item.id],
                    drafts = machine.drafts(item.id),
                )
            },
            actions = orderActions(items.first().actions.filter { it.scope == "agent" }),
            actionItem = pressable ?: items.first(),
            enabled = pressable != null,
            press = machine.presses[address],
            drafts = machine.drafts(address),
        )
    }
}

enum class Weight { PRIMARY, PLAIN, QUIET }

// The actions that only put the card away, in the order they are drawn.
private val QUIET = listOf("snooze", "dismiss")

/** Merge, the one press that changes the world, is solid; those that only put the card away are quiet. */
fun actionWeight(action: Action): Weight = when (action.id) {
    "merge" -> Weight.PRIMARY
    in QUIET -> Weight.QUIET
    else -> Weight.PLAIN
}

fun orderActions(actions: List<Action>): List<Action> =
    actions.sortedWith(compareBy({ actionWeight(it) }, { QUIET.indexOf(it.id) }))

/** A card's Open, drawn as its subject's reference rather than as a button. */
fun openAction(actions: List<Action>): Action? = actions.find { it.id == "open" && it.kind == "navigate" }

private val GITHUB = Regex("""^https://github\.com/([^/]+/[^/]+)/(?:pull|issues)/(\d+)(?:[/?#]\S*)?$""")

/** A GitHub pull request or issue as `owner/repo #n`, and any other URL as itself. */
fun subjectRef(url: String): String =
    GITHUB.find(url)?.destructured?.let { (repo, number) -> "$repo #$number" } ?: url

/** The subject's reference and the issues it closes, by number alone when they are in its repository. */
fun subjectLine(subject: Subject): String {
    val ref = subjectRef(subject.url)
    val closes = subject.facts.find { it.name == "closes" }?.value
    if (closes.isNullOrEmpty() || closes == "none") return ref
    val repo = ref.replace(Regex(""" #\d+$"""), "")
    val issues = closes.split(", ").map { subjectRef(it).removePrefix("$repo ") }
    return "$ref · closes ${issues.joinToString(", ")}"
}

/** Herdr's `space / tab`, without the space when it only repeats the agent's title. */
fun whereLine(agent: Agent): String {
    val cut = agent.where.lastIndexOf(" / ")
    if (cut < 0 || agent.where.substring(0, cut) != agent.title) return agent.where
    val tab = agent.where.substring(cut + 3)
    return if (tab.isNotEmpty() && tab.all { it in '0'..'9' }) "tab $tab" else tab
}

fun agentTitle(agent: Agent): String = agent.title.ifEmpty { agent.address }

/** The machine's own name, without the tailnet's. */
fun machineName(host: String): String = host.substringBefore('.')

/** Where an agent runs, its machine included. */
fun placeLine(host: String, agent: Agent): String =
    listOf(whereLine(agent), machineName(host)).filter { it.isNotEmpty() }.joinToString(" · ")

/** Why a press did nothing, or null when it did something, may have, or still runs. */
fun undoneText(outcome: Outcome?): String? = when (outcome) {
    Outcome.Stale -> "nothing was done, because the card had changed"
    is Outcome.Failed -> outcome.message
    is Outcome.Done, is Outcome.Lost, null -> null
}
