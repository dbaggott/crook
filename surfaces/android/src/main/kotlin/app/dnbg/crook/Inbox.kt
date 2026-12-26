package app.dnbg.crook

import java.io.IOException
import java.time.Instant
import java.time.ZoneId
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.combine
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.Serializable
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** Whether the app is in touch with a machine. Only the cards of a [Reachable] one can be pressed. */
sealed interface Link {
    /** No answer yet since the app came to the front, or since a read failed that is being tried again. */
    data object Waiting : Link
    data object Reachable : Link
    /** [fault] says whether the machine answered, so that it is up, but not with its cards. [crookVersion] is of the crook on it, when the answer said. */
    data class Failed(val reason: String, val fault: Fault = Fault.UNKNOWN, val crookVersion: String? = null) : Link {
        val answered: Boolean get() = fault.answered
    }
}

/** A press the operator made, and what came of it. */
data class Press(
    val number: Long,
    val item: Item,
    /** The ask whose button it is, or null for a button of the card. */
    val ask: Ask?,
    val action: Action,
    val input: Input = Input(),
    /** Null while the press runs. */
    val outcome: Outcome? = null,
    /** Whether a list has arrived that reflects the press. */
    val settled: Boolean = false,
) {
    /**
     * Whether its card is off the list: from the touch, until the press comes
     * to nothing or a list that reflects it decides about the card.
     */
    val takesCard: Boolean get() = outcome == null || outcome is Outcome.Done && !settled
}

/** An answer to one ask, with the ask's text, so that it can be read once the card has left. */
@Serializable
data class Given(
    val ask: String,
    val question: String,
    val text: String? = null,
    val options: List<String> = emptyList(),
    /** The label of the ask's action that was ticked. */
    val ticked: String? = null,
) {
    val answer: Answer get() = Answer(ask, text, options)
}

/**
 * What the operator has not got through on a card: what they filled in and did
 * not send, or a press of theirs that did nothing.
 */
@Serializable
data class Unsent(
    val number: Int,
    val agent: String,
    /** The key of the ask whose button it is, or null for a button of the card. */
    val ask: String? = null,
    val action: String,
    val label: String,
    /** What the operator typed, for a button that takes one text. */
    val text: String? = null,
    /** What they answered, for a button that sends the answers on the card. */
    val answers: List<Given> = emptyList(),
    /** Why its press did nothing, or null when it was not pressed with this input. */
    val reason: String? = null,
    /** The id of the card it is on, or null once that has left the list. */
    val on: String? = null,
    /** Whether its press got no answer, so that what it holds may already have reached the agent. */
    val mayHaveArrived: Boolean = false,
    /** The keys of the asks whose tick they took off or answered otherwise, for a button that carries out what is ticked. */
    val unticked: List<String> = emptyList(),
) {
    /** Whether it holds anything the operator filled in. */
    val filled: Boolean get() = text != null || answers.isNotEmpty()

    /** Whether it holds anything the operator did on the card, which the card shows for as long as it is listed. */
    val holdsInput: Boolean get() = filled || unticked.isNotEmpty()
}

/** The [ids] of the reactions set to a card, [of] its [requestKey]. The card can leave and return with the same asks. */
@Serializable
data class Reacted(val of: String, val ids: Set<String>)

/** A [reaction] to [item] on its way to its machine: set, or else taken back. */
data class Reacting(val number: Long, val item: Item, val reaction: Reaction, val on: Boolean) {
    /** [set] with it made. */
    fun on(set: Set<String>): Set<String> = if (on) set + reaction.id else set - reaction.id
}

/**
 * What a press on the card [on] that went through said, shown once that card
 * has left the list, or, when [unkept], why a reaction to it was not kept,
 * shown on the card before that too.
 */
@Serializable
data class Said(val number: Int, val on: String, val agent: String, val text: String, val unkept: Boolean = false)

/**
 * A snooze of the card [id] until [until], in Unix milliseconds. [blocked] is
 * whether that card is a blocked one. A snooze of a card of a turn's asks is of
 * their [request], and holds over its repeats: of the same asks, by [digest],
 * when its time is never up. [card] is the newest card it holds away, as the
 * app had it, from an event or a list, and [time] the time of that event or
 * list: what is newer can end the snooze. A snooze of a request holds no card
 * while its agent has none.
 */
