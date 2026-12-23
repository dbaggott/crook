package app.dnbg.crook

import java.io.File
import java.nio.file.Files
import java.nio.file.StandardCopyOption.ATOMIC_MOVE
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

/**
 * What outlives the app: the machines, each with its last cards, what the
 * operator did not get through, their snoozes, their presence and the peers'
 * presence their cards carried, the request of each agent's card the operator
 * knows waits on them, what their presses said and has yet to be seen, their reactions, and the
 * hosts of the removed machines that have yet to drop this phone.
 */
data class Saved(val machines: List<SavedMachine> = emptyList(), val removed: Set<String> = emptySet())

data class SavedMachine(
    val host: String,
    val list: ItemList? = null,
    val readAt: Long? = null,
    val unsent: List<Unsent> = emptyList(),
    val snoozes: List<Snooze> = emptyList(),
    val presence: Presence? = null,
    val heardCardAt: Long? = null,
    val identity: Identity? = null,
    val relayed: List<Relayed> = emptyList(),
    val aware: Map<String, String> = emptyMap(),
    val said: List<Said> = emptyList(),
    val reacted: Map<String, Set<String>> = emptyMap(),
)

class Store(private val file: File) {
    /**
     * The file's form. [StoredMachine.cards] is the list's JSON as a string, so
     * that the machines can still be read after the protocol changed.
     */
    @Serializable
    private data class Stored(val machines: List<StoredMachine>, val removed: Set<String> = emptySet())

    @Serializable
    private data class StoredMachine(
        val host: String,
        val cards: String? = null,
        val readAt: Long? = null,
        val unsent: List<Unsent> = emptyList(),
        /** Each snooze holds a card, so each is decoded on its own, as [cards] is. */
        val snoozes: List<JsonElement> = emptyList(),
        val presence: Presence? = null,
        val heardCardAt: Long? = null,
        val identity: Identity? = null,
        val relayed: List<Relayed> = emptyList(),
        val aware: Map<String, String> = emptyMap(),
        val said: List<Said> = emptyList(),
        val reacted: Map<String, Set<String>> = emptyMap(),
    )

    /** What was saved, without the cards an earlier version of the app wrote that this one can't read. */
    fun load(): Saved {
        if (!file.exists()) return Saved()
        val stored = wire.decodeFromString(Stored.serializer(), file.readText())
        return Saved(
            stored.machines.map { (host, cards, readAt, unsent, snoozes, presence, heardCardAt, identity, relayed, aware, said, reacted) ->
                val list = try {
                    cards?.let(::parseItemList)
                } catch (_: SerializationException) {
                    null
                }
                SavedMachine(host, list, readAt.takeIf { list != null }, unsent, snoozes.mapNotNull(::snoozeOf), presence, heardCardAt, identity, relayed, aware, said, reacted)
            },
            stored.removed,
        )
    }

    /** Replaces the file whole, one save at a time, so that it is never half written. */
    @Synchronized
    fun save(saved: Saved) {
        val stored = Stored(
            saved.machines.map { (host, list, readAt, unsent, snoozes, presence, heardCardAt, identity, relayed, aware, said, reacted) ->
                StoredMachine(host, list?.let { wire.encodeToString(ItemList.serializer(), it) }, readAt, unsent, snoozes.map { wire.encodeToJsonElement(Snooze.serializer(), it) }, presence, heardCardAt, identity, relayed, aware, said, reacted)
            },
            saved.removed,
        )
        file.replace(wire.encodeToString(Stored.serializer(), stored))
    }
}

/** The snooze in [json], without its card when an earlier version of the app wrote one this one can't read. */
private fun snoozeOf(json: JsonElement): Snooze? = try {
    wire.decodeFromJsonElement(Snooze.serializer(), json)
} catch (_: SerializationException) {
    (json as? JsonObject)?.let { o ->
        try {
            wire.decodeFromJsonElement(Snooze.serializer(), JsonObject(o - "card"))
        } catch (_: SerializationException) {
            null
        }
    }
}

/** Replaces the file whole with [text], so that it is never half written. */
fun File.replace(text: String) {
    val next = File("$path.next")
    next.outputStream().use {
        it.write(text.encodeToByteArray())
        it.fd.sync()
    }
    Files.move(next.toPath(), toPath(), ATOMIC_MOVE)
}
