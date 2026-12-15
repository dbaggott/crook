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

/** What shows this action's input and presses: the agent for an agent action, and otherwise the card. */
fun Action.shownOn(item: Item): String = if (scope == "agent") item.agent.address else item.id

/** A press the operator made, and what came of it. */
data class Press(
    val number: Long,
    val item: Item,
    val action: Action,
    val input: String?,
    /** Null while the press runs. */
    val outcome: Outcome? = null,
    /** Whether a list has arrived that reflects the press. */
    val settled: Boolean = false,
) {
    private val ofAgent get() = action.scope == "agent"

    val shownOn: String get() = action.shownOn(item)

    fun covers(other: Item) = if (ofAgent) other.agent.address == item.agent.address else other.id == item.id
}

/** An action the operator has not got through: they typed its text and did not send it, or its press did nothing. */
@Serializable
data class Unsent(
    val number: Int,
    val agent: String,
    val action: String,
    val label: String,
    /** What the operator typed, when the action takes text. */
    val text: String? = null,
    /** Why its press did nothing, or null when it was not pressed with this text. */
    val reason: String? = null,
    /** The card or agent it is on, as [shownOn] names it, or null once that has left the list. */
    val on: String? = null,
)

data class Machine(
    val host: String,
    /** The last list read, and when, in Unix milliseconds. */
    val list: ItemList? = null,
    val readAt: Long? = null,
    val link: Link = Link.Waiting,
    /** The last press shown on each card and agent, by [Press.shownOn]. */
    val presses: Map<String, Press> = emptyMap(),
    val unsent: List<Unsent> = emptyList(),
) {
    val items: List<Item> get() = list?.items.orEmpty()

    /** What was not sent on cards that have left the list. Each stays until the operator dismisses it. */
    val left: List<Unsent> get() = unsent.filter { it.on == null }

    /** The texts not sent on the card or agent [on]. */
    fun drafts(on: String): List<Unsent> = unsent.filter { it.on == on && it.text != null }

    fun pressable(item: Item): Boolean =
        link == Link.Reachable &&
            item.id !in list?.pressed.orEmpty() &&
            presses.values.none { !it.settled && it.covers(item) }

    /**
     * The machine with [list] in place of its last one. [ended] are the
     * numbers of the presses that had ended before the list was requested:
     * one is settled once such a list no longer names its card as pressed.
     * What was not sent on a card that left stays behind.
     */
    fun read(list: ItemList, at: Long, ended: Set<Long>): Machine {
        val shown = list.items.flatMap { listOf(it.id, it.agent.address) }.toSet()
        return copy(
            list = list,
            readAt = at,
            link = Link.Reachable,
            presses = presses
                .mapValues { (_, p) -> if (p.number in ended && p.item.id !in list.pressed) p.copy(settled = true) else p }
                .filter { (shownOn, p) -> !p.settled || shownOn in shown },
            unsent = unsent.map { if (it.on in shown) it else it.copy(on = null) },
        )
    }

    /** The machine with [press] running. Its text is no longer unsent, and what came of an earlier press on its card is past. */
    fun start(press: Press): Machine = copy(
        presses = presses + (press.shownOn to press),
        unsent = unsent.filterNot { it.on == press.shownOn && (it.action == press.action.id || it.text == null) },
    )

    fun end(press: Press, outcome: Outcome): Machine {
        val ended = copy(presses = presses.mapValues { (_, p) -> if (p.number == press.number) p.copy(outcome = outcome) else p })
        val reason = undoneText(outcome) ?: return ended
        return ended.keep(press.item, press.action, press.input.takeIf { press.action.input == "text" }, reason)
    }

    /** The machine with [text] as what the operator has typed so far for [action] on [item]. */
    fun type(item: Item, action: Action, text: String): Machine =
        if (text.isBlank()) copy(unsent = unsent.filterNot { it.isFor(item, action) && it.text != null }) else keep(item, action, text, reason = null)

    private fun keep(item: Item, action: Action, text: String?, reason: String?): Machine {
        val number = unsent.find { it.isFor(item, action) }?.number ?: ((unsent.maxOfOrNull { it.number } ?: 0) + 1)
        val kept = Unsent(number, agentTitle(item.agent), action.id, action.label, text, reason, action.shownOn(item))
        return copy(unsent = unsent.filterNot { it.number == number } + kept)
    }

    private fun Unsent.isFor(item: Item, of: Action) = on == of.shownOn(item) && action == of.id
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
    private val state = MutableStateFlow(store.load().machines.map { Machine(it.host, it.list, it.readAt, unsent = it.unsent) })
    private var pressed = 0L

    val machines: StateFlow<List<Machine>> = state.asStateFlow()

    init {
        scope.launch {
            state.map { all -> Saved(all.map { SavedMachine(it.host, it.list, it.readAt, it.unsent) }) }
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

    private suspend fun follow(host: String) {
        val connection = connection(host)
        try {
            while (true) {
                read(host, connection.server)
                withTimeoutOrNull(interval) { connection.wake.receive() }
            }
        } finally {
            change(host) { it.copy(link = Link.Waiting) }
        }
    }

    private suspend fun read(host: String, server: Server) {
        val ended = machine(host)?.presses?.values.orEmpty().filter { it.outcome != null }.map { it.number }.toSet()
        try {
            val list = server.cards()
            change(host) { it.read(list, now(), ended) }
        } catch (e: IOException) {
            change(host) { it.copy(link = Link.Failed(e.text())) }
        }
    }

    /**
     * Sends a press of [action], an effect, on the card [item] of [host], once,
     * unless the card is not pressable. It runs to its end even when the app
     * leaves the front.
     */
    fun press(host: String, item: Item, action: Action, input: String? = null) {
        if (machine(host)?.pressable(item) != true) return
        val press = Press(++pressed, item, action, input)
        change(host) { it.start(press) }
        val connection = connection(host)
        scope.launch {
            val outcome = connection.server.press(actRequest(item, action, input))
            change(host) { it.end(press, outcome) }
            connection.wake.trySend(Unit)
        }
    }

    /** Keeps what the operator has typed so far for [action] on [item], which a press of it takes. */
    fun draft(host: String, item: Item, action: Action, text: String) {
        change(host) { it.type(item, action, text) }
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
