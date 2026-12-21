package app.dnbg.crook

import java.io.IOException
import java.time.Instant
import java.time.ZoneId
import kotlin.time.Duration
import kotlin.time.Duration.Companion.minutes
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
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
    /** [fault] says whether the machine answered, so that it is up, but not with its cards. */
    data class Failed(val reason: String, val fault: Fault = Fault.UNKNOWN) : Link {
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
     * Whether the press went through and answered the agent, so that its card
     * goes until a list that reflects the press decides about it. Merge does
     * not answer the agent.
     */
    val settlesCard: Boolean get() = outcome is Outcome.Done && !isMerge(action)
}

/** An answer to one ask, with the ask's text, so that it can be read once the card has left. */
@Serializable
data class Given(val ask: String, val question: String, val text: String? = null, val option: String? = null) {
    val answer: Answer get() = Answer(ask, text, option)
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
) {
    /** Whether it holds anything the operator filled in. */
    val filled: Boolean get() = text != null || answers.isNotEmpty()
}

/**
 * A snooze of the card [id] until [until], in Unix milliseconds. [blocked] is
 * whether that card is a blocked one. [card] is the card as the app had it,
 * from an event or a list, and [time] the time of that event or list: what is
 * newer can end the snooze.
 */
@Serializable
data class Snooze(val id: String, val agent: String, val blocked: Boolean, val until: Long, val card: Item? = null, val time: Long = 0) {
    /** Whether it keeps [item] away: one that may be its card. */
    fun covers(item: Item) = item.mayBe(id, agent, blocked)

    /** Whether it goes on at [now] beside [items]: its time is not up and its agent has no other card. A card that is only missing ends none, since a server leaves out a terminal it could not read. */
    fun liveAt(now: Long, items: List<Item>) = until > now && items.none { it.agent.address == agent && !covers(it) }

    /** Whether [event], from its machine, says that the agent moved on: it ends the snooze for good. */
    fun endedBy(event: Event): Boolean = event.movesOnFrom(id, agent, blocked, time)
}

/**
 * Whether it may be the card [id] of [agent], a blocked one when [blocked]:
 * that card, or, for a blocked one, a card of its agent whose screen could not
 * be read, since that may be the same prompt.
 */
fun Item.mayBe(id: String, agent: String, blocked: Boolean) = this.id == id || (blocked && unread && this.agent.address == agent)

/**
 * Whether it says, from its machine, that [agent] has moved on from its card
 * [id], a blocked one when [blocked], as of [time]: it is newer, and has a card
 * of the agent that may not be that one, the agent gone, or the current agents
 * without it.
 */
fun Event.movesOnFrom(id: String, agent: String, blocked: Boolean, time: Long): Boolean = observedAtMs > time && when (kind) {
    Event.CARD -> card!!.agent.address == agent && !card.mayBe(id, agent, blocked)
    Event.GONE -> this.agent == agent
    Event.CURRENT -> agent !in agents && agent !in unread
    else -> false
}

