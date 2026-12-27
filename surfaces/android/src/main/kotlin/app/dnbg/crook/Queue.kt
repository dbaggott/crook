package app.dnbg.crook

// How the cards are worded and answered, following
// surfaces/herdr-mod/inbox.js, so that a card reads the same on
// both surfaces.

/** Names a card across machines: two can both have a process 200. */
data class Key(val host: String, val id: String)

/** One agent's card, as the queue shows it. */
data class Card(
    val key: Key,
    val item: Item,
    val enabled: Boolean,
    /** The last press on the card. */
    val press: Press?,
    /** What the operator filled in on it and has not sent. */
    val drafts: List<Unsent>,
)

/**
 * How much a card needs of the operator, most first: the surface groups the
 * core's kinds into these.
 */
enum class Category(val label: String) {
    /** The agent can't go on until the operator answers. */
    WAITING("Waiting on you"),
    /** The agent's turn ended without saying what it needs. */
    UNKNOWN("Stopped"),
    /** The agent stopped at the account's usage limit, and needs time or another account. */
    LIMITED("Usage limit"),
    /** The work is ready to wrap up: a merge, or a finished task's terminal to close. */
    DONE("Done"),
}

/** The category of a card: the most urgent of its asks'. A kind the app does not know waits on the operator. */
fun categoryOf(card: Item): Category = card.asks.minOfOrNull { ask ->
    when (ask.kind) {
        "stopped" -> Category.UNKNOWN
        "limited" -> Category.LIMITED
        "merge", "done" -> Category.DONE
        else -> Category.WAITING
    }
} ?: Category.WAITING

/** Every machine's cards as one queue, in the order that inbox.js's toCards has: the machines by name, and then the agents by address or else name. */
fun queue(machines: List<Machine>, now: Long): List<Card> = machines.sortedWith(compareBy(NATURAL) { it.host }).flatMap { machine ->
    machine.shown(now).sortedWith(compareBy(NATURAL) { it.agent.address ?: it.agent.name }).map(machine::card)
}

private val RUNS = Regex("[0-9]+|[^0-9]+")

/** Compares texts with their runs of digits as numbers, so that `t2` comes before `t12`. */
private val NATURAL = Comparator<String> { a, b ->
    val x = RUNS.findAll(a).map { it.value }.toList()
    val y = RUNS.findAll(b).map { it.value }.toList()
    x.zip(y).firstNotNullOfOrNull { (p, q) ->
        val numbers = if (p[0] in '0'..'9' && q[0] in '0'..'9') p.toBigInteger().compareTo(q.toBigInteger()) else 0
        (if (numbers != 0) numbers else p.compareTo(q)).takeIf { it != 0 }
    } ?: x.size.compareTo(y.size)
}

private fun Machine.card(item: Item): Card =
    Card(Key(host, item.id), item, pressable(item), presses[item.id], drafts(item.id))

/** An agent across machines: two can both have a process 200. */
data class AgentKey(val host: String, val name: String)

val Card.agent: AgentKey get() = AgentKey(key.host, item.agent.key)

/**
 * One agent's place in the list. [height] is the least room it takes, in
 * pixels: that of the card that last left it, until the list closes up, so
 * that a shorter card after it moves nothing beneath.
 */
sealed interface Slot {
    val agent: AgentKey
    val height: Int

    /** The card in it, or null for an empty slot. */
    val card: Card?

    /** Showing its agent's [card]. */
    data class Showing(override val agent: AgentKey, override val card: Card, override val height: Int = 0) : Slot

    /** Waiting for its agent's next card: the last one went without the operator acting on it here. */
    data class Empty(override val agent: AgentKey, override val height: Int) : Slot {
        override val card: Card? get() = null
    }

    /** Taking no room but keeping its place, while an Undo of [card] is on offer. */
    data class Away(override val agent: AgentKey, override val card: Card, override val height: Int = 0) : Slot
}

