package app.dnbg.crook

import kotlinx.serialization.EncodeDefault
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json

// The server's messages, as protocol/ describes them.

const val PROTOCOL_VERSION = 3

@OptIn(ExperimentalSerializationApi::class)
val wire = Json {
    ignoreUnknownKeys = true
    explicitNulls = false
}

@Serializable
data class ItemList(
    @OptIn(ExperimentalSerializationApi::class) @EncodeDefault val version: Int = PROTOCOL_VERSION,
    val items: List<Item>,
    val pressed: List<String> = emptyList(),
    /** When the server began to compute it, in Unix milliseconds on the clock of its events, or 0 from `ls`. */
    val time: Long = 0,
)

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
    /** What the core read of the agent to decide the card, from a crook that sends it. */
    val debug: Debug? = null,
)

/** What the core read of an agent to decide its card, for the operator to look into. Nothing decides by it. */
@Serializable
data class Debug(
    /** The terminal's foreground pid, and Herdr's turn. */
    val pid: Int,
    val turn: Long,
    /** Herdr's status message. */
    val message: String? = null,
    /** The agent's `crook` label as read, and why it was refused. */
    val label: String? = null,
    val labelError: String? = null,
    /** What the card decision made of the label: none, refused, otherAgent, started or ended. */
    val labelState: String,
)

/** Whether it is a blocked agent's card, which answers a prompt on its screen. */
val Item.isBlocked: Boolean get() = asks.firstOrNull()?.kind == "blocked"

@Serializable
data class Agent(
    val address: String,
    val where: String,
    val title: String,
    val harness: String,
    val status: String,
)

@Serializable
data class Ask(
    val key: String,
    val kind: String,
    val text: String,
    val options: List<String> = emptyList(),
    val command: String? = null,
    val subject: Subject? = null,
    /** The buttons of this ask alone. */
    val actions: List<Action>,
)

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
)

@Serializable
data class Target(val terminal: String? = null, val url: String? = null)

/** The answer to one ask: a text, or one of its options. */
@Serializable
data class Answer(val ask: String, val text: String? = null, val option: String? = null)

@Serializable
data class ActRequest(
    val item: String,
    val action: String,
    val ask: String? = null,
    val text: String? = null,
    val answers: List<Answer>? = null,
)

@Serializable
data class ActResult(val version: Int, val result: String, val message: String? = null)

/** What a push holds: one change to one machine's cards, or whether someone is at the machine. */
@Serializable
data class Event(
    val version: Int,
    val machine: String,
    /** When the server began to compute the list it came from, or for a [PRESENCE], when it read the machine's input, in Unix milliseconds. */
    val time: Long,
    val kind: String,
    /** For a [CARD]: the agent's card, cut short to fit. */
    val card: Item? = null,
    /** For [GONE] and [FACTS]: the agent's address. */
    val agent: String? = null,
    /** For [CURRENT]: the agents that have a card, and those that could not be read. */
    val agents: List<String> = emptyList(),
    val unread: List<String> = emptyList(),
    /**
     * For a [PRESENCE]: whether someone is at the machine, and if so, until
     * when unless renewed; when its last input was; and, when away, whether
     * that is because its screen is locked.
     */
    val present: Boolean? = null,
    val until: Long? = null,
    val input: Long? = null,
    val locked: Boolean? = null,
) {
    /** The agent it is about, or null for a [CURRENT] or a [PRESENCE]. */
    val about: String? get() = card?.agent?.address ?: agent

    companion object {
        const val CARD = "card"
        const val GONE = "gone"
        const val CURRENT = "current"
        const val FACTS = "facts"
        const val PRESENCE = "presence"
    }
}

@Serializable
data class RegisterRequest(
    val phone: String,
    val token: String,
    /** A Tink public keyset, in base64 as JSON has it. */
    @SerialName("public_key") val publicKey: String,
)

@Serializable
data class UnregisterRequest(val phone: String)

fun parseEvent(json: String): Event =
    wire.decodeFromString<Event>(json).also { requireVersion(it.version) }

fun parseItemList(json: String): ItemList =
    wire.decodeFromString<ItemList>(json).also { requireVersion(it.version) }

fun parseActResult(json: String): ActResult =
    wire.decodeFromString<ActResult>(json).also { requireVersion(it.version) }

private fun requireVersion(version: Int) {
    versionProblem(version)?.let { throw SerializationException(it) }
}

/** Which side to update when a machine's inbox speaks [version] of the protocol, or null when it speaks this app's. */
fun versionProblem(version: Int): String? = when {
    version > PROTOCOL_VERSION -> "the machine's inbox is newer than this app. Update the app."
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