@Serializable
data class Snooze(
    val id: String,
    val agent: String,
    val blocked: Boolean,
    val until: Long,
    val card: Item? = null,
    val time: Long = 0,
    val request: String? = null,
    val digest: String? = null,
    /** What crook 6 called [id], when it was snoozed then: the end of its time is asked for by that. */
    val former: String? = null,
) {
    /** Whether it keeps [item] away: a card of its request, or one that may be its card. */
    fun covers(item: Item) = if (request != null) {
        item.request == request && (digest == null || item.digest == digest)
    } else {
        item.mayBe(id, agent, blocked)
    }

    /** Whether [item] ends it: a card of its agent that it does not cover, and for a request's, one of a turn's asks. */
    fun endedBy(item: Item) = item.agent.key == agent && !covers(item) && (request == null || item.request != null)

    /** Whether it goes on at [now] beside [items]: its time is not up and its agent has no card that ends it. A card that is only missing ends none, since a server leaves out an agent it could not read. */
    fun liveAt(now: Long, items: List<Item>) = until > now && items.none { endedBy(it) }

    /** Whether [event], from its machine, says that the agent moved on: it ends the snooze for good. A request's is ended only by a card of another request, since its agent has no card while its own turn runs. */
    fun endedBy(event: Event): Boolean = when {
        request == null -> event.movesOnFrom(id, agent, blocked, time)
        else -> event.observedAtMs > time && event.kind == Event.CARD && endedBy(event.card!!)
    }

    /**
     * The snooze of a request holding its agent's card as of [at]: [current]
     * when it covers it, and otherwise none, since a status card is no card
     * of the request.
     */
    private fun holding(current: Item?, at: Long): Snooze = copy(card = current?.takeIf(::covers), time = maxOf(time, at))

    /** The snooze as [list] leaves it. A list without its agent says nothing of it, since a server leaves out an agent it could not read. */
    fun listed(list: ItemList): Snooze {
        if (request == null) return this
        val current = list.items.filter { it.agent.key == agent }
        return if (current.isEmpty()) this else holding(current.find(::covers) ?: current.first(), list.observedAtMs)
    }

    /** The snooze as [event], newer than it and not ending it, leaves it, when the event says what its agent's card is. */
    fun heard(event: Event): Snooze = when {
        request == null || event.observedAtMs <= time -> this
        event.kind == Event.CARD && event.card!!.agent.key == agent -> holding(event.card, event.observedAtMs)
        event.kind == Event.GONE && event.agent == agent || event.kind == Event.CURRENT && !isFormer(agent) && agent !in event.agents ->
            holding(null, event.observedAtMs)
        else -> this
    }
}

/**
 * Whether it may be the card [id] of [agent], a blocked one when [blocked]:
 * that card, or, for a blocked one, a card of its agent whose screen could not
 * be read, since that may be the same prompt.
 */
fun Item.mayBe(id: String, agent: String, blocked: Boolean) = this.id == id || (blocked && unread && this.agent.key == agent)

/**
 * Whether it says, from its machine, that [agent] has moved on from its card
 * [id], a blocked one when [blocked], as of [time]: it is newer, and has a card
 * of the agent that may not be that one, the agent gone, or the current agents
 * without it.
 */
fun Event.movesOnFrom(id: String, agent: String, blocked: Boolean, time: Long): Boolean = observedAtMs > time && when (kind) {
    Event.CARD -> card!!.agent.key == agent && !card.mayBe(id, agent, blocked)
    Event.GONE -> this.agent == agent
    Event.CURRENT -> !isFormer(agent) && agent !in agents
    else -> false
}

/** Whether it says that the agent of [card], as of [time], has moved on from it. */
fun Event.movesOnFrom(card: Item, time: Long): Boolean = movesOnFrom(card.id, card.agent.key, card.isBlocked, time)

/** The hour of the day a snooze until the morning ends. */
const val MORNING = 9

/**
 * The snoozes a card offers at [now], by their labels, each as how long it
 * lasts: [SNOOZE_LENGTHS], then until the next [MORNING] in [zone].
 */
fun snoozeChoices(now: Long, zone: ZoneId = ZoneId.systemDefault()): List<Pair<String, Long>> {
    val morning = untilNext(now, MORNING, 0, zone)
    val today = Instant.ofEpochMilli(now).atZone(zone).toLocalDate()
    val label = if (Instant.ofEpochMilli(now + morning).atZone(zone).toLocalDate() == today) "This morning" else "Tomorrow morning"
    return SNOOZE_LENGTHS + (label to morning)
}

const val MINUTE = 60_000L
const val HOUR = 60 * MINUTE

/** The longest snooze the settings take, in minutes: a week. */
const val MAX_SNOOZE_MINUTES = 7 * 24 * 60

/** The lengths of snooze a card offers, by their labels, each in milliseconds. */
val SNOOZE_LENGTHS = listOf(15 * MINUTE, HOUR, 4 * HOUR).map { lengthText(it) to it }

/**
 * The length of a snooze whose time is never up, and the time it ends: only
 * its agent moving on, or Wake, ends it.
 */
const val UNTIL_CHANGED = Long.MAX_VALUE

/** A snooze length of [millis], such as "20 minutes" or "4 hours": in hours when it is whole hours. */
fun lengthText(millis: Long): String {
    val (count, unit) = if (millis % HOUR == 0L) millis / HOUR to "hour" else millis / MINUTE to "minute"
    return "$count $unit${if (count == 1L) "" else "s"}"
}

/** How long from [now] until the clock in [zone] next shows [hour]:[minute], today or else tomorrow. */
fun untilNext(now: Long, hour: Int, minute: Int, zone: ZoneId = ZoneId.systemDefault()): Long {
    val at = Instant.ofEpochMilli(now).atZone(zone)
    val next = at.toLocalDate().atTime(hour, minute).atZone(zone).let { if (it.isAfter(at)) it else it.plusDays(1) }
    return next.toInstant().toEpochMilli() - now
}

