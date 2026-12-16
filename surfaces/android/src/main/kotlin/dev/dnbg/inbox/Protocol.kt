package dev.dnbg.inbox

import kotlinx.serialization.EncodeDefault
import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json

// The server's messages, as dnbg-inbox/protocol/ describes them.

const val PROTOCOL_VERSION = 2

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
)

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
    version < PROTOCOL_VERSION -> "the machine's inbox is older than this app. Update dnbg-inbox on it, as dnbg-inbox/README.md says."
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