/**
 * The slots that follow [slots] once the cards [shown], in the queue's order,
 * those [away] while an Undo of them is on offer, and those [taken] off the
 * list by the operator acting on them here, are as they are now. [heights]
 * are the cards' heights as last drawn.
 *
 * An agent keeps its slot while it has a card, and its next card takes it. A
 * slot goes with a card that was taken, and a put-away one once its card is
 * neither away nor shown; one whose card went by itself is left empty, for
 * that agent's next card alone. A new agent's slot goes at the end, and when
 * no card is left, no empty slot stays.
 */
fun arrange(slots: List<Slot>, shown: List<Card>, away: List<Card>, taken: Set<Key>, heights: Map<Key, Int>): List<Slot> {
    val showing = shown.associateBy { it.agent }
    val putAway = away.associateBy { it.agent }
    // The room a slot keeps once its card, if any, has left it.
    fun after(slot: Slot) = maxOf(slot.height, slot.card?.let { heights[it.key] } ?: 0)
    val kept = slots.mapNotNull { slot ->
        val next = showing[slot.agent]
        val held = putAway[slot.agent]
        when {
            next != null -> Slot.Showing(slot.agent, next, if (next.key == slot.card?.key) slot.height else after(slot))
            held != null -> Slot.Away(slot.agent, held, slot.height)
            slot is Slot.Showing && slot.card.key !in taken -> Slot.Empty(slot.agent, after(slot))
            slot is Slot.Empty -> slot
            else -> null
        }
    }
    val placed = kept.map { it.agent }.toSet()
    val arrived = shown.filter { it.agent !in placed }.map { Slot.Showing(it.agent, it) } +
        away.filter { it.agent !in placed && it.agent !in showing }.map { Slot.Away(it.agent, it) }
    val all = kept + arrived
    return if (all.none { it is Slot.Showing }) all.filterIsInstance<Slot.Away>() else all
}

/** Whether [card] is back after a press of the operator's that took it off the list: it is to be seen again. */
fun cameBack(card: Card): Boolean = card.press?.let { it.outcome != null } == true

/** A card a snooze keeps out of the queue, and when the snooze, named by [snooze], ends. */
data class Snoozed(val card: Card, val snooze: String, val until: Long)

/** Every machine's snoozed cards, soonest back first. */
fun snoozed(machines: List<Machine>, now: Long): List<Snoozed> = machines.flatMap { machine ->
    machine.snoozed(now).map { (item, snooze) ->
        Snoozed(machine.card(item), snooze.id, snooze.until)
    }
}.sortedBy { it.until }

/** The card's button that sends what the operator filled in, or null. */
fun sendOf(item: Item): Action? = item.actions.find { it.input == "answers" || it.input == "choices" }

/** Whether Send needs an answer to every ask of the card, as a prompt does. */
fun needsAll(item: Item): Boolean = sendOf(item)?.input == "choices"

/** The action of [ask] that the card's Send carries out while it is ticked, or null. */
fun tickOf(item: Item, ask: Ask): Action? = ask.actions.find { it.tick && sendOf(item) != null }

/** The keys of the asks of [item] whose action Send could carry out and [answers] leave unticked. */
fun untickedIn(item: Item, answers: List<Answer>): List<String> =
    item.asks.filter { ask -> tickOf(item, ask) != null && answers.none { it.ask == ask.key && it.action != null } }.map { it.key }

/** What Send says it does with [answers]: the merges ticked, and whether it sends anything else. */
fun sendLabel(answers: List<Answer>): String {
    val ticks = answers.count { it.action != null }
    return if (ticks == 0) "Send" else "Merge $ticks${if (answers.size > ticks) " and send" else ""}"
}

/** Whether Send can send [answers] on [item]. */
fun canSend(item: Item, answers: List<Answer>): Boolean =
    answers.size >= (if (needsAll(item)) item.asks.size else 1)