/** Whether it says that the agent of [card], as of [time], has moved on from it. */
fun Event.movesOnFrom(card: Item, time: Long): Boolean = movesOnFrom(card.id, card.agent.address, card.isBlocked, time)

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
) {
    val items: List<Item> get() = list?.items.orEmpty()

    /** Whether it has cards the phone expects to see: listed, or announced by an event newer than its list. */
    val inPlay: Boolean get() = items.isNotEmpty() || heardCardAt != null

    /** Whether it holds the app's [Front]: it is in play and has neither answered nor been shown failing since the app came to the front. */
    val holdsFront: Boolean get() = inPlay && link == Link.Waiting

    /** The cards to show at [now]: those no snooze keeps away and no press has just answered. */
    fun shown(now: Long): List<Item> = items.filter { item ->
        snoozes.none { it.until > now && it.covers(item) } && presses[item.id]?.let { it.settlesCard && !it.settled } != true
    }

    /** Each snooze that keeps a card away at [now], with the card it keeps: its own when listed, or else one it covers. */
    fun snoozed(now: Long): List<Pair<Item, Snooze>> = snoozes.filter { it.until > now }.mapNotNull { snooze ->
        (items.find { it.id == snooze.id } ?: items.find { snooze.covers(it) })?.let { it to snooze }
    }

    /** What was not sent on cards that have left the list. Each stays until the operator dismisses it. */
    val left: List<Unsent> get() = unsent.filter { it.on == null }

    /** What the operator filled in on the card [id] and has not sent. */
    fun drafts(id: String): List<Unsent> = unsent.filter { it.on == id && it.filled }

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
    fun read(list: ItemList, at: Long, ended: Set<Long>): Machine = copy(
        readAt = at,
        link = Link.Reachable,
        answeredLast = true,
        heardCardAt = heardCardAt?.takeIf { it > list.observedAtMs },
        presses = presses.mapValues { (_, p) -> if (p.number in ended && p.item.id !in list.pressed) p.copy(settled = true) else p },
        snoozes = snoozes.filter { it.liveAt(at, list.items) },
    ).listing(list)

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
            unsent = unsent.map { if (it.on in shown) it else it.copy(on = null) },
        )
    }

    /** The machine with [press] running. Its input is no longer unsent, and what came of an earlier press on its card is past. */
    fun start(press: Press): Machine = copy(
        presses = presses + (press.item.id to press),
        unsent = unsent.filterNot { it.on == press.item.id && (it.isFor(press.ask, press.action) || !it.filled) },
    )

    fun end(press: Press, outcome: Outcome): Machine {
        val ended = copy(presses = presses.mapValues { (_, p) -> if (p.number == press.number) p.copy(outcome = outcome) else p })
        val reason = undoneText(outcome) ?: return ended
        val text = press.input.text.takeIf { press.action.input == "text" }
        return ended.keep(press.item, press.ask, press.action, text, given(press.item, press.input.answers), reason)
    }

    /** The machine with [text] as what the operator has typed so far for [action] of [ask] on [item]. */
    fun type(item: Item, ask: Ask?, action: Action, text: String): Machine =
        if (text.isBlank()) forget(item, ask, action) else keep(item, ask, action, text, emptyList(), reason = null)

    /** The machine with [answers] as what the operator has filled in so far on [item], for [action] to send. */
    fun fill(item: Item, action: Action, answers: List<Answer>): Machine =
        if (answers.isEmpty()) forget(item, null, action) else keep(item, null, action, null, given(item, answers), reason = null)

    /** The machine with [item], as of [time], snoozed until [until]. */
    fun snooze(item: Item, until: Long, time: Long = 0): Machine = copy(
        snoozes = snoozes.filterNot { it.id == item.id } + Snooze(item.id, item.agent.address, item.isBlocked, until, item, time),
    )

    /**
     * The machine without the cards and snoozes that [event] says their agents
     * moved on from, with the presence it says when newer, and with the time
     * of a card it announces that is newer than the list. The list keeps the
     * time of its read, and nothing records a read: the buttons stay as they
     * were.
     */
    fun heard(event: Event): Machine {
        val newest = maxOf(list?.observedAtMs ?: 0, heardCardAt ?: 0)
        val heard = copy(
            snoozes = snoozes.filterNot { it.endedBy(event) },
            presence = Presence.of(event)?.takeIf { it.time > (presence?.time ?: 0) } ?: presence,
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
        if (reason == null) return if (outcome is Outcome.Done) copy(unsent = unsent - earlier.toSet()) else this
        // A different text drafted in the app for the same button stays beside it.
        val same = unsent.find { it.onButton() && (it.reason != null || it.text == text && it.answers == answers) }
        val number = same?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val kept = Unsent(number, agentTitle(press.card.agent), ask, press.action.id, press.label, text, answers, reason, press.card.id, lost)
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun forget(item: Item, ask: Ask?, action: Action) =
        copy(unsent = unsent.filterNot { it.on == item.id && it.isFor(ask, action) && it.reason == null })

    /** The machine with what the operator filled in on [item] kept: on the card while it is listed, and otherwise among what is [left], as when an event took the card away while its press ran. */
    private fun keep(item: Item, ask: Ask?, action: Action, text: String?, answers: List<Given>, reason: String?): Machine {
        val earlier = unsent.find { it.on == item.id && it.isFor(ask, action) }
        val number = earlier?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val on = item.id.takeIf { id -> items.any { it.id == id } }
        // Text that may have reached the agent keeps its warning while the operator edits it.
        val kept = Unsent(number, agentTitle(item.agent), ask?.key, action.id, action.label, text, answers, reason, on, earlier?.mayHaveArrived == true)
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun Unsent.isFor(of: Ask?, button: Action) = ask == of?.key && action == button.id

    private fun given(item: Item, answers: List<Answer>) = answers.mapNotNull { a ->
        item.asks.find { it.key == a.ask }?.let { Given(a.ask, it.text, a.text, a.option) }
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

    /** The operator removed [host]. */
    fun removed(host: String)
}

/**
 * The app's latest coming to the front, at [since] in Unix milliseconds, or 0
 * before the first, and whether a machine still [Machine.holdsFront] since
 * then. Once that ends it stays ended until the app next comes to the front.
 */
data class Front(val since: Long = 0, val connecting: Boolean = false)

/** The pause after a press before its card's list is read again, while the list still names it as pressed. */
private val PRESSED_PAUSE = 1.seconds
private const val PRESSED_READS = 5

/**
 * How many reads in a row fail before the machine is shown as failed, so that
 * a failure the read after it puts right, a moment later, is not shown.
 */
private const val FAILURES_SHOWN = 2

/** The longest pause between reads of a machine that failed, while the app is in front. */
private val LAST_RETRY = 1.minutes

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

        /** How many follow the machine now. */
        val following = java.util.concurrent.atomic.AtomicInteger()

        /** Whether the phone has registered with it while the app runs, so that it takes a roster. */
        @Volatile var registered = false

        /** The number of the last [follow] that registered the phone with it. */
        val registeredIn = java.util.concurrent.atomic.AtomicInteger()

        /** Sends one roster at a time, and guards [roster]. */
        val rosterLock = Mutex()

        /** The roster it last took while the app runs, or null before one. */
        var roster: List<Peer>? = null
    }

    private val connections = java.util.concurrent.ConcurrentHashMap<String, Connection>()
    private val saved = store.load()
    private val state = MutableStateFlow(saved.machines.map { Machine(it.host, it.list, it.readAt, unsent = it.unsent, snoozes = it.snoozes, presence = it.presence, heardCardAt = it.heardCardAt, identity = it.identity) })
    private val removed = MutableStateFlow(saved.removed)
    private val front = MutableStateFlow(Front())

    private var pressed = 0L

    /** How many times [follow] has begun, so that each registers the phone with each machine once. */
    private val follows = java.util.concurrent.atomic.AtomicInteger()

    val machines: StateFlow<List<Machine>> = state.asStateFlow()

    /** The app's latest coming to the front, and whether it is still connecting to the machines in play. */
    val fronts: StateFlow<Front> = front.asStateFlow()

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
        // Added again, it registers again.
        connections[host]?.registeredIn?.set(0)
        if (pushes != null) removed.update { it + host }
        pushes?.removed(host)
    }

    /**
     * Keeps every machine's cards up to date while the app is in front, each on
     * its own, until cancelled. It registers the phone with each, keeps each
     * one's roster up to date, and has each removed one drop it. Each call is
     * a new [Front].
     */
    suspend fun follow(): Unit = coroutineScope {
        front.value = Front(now(), connecting = true)
        settle()
        val number = follows.incrementAndGet()
        launch { unregisterRemoved() }
        launch { keepRosters() }
        state.map { all -> all.map { it.host } }.distinctUntilChanged().collectLatest { hosts ->
            coroutineScope { hosts.forEach { launch { follow(it, number) } } }
        }
    }

    /** Whether the app is in front, following [host]. */
    fun inFront(host: String): Boolean = (connections[host]?.following?.get() ?: 0) > 0

    /**
     * Reads [host]'s cards whenever something asks, the first time with their
     * facts read again, since they may be old while the app was away. It
     * registers the phone with [host] unless follow number [number] already
     * has: the list of machines changing follows each one again.
     */
    private suspend fun follow(host: String, number: Int) {
        val connection = connection(host)
        connection.following.incrementAndGet()
        connection.fresh = true
        if (connection.registeredIn.getAndSet(number) != number) scope.launch { register(host) }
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

    /** Refreshes, and returns once every read it asked for has ended. */
    suspend fun refreshed() {
        refresh()
        machines.first { all -> all.none { it.reading } }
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
            change(host) { it.copy(link = if (shown) Link.Failed(e.text(), fault) else Link.Waiting, answeredLast = if (shown) fault.answered else it.answeredLast) }
            false
        }
    }

    /** Applies [event] of [host] to its cards, its snoozes and its presence. */
    fun heard(host: String, event: Event) {
        change(host) { it.heard(event) }
    }

    /**
     * When the quiet ends that the machines' presence makes now, with the
     * operator counted as away after [awayAfter] without input, or null when
     * it makes none.
     */
    fun quietUntil(awayAfter: Long): Long? = quietUntil(state.value, now(), awayAfter)

    /**
     * Registers the phone with [host], keeps the identity it answers, and sends
     * it its roster. A failure waits for the next time the app is in front.
     */
    private suspend fun register(host: String) {
        val connection = connection(host)
        try {
            val registration = pushes?.registration() ?: return
            val identity = connection.server.register(registration)
            change(host) { it.copy(identity = identity) }
        } catch (_: IOException) {
            return
        }
        connection.registered = true
        sendRoster(host, always = true)
    }

    /**
     * Sends each machine the phone has registered with its roster whenever
     * that changes, until cancelled: a machine added, removed or replaced, or
     * one whose identity a registration answered.
     */
    private suspend fun keepRosters() = coroutineScope {
        state.map { all -> all.map { it.host to it.identity } }.distinctUntilChanged().collect { all ->
            for ((host, _) in all) launch { sendRoster(host, always = false) }
        }
    }

    /**
     * Sends [host] its roster, every other machine with a known identity, when
     * [always] or when it differs from the one [host] last took. One that fails
     * is sent again at the next change or registration.
     */
    private suspend fun sendRoster(host: String, always: Boolean) {
        val phone = pushes?.phone ?: return
        val connection = connection(host)
        if (!connection.registered) return
        connection.rosterLock.withLock {
            val peers = rosterOf(host, state.value) ?: return
            if (!always && peers == connection.roster) return
            try {
                connection.server.roster(RosterRequest(phone, peers))
                connection.roster = peers
            } catch (_: IOException) {
            }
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
        change(host) { it.start(press) }
        val connection = connection(host)
        scope.launch {
            val outcome = connection.server.press(actRequest(item, ask, action, input))
            change(host) { it.end(press, outcome) }
            connection.pressed = true
            connection.wake.trySend(Unit)
        }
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
        change(host) { m -> m.copy(snoozes = m.snoozes.filterNot { it.id == id }) }
    }

    /** The snooze of the card [id] of [host] whose time is up, which it takes away, or null when none is. */
    fun takeSnooze(host: String, id: String): Snooze? {
        var taken: Snooze? = null
        change(host) { m ->
            taken = m.snoozes.find { it.id == id && it.until <= now() }
            m.copy(snoozes = m.snoozes - setOfNotNull(taken))
        }
        return taken
    }

    fun dismiss(host: String, unsent: Unsent) {
        change(host) { it.copy(unsent = it.unsent - unsent) }
    }

    private fun machine(host: String) = state.value.find { it.host == host }

    private fun saved(machines: List<Machine>, removed: Set<String>) =
        Saved(machines.map { SavedMachine(it.host, it.list, it.readAt, it.unsent, it.snoozes, it.presence, it.heardCardAt, it.identity) }, removed)

    private fun connection(host: String) = connections.getOrPut(host) { Connection(server(host)) }

    private fun change(host: String, to: (Machine) -> Machine) {
        update { all -> all.map { if (it.host == host) to(it) else it } }
    }

    private fun update(to: (List<Machine>) -> List<Machine>) {
        state.update(to)
        settle()
    }

    /** Ends the front's connecting once no machine holds it. */
    private fun settle() {
        front.update { if (it.connecting && state.value.none { m -> m.holdsFront }) it.copy(connecting = false) else it }
    }
}

/** The roster of [host] among [machines]: every other machine with a known identity, at its host. Null when [host] is not listed. */
fun rosterOf(host: String, machines: List<Machine>): List<Peer>? {
    if (machines.none { it.host == host }) return null
    return machines.filter { it.host != host }.mapNotNull { m -> m.identity?.let { Peer(it.id, it.publicKey, m.host) } }
}

/** The host in what the operator typed or pasted, such as `https://mac.tail1234.ts.net:8738/`, or null when it has none. */
fun hostOf(typed: String): String? =
    "https://${typed.trim().substringAfter("://")}".toHttpUrlOrNull()?.host?.trimEnd('.')?.ifEmpty { null }
