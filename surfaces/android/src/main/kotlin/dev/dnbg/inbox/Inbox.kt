package dev.dnbg.inbox

import java.io.IOException
import kotlin.time.Duration
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineDispatcher
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.channels.Channel
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.collectLatest
import kotlinx.coroutines.flow.conflate
import kotlinx.coroutines.flow.distinctUntilChanged
import kotlinx.coroutines.flow.flowOn
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.Serializable
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull

/** Whether the app is in touch with a machine. Only the cards of a [Reachable] one can be pressed. */
sealed interface Link {
    /** No answer yet since the app came to the front. */
    data object Waiting : Link
    data object Reachable : Link
    data class Failed(val reason: String) : Link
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
    val settlesCard: Boolean get() = outcome is Outcome.Done && action.id != "merge"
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
) {
    /** Whether it holds anything the operator filled in. */
    val filled: Boolean get() = text != null || answers.isNotEmpty()
}

/** A snooze of the card [id] until [until], in Unix milliseconds. [blocked] is whether that card is a blocked one. */
@Serializable
data class Snooze(val id: String, val agent: String, val blocked: Boolean, val until: Long) {
    /** Whether it keeps [item] away: its own card, and, for a blocked card's, one whose screen could not be read, since that may be the snoozed prompt. */
    fun covers(item: Item) = item.id == id || (blocked && item.unread && item.agent.address == agent)

    /** Whether it goes on at [now] beside [items]: its time is not up and its agent has no other card. A card that is only missing ends none, since a server leaves out a terminal it could not read. */
    fun liveAt(now: Long, items: List<Item>) = until > now && items.none { it.agent.address == agent && !covers(it) }
}

