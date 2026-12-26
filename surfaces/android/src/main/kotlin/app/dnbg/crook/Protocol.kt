package app.dnbg.crook

import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json

// The server's messages, as protocol/ describes them.

const val PROTOCOL_VERSION = 7

@OptIn(ExperimentalSerializationApi::class)
val wire = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
}

@Serializable
data class ItemList(
    val protocolVersion: Int,
    /** The release version of the crook that sent it, or dev. */
    val crookVersion: String,
    val items: List<Item>,
    val pressed: List<String> = emptyList(),
    /** When the server began to compute it, in Unix milliseconds on the clock of its events, or 0 from `ls`. */
    val observedAtMs: Long = 0,
    /** The integrations its core could not read, whose agents it may have left out. */
    val unreadable: List<Unreadable> = emptyList(),
    /** The reactions its core takes, none from one older than them. */
    val reactions: List<Reaction> = emptyList(),
)

/** An integration that a machine's core could not read, named by [title], and why. */
@Serializable
data class Unreadable(val integration: String, val title: String, val error: String)

/** One agent's card. */
@Serializable
data class Item(
    val id: String,
    val agent: Agent,
    val asks: List<Ask>,
    /** The card's own buttons. */
    val actions: List<Action>,
    val source: String,
    /** A blocked card whose screen could not be read, which may be any prompt of its agent. */
    val unread: Boolean = false,
    /** What the agent said before it asked, when that says more than [asks]. */
    val context: String? = null,
    /** Whether crook read all that the agent said, so that without a [context] it said nothing more. */
    val contextRead: Boolean = false,
    /** What the core made of the agent's report to decide the card, from a crook that sends it. */
    val report: Report? = null,
    /** On a card of a turn's asks, the request they belong to, which their repeats keep, and a digest of them. */
    val request: String? = null,
    val digest: String? = null,
    /** What crook 6 called it, while the app may still hold something under that. */
    val former: Former? = null,
)

/** A card's [id], [agent] and [request] as crook 6 named them. */
@Serializable
data class Former(val id: String, val agent: String, val request: String? = null)

/** What the core made of an agent's report to decide its card, for the operator to look into. Nothing decides by it. */
@Serializable
data class Report(
    /** The report as it was made, and why it was refused. */
    val raw: String? = null,
    val error: String? = null,
    /** What the card decision made of the report: none, refused, started or ended. */
    val state: String,
)

/** Whether it is a blocked agent's card, which answers a prompt on its screen. */
val Item.isBlocked: Boolean get() = asks.firstOrNull()?.kind == "blocked"

@Serializable
data class Agent(
    /** Names it on its machine. Empty in a card of crook 6, which the app may still hold. */
    val name: String = "",
    val title: String,
    val harness: String,
    val status: String,
    val pid: Int,
    val turn: Long,
    /** What its status says. */
    val message: String? = null,
    /** The integration it is in, or null for none, and its address there, which only Jump goes by, and what the operator calls that place. */
    val integration: String? = null,
    val address: String? = null,
    val where: String = "",
    /** The folder its session works in. */
    val folder: String? = null,
) {
    /** What the app keys everything it holds of the agent by. */
    val key: String get() = name.ifEmpty { address.orEmpty() }
}

@Serializable
data class Ask(
    val key: String,
    val kind: String,
    val text: String,
    val options: List<Option> = emptyList(),
    /** Whether an answer can be several of [options], and a text with them. */
    val multiSelect: Boolean = false,
    val command: String? = null,
    val subject: Subject? = null,
    /** The buttons of this ask alone. */
    val actions: List<Action>,
)

/** One of the answers to choose from, with what its author says of it. */
@Serializable
data class Option(val label: String, val description: String? = null)

@Serializable
data class Subject(
    val url: String,
    val kind: String? = null,
    val facts: List<Fact> = emptyList(),
)

@Serializable
data class Fact(val name: String, val value: String)

@Serializable
data class Action(
    val id: String,
    val label: String,
    val kind: String,
    val input: String? = null,
    val target: Target? = null,
    /** What the author of a prompt says of the option this button is. */
    val description: String? = null,
    /** Whether the card's Send carries it out while the operator has it ticked, as it is at first. */
    val tick: Boolean = false,
)

@Serializable
data class Target(val terminal: String? = null, val url: String? = null)

/** The answer to one ask: a text, or the labels of the [options] chosen, or both where the ask takes several answers, or the id of the ask's ticked [action]. */
@Serializable
data class Answer(val ask: String, val text: String? = null, val options: List<String> = emptyList(), val action: String? = null)

@Serializable
data class ActRequest(
    val item: String,
    val action: String,
    val ask: String? = null,
    val text: String? = null,
    val answers: List<Answer>? = null,
)

@Serializable
data class ActResult(
    val protocolVersion: Int,
    val result: String,
    val message: String? = null,
    /** What the agent has yet to be told, from a press that asked not to wait for that, as the app's never do. */
    val untold: String? = null,
)

