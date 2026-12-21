package app.dnbg.crook

// How the cards are worded and answered, following
// surfaces/herdr-mod/inbox.js, so that a card reads the same on
// both surfaces.

/** Names a card across machines: two can both have a terminal `t2`. */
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

/** Every machine's cards as one queue, in the machines' order and then their lists'. */
fun queue(machines: List<Machine>, now: Long): List<Card> = machines.flatMap { machine ->
    machine.shown(now).map(machine::card)
}

private fun Machine.card(item: Item): Card =
    Card(Key(host, item.id), item, pressable(item), presses[item.id], drafts(item.id))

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

/** Whether the card's asks have options to choose from, and need an answer each. */
fun takesChoices(item: Item): Boolean = sendOf(item)?.input == "choices"

/** Whether Send can send [answers] on [item]: a prompt takes all of them at once. */
fun canSend(item: Item, answers: List<Answer>): Boolean =
    answers.size >= (if (takesChoices(item)) item.asks.size else 1)

/** What is filled in on [item], an answer for each ask that has one, from the options [chosen] and the [texts] typed, by ask key. */
fun filledIn(item: Item, chosen: Map<String, String>, texts: Map<String, String>): List<Answer> = item.asks.mapNotNull { ask ->
    val option = chosen[ask.key]
    val text = texts[ask.key].orEmpty()
    when {
        option != null -> Answer(ask.key, option = option)
        text.isNotBlank() -> Answer(ask.key, text = text)
        else -> null
    }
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

fun agentTitle(agent: Agent): String = agent.title.ifEmpty { agent.address }

/** The machine's own name, without the tailnet's. */
fun machineName(host: String): String = host.substringBefore('.')

/** Where an agent runs, its machine included. */
fun placeLine(host: String, agent: Agent): String = placeLine(host, agent.title, agent.where)

fun placeLine(host: String, title: String, where: String): String =
    listOf(whereLine(title, where), machineName(host)).filter { it.isNotEmpty() }.joinToString(" · ")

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