data class Machine(
    val host: String,
    /** The last list read, and when, in Unix milliseconds. */
    val list: ItemList? = null,
    val readAt: Long? = null,
    val link: Link = Link.Waiting,
    /** The last press on each card, by the card's id. */
    val presses: Map<String, Press> = emptyMap(),
    val unsent: List<Unsent> = emptyList(),
    val said: List<Said> = emptyList(),
    val snoozes: List<Snooze> = emptyList(),
    /** Whether its list is being read, or is about to be read again. */
    val reading: Boolean = false,
    /** When a read that failed is tried again, in Unix milliseconds, or null when none waits. */
    val retryAt: Long? = null,
    /** How many reads of its list have begun while the app runs, so that one too quick to see [reading] is still seen. */
    val reads: Int = 0,
    /** Whether the machine answered the last read whose end was shown, or null when none has ended while the app runs. */
    val answeredLast: Boolean? = null,
    /** What it last said of whether someone is at it. */
    val presence: Presence? = null,
    /** The time of the newest card event newer than [list], whose card a read has yet to bring. */
    val heardCardAt: Long? = null,
    /** What its last registration answered, or null when it has answered none with an identity. */
    val identity: Identity? = null,
    /** What its cards said of peers the phone has no machine for. */
    val relayed: List<Relayed> = emptyList(),
    /** The request of each agent's card that the operator knows waits on them, by agent: they were alerted for it, or saw it arrive, and have not acted on it since. */
    val aware: Map<String, String> = emptyMap(),
    /** The reactions that the machine kept to the last card reacted to of each agent, by its key. */
    val reacted: Map<String, Reacted> = emptyMap(),
    /** The reactions on their way to the machine, in the order they were made. */
    val reacting: List<Reacting> = emptyList(),
) {
    val items: List<Item> get() = list?.items.orEmpty()

    /** The version of the crook that last answered, or null when none has said. */
    val crookVersion: String? get() = (link as? Link.Failed)?.crookVersion ?: list?.crookVersion

    /** The integrations its core could not read. */
    val unreadable: List<Unreadable> get() = list?.unreadable.orEmpty()

    /** Whether it has cards the phone expects to see: listed, or announced by an event newer than its list. */
    val inPlay: Boolean get() = items.isNotEmpty() || heardCardAt != null

    /** The cards to show at [now]: those no snooze keeps away and no press takes off. */
    fun shown(now: Long): List<Item> = items.filter { item ->
        snoozes.none { it.until > now && it.covers(item) } && presses[item.id]?.takesCard != true
    }

    /** Each snooze that keeps a card away at [now], with the card it keeps: its own when listed, or else one it covers. */
    fun snoozed(now: Long): List<Pair<Item, Snooze>> = snoozes.filter { it.until > now }.mapNotNull { snooze ->
        (items.find { it.id == snooze.id } ?: items.find { snooze.covers(it) })?.let { it to snooze }
    }

    /** What was not sent on cards that have left the list. Each stays until the operator dismisses it. */
    val left: List<Unsent> get() = unsent.filter { it.on == null && (it.filled || it.reason != null) }

    /** What the operator filled in on the card [id] and has not sent. */
    fun drafts(id: String): List<Unsent> = unsent.filter { it.on == id && it.holdsInput }

    fun pressable(item: Item): Boolean =
        link == Link.Reachable &&
            item.id !in list?.pressed.orEmpty() &&
            presses[item.id]?.settled != false

    /**
     * The machine with [list], read at [at], in place of its last one. [ended]
     * are the numbers of the presses that had ended before the list was
     * requested: one is settled once such a list no longer names its card as
     * pressed.
     */
    fun read(list: ItemList, at: Long, ended: Set<Long>): Machine = list.items.fold(this) { m, card -> m.renaming(card) }.taking(list, at, ended)

    private fun taking(list: ItemList, at: Long, ended: Set<Long>): Machine = copy(
        readAt = at,
        link = Link.Reachable,
        answeredLast = true,
        heardCardAt = heardCardAt?.takeIf { it > list.observedAtMs },
        presses = presses.mapValues { (_, p) -> if (p.number in ended && p.item.id !in list.pressed) p.copy(settled = true) else p },
        snoozes = snoozes.filter { it.liveAt(at, list.items) }.map { it.listed(list) },
    ).listing(list).seen(at)

    /** The machine with the requests of the cards shown at [now] known to the operator, who sees them in the app. */
    private fun seen(now: Long): Machine = copy(aware = aware + shown(now).mapNotNull { c -> c.request?.let { c.agent.key to it } })

    /**
     * Whether the app has already shown the operator the card [event]
     * announces, or a later state of its agent: a server that starts again
     * sends every card again, and an event can come late. A status card has
     * one id each time its agent stops at the same prompt, so an event newer
     * than the list may be of a prompt the operator has not seen.
     */
    fun showed(event: Event): Boolean {
        val card = event.card ?: return false
        val list = list ?: return false
        val told = list.unreadable.isEmpty() || list.items.any { it.agent.key == card.agent.key }
        return told && event.observedAtMs <= list.observedAtMs || card.request != null && list.items.any { it.id == card.id }
    }

    /** Whether the operator knows that [card]'s request waits on them, or a press of it runs here. A status card has none. */
    fun knows(card: Item): Boolean = card.request != null &&
        (aware[card.agent.key] == card.request || presses.values.any { it.outcome == null && it.item.request == card.request })

    /** The machine with [card]'s request known to the operator. */
    fun know(card: Item): Machine = card.request?.let { copy(aware = aware + (card.agent.key to it)) } ?: this

    /** The machine with [agent] acted on, so that a card of its request alerts again unless the operator deals with it. */
    fun unaware(agent: String): Machine = copy(aware = aware - agent)

    /**
     * The machine with [list] in place of its last one, whether read or
     * trimmed by an event. A settled press on a card that left goes, and what
     * was not sent on one stays behind.
     */
    private fun listing(list: ItemList): Machine {
        val shown = list.items.map { it.id }.toSet()
        return copy(
            list = list,
            presses = presses.filter { (id, p) -> !p.settled || id in shown },
            unsent = unsent.map { if (it.on in shown) it else it.copy(on = null) }.filter { it.on != null || it.filled || it.reason != null },
        )
    }

    /** The reactions to show on [item]: those kept, with those on their way. */
    fun reactions(item: Item): Set<String> =
        reacting.filter { it.item.requestKey == item.requestKey }.fold(kept(item)) { set, r -> r.on(set) }

    private fun kept(item: Item): Set<String> = reacted[item.agent.key]?.takeIf { it.of == item.requestKey }?.ids.orEmpty()

    /** The machine with [reaction] on its way. */
    fun react(reaction: Reacting): Machine = copy(reacting = reacting + reaction, said = said.filterNot { it.on == reaction.item.id && it.unkept })

    /** The machine with [reaction] no longer on its way: kept, or else with why it was not. */
    fun reacted(reaction: Reacting, outcome: Outcome): Machine {
        val item = reaction.item
        val ended = copy(reacting = reacting - reaction)
        if (outcome is Outcome.Done) {
            val was = kept(item)
            val set = reaction.on(was)
            return when {
                set == was -> ended
                set.isEmpty() -> ended.copy(reacted = reacted - item.agent.key)
                else -> ended.copy(reacted = reacted + (item.agent.key to Reacted(item.requestKey, set)))
            }
        }
        val (was, reason) = when (outcome) {
            is Outcome.Lost -> "may not have been" to outcome.reason
            is Outcome.Failed -> "was not" to outcome.message
            else -> "was not" to "the card changed"
        }
        val text = "Your reaction \"${reaction.reaction.label}\" $was ${if (reaction.on) "kept" else "taken back"}: $reason"
        return ended.copy(said = said + Said((said.maxOfOrNull { it.number } ?: 0) + 1, item.id, agentTitle(item.agent), text, unkept = true))
    }

    /** The machine with [press] running. Its input is no longer unsent, and what came of an earlier press on its card is past. */
    fun start(press: Press): Machine = copy(
        presses = presses + (press.item.id to press),
        unsent = unsent.filterNot { it.on == press.item.id && (it.isFor(press.ask, press.action) || !it.holdsInput) },
        said = said.filterNot { it.on == press.item.id && !it.unkept },
    )

    fun end(press: Press, outcome: Outcome): Machine {
        val ended = copy(presses = presses.mapValues { (_, p) -> if (p.number == press.number) p.copy(outcome = outcome) else p })
        val reason = undoneText(outcome) ?: return ended.saying(press.item, outcome)
        val text = press.input.text.takeIf { press.action.input == "text" }
        return ended.keep(press.item, press.ask, press.action, text, given(press.item, press.input.answers), reason, unticked(press.item, press.action, press.input.answers))
    }

    /** The machine with what a press on [item] said when it went through, if it said anything. */
    private fun saying(item: Item, outcome: Outcome): Machine {
        val text = (outcome as? Outcome.Done)?.message ?: return this
        return copy(said = said + Said((said.maxOfOrNull { it.number } ?: 0) + 1, item.id, agentTitle(item.agent), text))
    }

    /** The machine with [text] as what the operator has typed so far for [action] of [ask] on [item]. */
    fun type(item: Item, ask: Ask?, action: Action, text: String): Machine =
        if (text.isBlank()) forget(item, ask, action) else keep(item, ask, action, text, emptyList(), reason = null)

    /** The machine with [answers] as what the operator has filled in so far on [item], for [action] to send. What is ticked is not theirs to lose, but what they unticked stays so. */
    fun fill(item: Item, action: Action, answers: List<Answer>): Machine {
        val filled = answers.filter { it.action == null }
        val unticked = unticked(item, action, answers)
        return if (filled.isEmpty() && unticked.isEmpty()) forget(item, null, action) else keep(item, null, action, null, given(item, filled), reason = null, unticked)
    }

    private fun unticked(item: Item, action: Action, answers: List<Answer>) = if (action == sendOf(item)) untickedIn(item, answers) else emptyList()

    /** The machine with [item], as of [time], snoozed until [until], which the operator acted on. One whose time is never up holds only the same asks. */
    fun snooze(item: Item, until: Long, time: Long = 0): Machine = copy(
        snoozes = snoozes.filterNot { it.id == item.id } +
            Snooze(item.id, item.agent.key, item.isBlocked, until, item, time, item.request, item.digest.takeIf { until == UNTIL_CHANGED && item.request != null }),
    ).unaware(item.agent.key)

    /**
     * The machine without the cards and snoozes that [event] says their agents
     * moved on from, with the presence it says when newer, and with the time
     * of a card it announces that is newer than the list. The list keeps the
     * time of its read, and nothing records a read: the buttons stay as they
     * were.
     */
    fun heard(event: Event): Machine = (event.card?.let(::renaming) ?: this).hearing(event)

    private fun hearing(event: Event): Machine {
        val newest = maxOf(list?.observedAtMs ?: 0, heardCardAt ?: 0)
        val heard = copy(
            snoozes = snoozes.filterNot { it.endedBy(event) }.map { it.heard(event) },
            presence = newer(presence, Presence.of(event)),
            heardCardAt = if (event.kind == Event.CARD && event.observedAtMs > newest) event.observedAtMs else heardCardAt,
        )
        val list = list ?: return heard
        val left = list.items.filterNot { event.movesOnFrom(it, list.observedAtMs) }
        return if (left.size == list.items.size) heard else heard.listing(list.copy(items = left))
    }

    /**
     * The machine with what came of [press], made on a notification: what it
     * held is kept when it did nothing, and also when a text got no answer,
     * marked as one that may have arrived. A press that went through clears
     * what an earlier one on the same button left.
     */
    fun ended(press: NotificationPress, outcome: Outcome): Machine {
        val typed = press.text?.takeIf { press.option == null }
        val text = typed.takeIf { press.action.input == "text" }
        val answers = given(press.card, press.input.answers.filter { it.text != null })
        val lost = outcome is Outcome.Lost && typed != null
        val reason = undoneText(outcome) ?: if (lost) "no answer (${(outcome as Outcome.Lost).reason})" else null
        // The key of the ask whose button it is, as Unsent has it: none for a button of the card.
        val ask = press.ask.takeIf { press.card.actions.none { it.id == press.action.id } }
        fun Unsent.onButton() = on == press.card.id && this.ask == ask && action == press.action.id
        val earlier = unsent.filter { it.onButton() && it.reason != null }
        if (reason == null) return if (outcome is Outcome.Done) copy(unsent = unsent - earlier.toSet()).saying(press.card, outcome) else this
        // A different text drafted in the app for the same button stays beside it.
        val same = unsent.find { it.onButton() && (it.reason != null || it.text == text && it.answers == answers) }
        val number = same?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val kept = Unsent(number, agentTitle(press.card.agent), ask, press.action.id, press.label, text, answers, reason, press.card.id, lost)
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun forget(item: Item, ask: Ask?, action: Action) =
        copy(unsent = unsent.filterNot { it.on == item.id && it.isFor(ask, action) && it.reason == null })

    /** The machine with what the operator filled in on [item] kept: on the card while it is listed, and otherwise among what is [left], as when an event took the card away while its press ran. */
    private fun keep(item: Item, ask: Ask?, action: Action, text: String?, answers: List<Given>, reason: String?, unticked: List<String> = emptyList()): Machine {
        val earlier = unsent.find { it.on == item.id && it.isFor(ask, action) }
        val number = earlier?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val on = item.id.takeIf { id -> items.any { it.id == id } }
        // Text that may have reached the agent keeps its warning while the operator edits it.
        val kept = Unsent(number, agentTitle(item.agent), ask?.key, action.id, action.label, text, answers, reason, on, earlier?.mayHaveArrived == true, unticked)
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun Unsent.isFor(of: Ask?, button: Action) = ask == of?.key && action == button.id

    private fun given(item: Item, answers: List<Answer>) = answers.mapNotNull { a ->
        item.asks.find { it.key == a.ask }?.let { ask ->
            Given(a.ask, ask.text, a.text, a.options, ask.actions.find { it.id == a.action }?.label)
        }
    }
}

/** What the inbox needs of the part of the app that gets the machines' events. */
interface Pushes {
    /** The phone as it registers with a machine, or null when it can get no events. Throws IOException when its token can't be had now. */
    suspend fun registration(): RegisterRequest?

    /** The phone's id. */
    val phone: String

    /** [list] was read from [host]. */
    fun listed(host: String, list: ItemList)

    /**
     * A press of [action] on [card] of [host], made in the app, did not go
     * through, as [outcome] says, and the app is no longer in front to show it.
     * [listed] is the card, or a later one of its request, on the last list
     * read, as of [time], or null when neither is.
     */
    fun undone(host: String, card: Item, listed: Item?, time: Long, action: Action, outcome: Outcome)

    /** The operator removed [host]. */
    fun removed(host: String)
}

/** The pause after a press before its card's list is read again, while the list still names it as pressed. */
private val PRESSED_PAUSE = 1.seconds
private const val PRESSED_READS = 5

/** Longer than Android takes to say that the app left the front. */
private val LEAVING = 2.seconds

/**
 * How many reads in a row fail before the machine is shown as failed, so that
 * a failure the read after it puts right, a moment later, is not shown.
 */
private const val FAILURES_SHOWN = 2

/**
 * The longest pause between reads of a machine that failed, while the app is in
 * front. It is short, since nothing tells the app that the machine woke or that
 * the VPN is back, and the operator is looking.
 */
private val LAST_RETRY = 5.seconds

/**
 * The machines' cards and the operator's presses. It draws nothing and decides
 * nothing about cards: the servers do. It reads a machine's list only when
 * something asks it to: the app coming to the front, an event, a press, a pull
 * to refresh, a tap on the machine, and a read that failed. A machine is shown
 * as failed only once [FAILURES_SHOWN] reads in a row have failed.
 */
class Inbox(
    private val store: Store,
    private val scope: CoroutineScope,
    private val now: () -> Long = System::currentTimeMillis,
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val pushes: Pushes? = null,
    /** The first pause before a failed read is tried again. */
    private val firstRetry: Duration = 2.seconds,
    private val server: (host: String) -> Server,
) {
    private class Connection(val server: Server) {
        /** Holds at most one request to read the list now. */
        val wake = Channel<Unit>(Channel.CONFLATED)

        /** Whether the next read asks the server to read GitHub again. */
        @Volatile var fresh = true

        /** Whether the next reads follow a press. */
        @Volatile var pressed = false

        /** Held by each reaction on its way, so that the last made is the last kept. */
        val reacting = Mutex()

        /** How many follow the machine now. */
        val following = java.util.concurrent.atomic.AtomicInteger()
    }

    private val connections = java.util.concurrent.ConcurrentHashMap<String, Connection>()
    private val saved = store.load()
    private val state = MutableStateFlow(saved.machines.map { Machine(it.host, it.list, it.readAt, unsent = it.unsent, snoozes = it.snoozes, presence = it.presence, heardCardAt = it.heardCardAt, identity = it.identity, relayed = it.relayed, aware = it.aware, said = it.said, reacted = it.reacted) })
    private val removed = MutableStateFlow(saved.removed)
    private val front = MutableStateFlow(0L)

    private var pressed = 0L
    private var reacted = 0L

    /** The requests with a press made on a notification running, each as "<host> <request>". */
    private val pressing = java.util.concurrent.ConcurrentHashMap.newKeySet<String>()

    val machines: StateFlow<List<Machine>> = state.asStateFlow()

    /** When the app last came to the front, in Unix milliseconds, or 0 before the first time. */
    val frontSince: StateFlow<Long> = front.asStateFlow()

    init {
        scope.launch {
            combine(state, removed) { all, gone -> saved(all, gone) }
                .distinctUntilChanged()
                .conflate()
                .map {
                    try {
                        store.save(it)
                    } catch (_: IOException) {
                        // Such as a full phone. Nothing on screen needs the file, and the next change saves again.
                    }
                }
                .flowOn(io)
                .collect {}
        }
    }

    fun add(host: String) {
        update { all -> if (all.any { it.host == host }) all else all + Machine(host) }
        removed.update { it - host }
    }

    /** Puts [to] in [host]'s place: a machine of its own, as if [host] were removed and [to] added there. Nothing changes when [to] is already listed. */
    fun replace(host: String, to: String) {
        if (state.value.any { it.host == to }) return
        update { all -> all.map { if (it.host == host) Machine(to) else it } }
        removed.update { it - to }
        dropped(host)
    }

    /** Removes [host], which is asked to drop this phone whenever the app is in front until it has answered. */
    fun remove(host: String) {
        update { all -> all.filter { it.host != host } }
        dropped(host)
    }

    private fun dropped(host: String) {
        if (pushes != null) removed.update { it + host }
        pushes?.removed(host)
    }

    /**
     * Keeps every machine's cards up to date while the app is in front, each on
     * its own, until cancelled. It registers the phone with each, and has each
     * removed one drop it. Each call is a new [frontSince].
     */
    suspend fun follow(): Unit = coroutineScope {
        front.value = now()
        launch { unregisterRemoved() }
        state.map { all -> all.map { it.host } }.distinctUntilChanged().collectLatest { hosts ->
            coroutineScope { hosts.forEach { launch { follow(it) } } }
        }
    }

    /** Whether the app is in front, following [host]. */
    fun inFront(host: String): Boolean = (connections[host]?.following?.get() ?: 0) > 0

    /** Reads [host]'s cards whenever something asks, the first time with their facts read again, since they may be old while the app was away. */
    private suspend fun follow(host: String) {
        val connection = connection(host)
        connection.following.incrementAndGet()
        connection.fresh = true
        scope.launch { register(host) }
        try {
            var retry = firstRetry
            var failures = 0
            var afterPress = 0
            while (true) {
                if (connection.pressed) {
                    connection.pressed = false
                    afterPress = PRESSED_READS
                }
                val fresh = connection.fresh
                connection.fresh = false
                change(host) { it.copy(reading = true, retryAt = null, reads = it.reads + 1) }
                val read = read(host, connection.server, fresh, shown = failures + 1 >= FAILURES_SHOWN)
                failures = if (read) 0 else failures + 1
                val wait = if (read) {
                    retry = firstRetry
                    val stillPressed = machine(host)?.list?.pressed.orEmpty().isNotEmpty()
                    if (stillPressed && afterPress-- > 0) PRESSED_PAUSE else null
                } else {
                    connection.fresh = connection.fresh || fresh
                    retry.also { retry = minOf(retry * 2, LAST_RETRY) }
                }
                // A read already asked for comes at once, and a failure not yet shown is still being read.
                if (read && connection.wake.tryReceive().isSuccess) continue
                val retryAt = wait?.takeIf { !read }?.let { now() + it.inWholeMilliseconds }
                if (failures == 0 || failures >= FAILURES_SHOWN) change(host) { it.copy(reading = false, retryAt = retryAt) }
                if (wait == null) connection.wake.receive() else withTimeoutOrNull(wait) { connection.wake.receive() }
            }
        } finally {
            if (connection.following.decrementAndGet() == 0) change(host) { it.copy(link = Link.Waiting, reading = false, retryAt = null) }
        }
    }

    /** Reads every machine's cards now, and has each server read GitHub again. */
    fun refresh() {
        for (host in state.value.map { it.host }) refresh(host)
    }

    /** Reads [host]'s cards now, and has its server read GitHub again. */
    fun refresh(host: String) = wake(host, fresh = true)

    /** Refreshes, and returns the machines once every read it asked for has ended, each on its own: machines that keep failing may never all rest at once. */
    suspend fun refreshed(): List<Machine> {
        refresh()
        coroutineScope {
            for (host in state.value.map { it.host }) launch { machines.first { all -> all.none { it.host == host && it.reading } } }
        }
        return machines.value
    }

    /**
     * Reads [host]'s cards now, and reports whether that worked, once the read
     * and any retry that hides a single failure have ended. False when the app
     * is not following [host].
     */
    suspend fun readNow(host: String): Boolean {
        wake(host, fresh = false)
        return machines.first { all -> all.find { it.host == host }?.reading != true }
            .find { it.host == host }?.link == Link.Reachable
    }

    /** Has the loop following [host] read its list now, marked as reading at once so that a caller waiting for the read sees it begin. */
    private fun wake(host: String, fresh: Boolean) {
        if (inFront(host)) change(host) { it.copy(reading = true) }
        val connection = connection(host)
        if (fresh) connection.fresh = true
        connection.wake.trySend(Unit)
    }

    /** Reads [host]'s list, and reports whether that worked. A failure is [Link.Failed] only when [shown], and otherwise [Link.Waiting]. */
    private suspend fun read(host: String, server: Server, fresh: Boolean, shown: Boolean): Boolean {
        val ended = machine(host)?.presses?.values.orEmpty().filter { it.outcome != null }.map { it.number }.toSet()
        return try {
            val list = server.cards(fresh)
            change(host) { it.read(list, now(), ended) }
            pushes?.listed(host, list)
            true
        } catch (e: IOException) {
            val fault = e.fault
            change(host) { it.copy(link = if (shown) Link.Failed(e.text(), fault, (e as? NotServing)?.crookVersion) else Link.Waiting, answeredLast = if (shown) fault.answered else it.answeredLast) }
            false
        }
    }

    /** Applies [event] of [host] to its cards, its snoozes and its presence, and the peers' presence it carries to theirs. */
    fun heard(host: String, event: Event) {
        update { all -> all.map { if (it.host == host) it.heard(event) else it }.relay(host, event.presence) }
    }

    /**
     * When the quiet ends that the machines' presence makes now, with the
     * operator counted as away after [awayAfter] without input, or null when
     * it makes none.
     */
    fun quietUntil(awayAfter: Long): Long? = quietUntil(state.value, now(), awayAfter)

    /** Registers the phone with [host], and keeps the identity it answers. A failure waits for the next time the app is in front. */
    private suspend fun register(host: String) {
        try {
            val registration = pushes?.registration() ?: return
            val identity = connection(host).server.register(registration)
            update { it.identified(host, identity) }
        } catch (_: IOException) {
        }
    }

    /** Registers the phone with every machine, as when its push token changed. */
    suspend fun register(): Unit = coroutineScope {
        state.value.forEach { launch { register(it.host) } }
    }

    private suspend fun unregisterRemoved() = coroutineScope {
        val phone = pushes?.phone ?: return@coroutineScope
        for (host in removed.value) {
            launch {
                try {
                    server(host).unregister(UnregisterRequest(phone))
                    removed.update { it - host }
                } catch (_: IOException) {
                    // It is asked again the next time the app is in front.
                }
            }
        }
    }

    /**
     * Sends a press of [action], an effect, of [ask], or of the card [item] of
     * [host] when that is null, once, unless the card is not pressable. It runs
     * to its end even when the app leaves the front.
     */
    fun press(host: String, item: Item, ask: Ask?, action: Action, input: Input = Input()) {
        if (machine(host)?.pressable(item) != true) return
        val press = Press(++pressed, item, ask, action, input)
        change(host) { m -> m.start(press).unaware(item.agent.key) }
        val connection = connection(host)
        scope.launch {
            val outcome = connection.server.press(actRequest(item, ask, action, input))
            change(host) { it.end(press, outcome) }
            connection.pressed = true
            connection.wake.trySend(Unit)
            // The app counts as in front for a moment after the operator leaves it.
            if (outcome !is Outcome.Done && inFront(host)) delay(LEAVING)
            if (outcome !is Outcome.Done && !inFront(host)) {
                val list = machine(host)?.list
                val listed = list?.items?.let { all -> all.find { it.id == item.id } ?: all.find { it.request != null && it.request == item.request } }
                pushes?.undone(host, item, listed, list?.observedAtMs ?: 0, action, outcome)
            }
        }
    }

    /** Sets [reaction] to the card [item] of [host], or takes it back. It presses nothing, and leaves the card and its buttons as they are. */
    fun react(host: String, item: Item, reaction: Reaction) {
        val made = Reacting(++reacted, item, reaction, on = reaction.id !in machine(host)?.reactions(item).orEmpty())
        change(host) { it.react(made) }
        val connection = connection(host)
        scope.launch {
            connection.reacting.withLock {
                val request = reactRequest(item, reaction.id, made.on)
                val outcome = connection.server.react(request).let { if (it is Outcome.Lost) connection.server.react(request) else it }
                change(host) { it.reacted(made, outcome) }
            }
        }
    }

    /**
     * Whether the operator knows that [card] of [host] waits on them: its
     * request has alerted or they saw it arrive, and they have not acted on it
     * since, or a press of it runs.
     */
    fun knows(host: String, card: Item): Boolean =
        machine(host)?.knows(card) == true || card.request != null && "$host ${card.request}" in pressing

    /** Keeps that the operator knows [card] of [host] waits on them. */
    fun know(host: String, card: Item) = change(host) { it.know(card) }

    /** The operator pressed a button of [card] of [host]'s notification: a card of its request alerts again unless they deal with it. */
    fun touched(host: String, card: Item) = change(host) { it.unaware(card.agent.key) }

    /** A press made on [card] of [host]'s notification runs, until [ended] keeps what came of it: no card of its request alerts meanwhile. */
    fun running(host: String, card: Item) {
        card.request?.let { pressing += "$host $it" }
    }

    /** Sends [press], made on a notification, once, whatever the app last read of its machine. */
    suspend fun send(press: NotificationPress): Outcome {
        val connection = connection(press.host)
        val ask = press.card.asks.find { a -> a.key == press.ask && a.actions.any { it.id == press.action.id } }
        val outcome = connection.server.press(actRequest(press.card, ask, press.action, press.input))
        ended(press, outcome)
        connection.pressed = true
        connection.wake.trySend(Unit)
        return outcome
    }

    /** Keeps what came of [press], made on a notification, and saves it at once: Android may end the app when its job is done. */
    suspend fun ended(press: NotificationPress, outcome: Outcome) {
        press.card.request?.let { pressing -= "${press.host} $it" }
        change(press.host) { it.ended(press, outcome) }
        withContext(io) {
            try {
                store.save(saved(state.value, removed.value))
            } catch (_: IOException) {
                // Such as a full phone: what was kept shows while the app runs.
            }
        }
    }

    /** Keeps what the operator has typed so far for [action] of [ask] on [item], which a press of it takes. */
    fun draft(host: String, item: Item, ask: Ask?, action: Action, text: String) {
        change(host) { it.type(item, ask, action, text) }
    }

    /** Keeps the answers the operator has given so far on [item], which [action] sends. */
    fun fill(host: String, item: Item, action: Action, answers: List<Answer>) {
        change(host) { it.fill(item, action, answers) }
    }

    /** Keeps the card [item] of [host], as of [time], away for [millis], unless its agent moves on, and returns when the time is up: [UNTIL_CHANGED] for a length too long to end. */
    fun snooze(host: String, item: Item, millis: Long, time: Long = machine(host)?.list?.observedAtMs ?: 0): Long {
        val now = now()
        val until = if (millis >= UNTIL_CHANGED - now) UNTIL_CHANGED else now + millis
        change(host) { it.snooze(item, until, time) }
        return until
    }

    /** Ends the snooze of the card [id] of [host] now, which puts its card back in the queue. */
    fun wake(host: String, id: String) {
        change(host) { m ->
            val woken = m.snoozes.find { it.id == id }?.card
            m.copy(snoozes = m.snoozes.filterNot { it.id == id }).let { if (woken != null) it.know(woken) else it }
        }
    }

    /** The snooze of the card [id] of [host], as it is called now or was by crook 6, whose time is up, which it takes away, or null when none is. */
    fun takeSnooze(host: String, id: String): Snooze? {
        var taken: Snooze? = null
        change(host) { m ->
            taken = m.snoozes.find { (it.id == id || it.former == id) && it.until <= now() }
            m.copy(snoozes = m.snoozes - setOfNotNull(taken))
        }
        return taken
    }

    fun dismiss(host: String, unsent: Unsent) {
        change(host) { it.copy(unsent = it.unsent - unsent) }
    }

    fun dismiss(host: String, said: Said) {
        change(host) { it.copy(said = it.said - said) }
    }

    private fun machine(host: String) = state.value.find { it.host == host }

    private fun saved(machines: List<Machine>, removed: Set<String>) =
        Saved(machines.map { SavedMachine(it.host, it.list, it.readAt, it.unsent, it.snoozes, it.presence, it.heardCardAt, it.identity, it.relayed, it.aware, it.said, it.reacted) }, removed)

    private fun connection(host: String) = connections.getOrPut(host) { Connection(server(host)) }

    private fun change(host: String, to: (Machine) -> Machine) {
        update { all -> all.map { if (it.host == host) to(it) else it } }
    }

    private fun update(to: (List<Machine>) -> List<Machine>) = state.update(to)
}

/** The host in what the operator typed or pasted, such as `https://mac.tail1234.ts.net:8738/`, or null when it has none. */
fun hostOf(typed: String): String? =
    "https://${typed.trim().substringAfter("://")}".toHttpUrlOrNull()?.host?.trimEnd('.')?.ifEmpty { null }