/**
 * What is filled in on [item], an answer for each ask that has one, from the
 * labels of the options [chosen] and the [texts] typed, by ask key, and the
 * keys of the asks whose tick the operator took off, [unticked]. An ask that
 * takes one answer has its choice before its text, and either before its tick.
 */
fun filledIn(item: Item, chosen: Map<String, List<String>>, texts: Map<String, String>, unticked: Collection<String> = emptySet()): List<Answer> = item.asks.mapNotNull { ask ->
    val options = chosen[ask.key].orEmpty()
    val tick = tickOf(item, ask)
    if (tick != null && ask.key !in unticked && options.isEmpty() && texts[ask.key].isNullOrBlank()) return@mapNotNull Answer(ask.key, action = tick.id)
    val text = texts[ask.key]?.takeIf { it.isNotBlank() && (ask.multiSelect || options.isEmpty()) }
    if (options.isEmpty() && text == null) null else Answer(ask.key, text, options)
}

/** The text of an ask's box, which holds [text], once the suggestion [reply] is pressed: that, or nothing when it was picked already. */
fun pickSuggestion(text: String, reply: String): String = if (text == reply) "" else reply

/**
 * The options [chosen] for [ask], by label, once the option [label] is pressed:
 * it is taken back when it was chosen, and otherwise chosen, beside the others,
 * in the ask's order, where the ask takes several, or in their place.
 */
fun chooseOption(ask: Ask, chosen: List<String>, label: String): List<String> = when {
    label in chosen -> chosen - label
    !ask.multiSelect -> listOf(label)
    else -> ask.options.map { it.label }.filter { it == label || it in chosen }
}

enum class Weight { PRIMARY, PLAIN }

/** Whether an action is Merge, whose id goes on with the commit when the agent named none. */
fun isMerge(action: Action): Boolean = action.id == "merge" || action.id.startsWith("merge-")

/** Merge, the one press that changes the world, is solid. */
fun actionWeight(action: Action): Weight = if (isMerge(action)) Weight.PRIMARY else Weight.PLAIN

/** Merge first, then the others in the server's order. */
fun orderActions(actions: List<Action>): List<Action> = actions.sortedBy { actionWeight(it) }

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
fun whereLine(title: String, where: String): String {
    val cut = where.lastIndexOf(" / ")
    if (cut < 0 || where.substring(0, cut) != title) return where
    val tab = where.substring(cut + 3)
    return if (tab.isNotEmpty() && tab.all { it in '0'..'9' }) "tab $tab" else tab
}

/** What an agent is called: its title, or else the place it runs in, or its folder's name. */
fun agentTitle(agent: Agent): String =
    agent.title.ifEmpty { agent.address ?: agent.folder?.trimEnd('/')?.substringAfterLast('/')?.ifEmpty { null } ?: agent.key }

/** The machine's own name, without the tailnet's. */
fun machineName(host: String): String = host.substringBefore('.')

/** Where an agent runs: its integration's place, or else its folder, or nothing when neither is known. */
fun whereLine(agent: Agent): String = whereLine(agent.title, agent.where).ifEmpty { agent.folder.orEmpty() }

/** Where an agent runs, its machine included. */
fun placeLine(host: String, agent: Agent): String =
    listOf(whereLine(agent), machineName(host)).filter { it.isNotEmpty() }.joinToString(" · ")

/** Why a press did nothing, or null when it did something, may have, or still runs. */
fun undoneText(outcome: Outcome?): String? = when (outcome) {
    Outcome.Stale -> "nothing was done, because the card had changed"
    is Outcome.Failed -> outcome.message
    is Outcome.Done, is Outcome.Lost, null -> null
}

/** What came of a press of the button [label], or, without an [outcome], that it runs. */
fun pressText(label: String, outcome: Outcome?): String = when (outcome) {
    null -> "$label: running…"
    is Outcome.Done -> outcome.message ?: "$label: done"
    Outcome.Stale, is Outcome.Failed -> "$label: ${undoneText(outcome)}"
    is Outcome.Lost -> "$label: no answer (${outcome.reason})."
}