/** What a push holds: one change to one machine's cards, or whether someone is at the machine. */
@Serializable
data class Event(
    val protocolVersion: Int,
    val machine: String,
    /** When the server began to compute the list it came from, or for a [PRESENCE], when it read the machine's input, in Unix milliseconds. */
    val observedAtMs: Long,
    val kind: String,
    /** For a [CARD]: the agent's card, cut short to fit. */
    val card: Item? = null,
    /** For [GONE] and [FACTS]: the agent's name. */
    val agent: String? = null,
    /** For [CURRENT]: the agents that have a card. */
    val agents: List<String> = emptyList(),
    /**
     * For a [PRESENCE]: whether someone is at the machine, and if so, until
     * when unless renewed; when its last input was; and, when away, whether
     * that is because its screen is locked. Times are Unix milliseconds.
     */
    val present: Boolean? = null,
    val presentUntilMs: Long? = null,
    val lastInputAtMs: Long? = null,
    val locked: Boolean? = null,
    /** For a [CARD]: the latest presence reports its server holds. */
    val presence: List<PresenceEntry> = emptyList(),
) {
    /** The agent it is about, or null for a [CURRENT] or a [PRESENCE]. */
    val about: String? get() = card?.agent?.key ?: agent

    companion object {
        const val CARD = "card"
        const val GONE = "gone"
        const val CURRENT = "current"
        const val FACTS = "facts"
        const val PRESENCE = "presence"
    }
}

/**
 * A presence report that rides on a card: what a [Event.PRESENCE] says, as of
 * [observedAtMs], of the peer [machine], which the card's server reaches at
 * [address], or of the card's own server when that is null.
 */
@Serializable
data class PresenceEntry(
    val present: Boolean,
    val presentUntilMs: Long? = null,
    val lastInputAtMs: Long,
    val locked: Boolean? = null,
    val observedAtMs: Long,
    val machine: String? = null,
    val address: String? = null,
) {
    val presence: Presence get() = Presence(present, presentUntilMs ?: 0, observedAtMs, lastInputAtMs, locked == true)
}

@Serializable
data class RegisterRequest(
    val phone: String,
    val token: String,
    /** A Tink public keyset, in base64 as JSON has it. */
    val publicKey: String,
)

/** What a server answers a registration it took: an ok, with its identity unless it is older than identities. */
@Serializable
data class RegisterResult(
    val protocolVersion: Int,
    val result: String,
    val message: String? = null,
    val id: String? = null,
    /** A Tink public keyset, in base64 as JSON has it. */
    val publicKey: String? = null,
) {
    val identity: Identity? get() = if (id != null && publicKey != null) Identity(id, publicKey) else null
}

/** A machine's identity among the operator's machines: its id, and the key that verifies what it signs, in base64. */
@Serializable
data class Identity(val id: String, val publicKey: String)

@Serializable
data class UnregisterRequest(val phone: String)

/** A reaction to a card that a core takes. */
@Serializable
data class Reaction(val id: String, val label: String)

/** One reaction to a card, set or taken back. It says what the card was, since it can leave meanwhile. */
@Serializable
data class ReactRequest(val item: String, val request: String? = null, val reaction: String, val on: Boolean, val card: ReactedCard)

@Serializable
data class ReactedCard(val title: String, val folder: String? = null, val harness: String, val integration: String? = null, val asks: List<ReactedAsk>)

@Serializable
data class ReactedAsk(val key: String, val kind: String, val text: String, val options: List<String> = emptyList(), val subject: String? = null)

fun reactRequest(item: Item, reaction: String, on: Boolean) = ReactRequest(
    item.id,
    item.request,
    reaction,
    on,
    ReactedCard(
        item.agent.title,
        item.agent.folder,
        item.agent.harness,
        item.agent.integration,
        item.asks.map { ask -> ReactedAsk(ask.key, ask.kind, ask.text, ask.options.map { it.label }, ask.subject?.url) },
    ),
)

/** What a reaction to the card is of, and whether its context is open is kept by: its request, which the repeats of its asks keep, or else the card. */
val Item.requestKey: String get() = request ?: id

fun parseEvent(json: String): Event = parseVersioned(json)

fun parseItemList(json: String): ItemList = parseVersioned(json)

fun parseActResult(json: String): ActResult = parseVersioned(json)

fun parseRegisterResult(json: String): RegisterResult = parseVersioned(json)

/** The part of every document the server sends that every version of the protocol keeps, and the crook that sent it, which lists name. */
@Serializable
private data class Versioned(val protocolVersion: Int, val crookVersion: String? = null)

/** A document of another version of the protocol, from the crook of [crookVersion] when it says. */
class OtherVersion(message: String, val crookVersion: String?) : SerializationException(message)

/** [json] as a [T], read only once its version is this app's, so that one of another version says which side to update whatever else changed. */
private inline fun <reified T> parseVersioned(json: String): T {
    val sent = wire.decodeFromString<Versioned>(json)
    versionProblem(sent.protocolVersion)?.let { throw OtherVersion(it, sent.crookVersion) }
    return wire.decodeFromString<T>(json)
}

/** Which side to update when a machine's inbox speaks [version] of the protocol, or null when it speaks this app's. */
fun versionProblem(version: Int): String? = when {
    version > PROTOCOL_VERSION -> "the machine's inbox is newer than this app. Update the app, in its Settings tab."
    version < PROTOCOL_VERSION -> "the machine's inbox is older than this app. Update crook on it, as its README says."
    else -> null
}

/**
 * What a press sends: the button [action] of [ask], or of the card when that is
 * null, with the text typed for a button that takes text, or the answers given
 * on the card.
 */
data class Input(val text: String? = null, val answers: List<Answer> = emptyList())

/** The request for a press of [action] on [item], with what the operator typed or chose. */
fun actRequest(item: Item, ask: Ask?, action: Action, input: Input) = ActRequest(
    item = item.id,
    action = action.id,
    ask = ask?.key,
    text = input.text.takeIf { action.input == "text" },
    answers = input.answers.takeIf { action.input == "answers" || action.input == "choices" },
)