/** The lengths a snooze can have, by their labels. */
val SNOOZE_LENGTHS = linkedMapOf("15m" to 15 * 60_000L, "1h" to 60 * 60_000L, "4h" to 240 * 60_000L)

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
) {
    val items: List<Item> get() = list?.items.orEmpty()

    /** The cards to show at [now]: those no snooze keeps away and no press has just answered. */
    fun shown(now: Long): List<Item> = items.filter { item ->
        snoozes.none { it.until > now && it.covers(item) } && presses[item.id]?.let { it.settlesCard && !it.settled } != true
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
     * The machine with [list] in place of its last one. [ended] are the
     * numbers of the presses that had ended before the list was requested:
     * one is settled once such a list no longer names its card as pressed.
     * What was not sent on a card that left stays behind.
     */
    fun read(list: ItemList, at: Long, ended: Set<Long>): Machine {
        val shown = list.items.map { it.id }.toSet()
        return copy(
            list = list,
            readAt = at,
            link = Link.Reachable,
            presses = presses
                .mapValues { (_, p) -> if (p.number in ended && p.item.id !in list.pressed) p.copy(settled = true) else p }
                .filter { (id, p) -> !p.settled || id in shown },
            unsent = unsent.map { if (it.on in shown) it else it.copy(on = null) },
            snoozes = snoozes.filter { it.liveAt(at, list.items) },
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

    fun snooze(item: Item, until: Long): Machine = copy(
        snoozes = snoozes.filterNot { it.id == item.id } + Snooze(item.id, item.agent.address, item.asks.first().kind == "blocked", until),
    )

    private fun forget(item: Item, ask: Ask?, action: Action) =
        copy(unsent = unsent.filterNot { it.on == item.id && it.isFor(ask, action) && it.reason == null })

    private fun keep(item: Item, ask: Ask?, action: Action, text: String?, answers: List<Given>, reason: String?): Machine {
        val number = unsent.find { it.on == item.id && it.isFor(ask, action) }?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val kept = Unsent(number, agentTitle(item.agent), ask?.key, action.id, action.label, text, answers, reason, item.id)
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun Unsent.isFor(of: Ask?, button: Action) = ask == of?.key && action == button.id

    private fun given(item: Item, answers: List<Answer>) = answers.mapNotNull { a ->
        item.asks.find { it.key == a.ask }?.let { Given(a.ask, it.text, a.text, a.option) }
    }
}

/**
 * The machines' cards and the operator's presses. It draws nothing and decides
 * nothing about cards: the servers do.
 */
class Inbox(
    private val store: Store,
    private val scope: CoroutineScope,
    private val now: () -> Long = System::currentTimeMillis,
    private val interval: Duration = 2.seconds,
    private val io: CoroutineDispatcher = Dispatchers.IO,
    private val server: (host: String) -> Server,
) {
    private class Connection(val server: Server) {
        /** Holds at most one request to read the list without waiting out the interval. */
        val wake = Channel<Unit>(Channel.CONFLATED)
    }

    private val connections = mutableMapOf<String, Connection>()
    private val state = MutableStateFlow(store.load().machines.map { Machine(it.host, it.list, it.readAt, unsent = it.unsent, snoozes = it.snoozes) })
    private var pressed = 0L

    val machines: StateFlow<List<Machine>> = state.asStateFlow()

    init {
        scope.launch {
            state.map { all -> Saved(all.map { SavedMachine(it.host, it.list, it.readAt, it.unsent, it.snoozes) }) }
                .distinctUntilChanged()
                .conflate()
                .map {
                    try {
                        store.save(it)
                    } catch (_: IOException) {
                        // Such as a full phone. Nothing on screen needs the file, and the next list read saves again.
                    }
                }
                .flowOn(io)
                .collect {}
        }
    }

    fun add(host: String) {
        state.update { all -> if (all.any { it.host == host }) all else all + Machine(host) }
    }

    fun remove(host: String) {
        state.update { all -> all.filter { it.host != host } }
    }

    /** Keeps every machine's cards up to date, each on its own, until cancelled. */
    suspend fun follow() {
        state.map { all -> all.map { it.host } }.distinctUntilChanged().collectLatest { hosts ->
            coroutineScope { hosts.forEach { launch { follow(it) } } }
        }
    }

    /** Reads [host]'s cards until cancelled, the first time with their facts read again, since they may be old while the app was away. */
    private suspend fun follow(host: String) {
        val connection = connection(host)
        try {
            var fresh = true
            while (true) {
                read(host, connection.server, fresh)
                fresh = false
                withTimeoutOrNull(interval) { connection.wake.receive() }
            }
        } finally {
            change(host) { it.copy(link = Link.Waiting) }
        }
    }

    private suspend fun read(host: String, server: Server, fresh: Boolean) {
        val ended = machine(host)?.presses?.values.orEmpty().filter { it.outcome != null }.map { it.number }.toSet()
        try {
            val list = server.cards(fresh)
            change(host) { it.read(list, now(), ended) }
        } catch (e: IOException) {
            change(host) { it.copy(link = Link.Failed(e.text())) }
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
            connection.wake.trySend(Unit)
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

    /** Keeps the card [item] of [host] away for [millis], unless its agent moves on. */
    fun snooze(host: String, item: Item, millis: Long) {
        change(host) { it.snooze(item, now() + millis) }
    }

    fun dismiss(host: String, unsent: Unsent) {
        change(host) { it.copy(unsent = it.unsent - unsent) }
    }

    private fun machine(host: String) = state.value.find { it.host == host }

    private fun connection(host: String) = connections.getOrPut(host) { Connection(server(host)) }

    private fun change(host: String, to: (Machine) -> Machine) {
        state.update { all -> all.map { if (it.host == host) to(it) else it } }
    }
}

/** The host in what the operator typed or pasted, such as `https://mac.tail1234.ts.net:8738/`, or null when it has none. */
fun hostOf(typed: String): String? =
    "https://${typed.trim().substringAfter("://")}".toHttpUrlOrNull()?.host?.trimEnd('.')?.ifEmpty { null }
