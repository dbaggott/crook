package dev.dnbg.inbox

import java.io.File
import java.nio.file.Files
import java.nio.file.StandardCopyOption.ATOMIC_MOVE
import kotlinx.serialization.Serializable
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject

/**
 * What outlives the app: the machines, each with its last cards, what the
 * operator did not get through, and their snoozes, and the hosts of the
 * removed machines that have yet to drop this phone.
 */
data class Saved(val machines: List<SavedMachine> = emptyList(), val removed: Set<String> = emptySet())

data class SavedMachine(
    val host: String,
    val list: ItemList? = null,
    val readAt: Long? = null,
    val unsent: List<Unsent> = emptyList(),
    val snoozes: List<Snooze> = emptyList(),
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
    )

    /** What was saved, without the cards an earlier version of the app wrote that this one can't read. */
    fun load(): Saved {
        if (!file.exists()) return Saved()
        val stored = wire.decodeFromString(Stored.serializer(), file.readText())
        return Saved(
            stored.machines.map { (host, cards, readAt, unsent, snoozes) ->
                val list = try {
                    cards?.let(::parseItemList)
                } catch (_: SerializationException) {
                    null
                }
                SavedMachine(host, list, readAt.takeIf { list != null }, unsent, snoozes.mapNotNull(::snoozeOf))
            },
            stored.removed,
        )
    }

    /** Replaces the file whole, one save at a time, so that it is never half written. */
    @Synchronized
    fun save(saved: Saved) {
        val stored = Stored(
            saved.machines.map { (host, list, readAt, unsent, snoozes) ->
                StoredMachine(host, list?.let { wire.encodeToString(ItemList.serializer(), it) }, readAt, unsent, snoozes.map { wire.encodeToJsonElement(Snooze.serializer(), it) })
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
