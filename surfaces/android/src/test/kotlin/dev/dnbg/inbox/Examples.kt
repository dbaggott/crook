package dev.dnbg.inbox

import java.io.File

/** The protocol's examples, read from dnbg-inbox/protocol/examples/ itself. */
object Examples {
    private val dir = File(System.getProperty("protocol.examples")!!)

    fun of(schema: String): Map<String, String> =
        dir.listFiles()!!.filter { it.name.startsWith("$schema.") }.associate { it.name to it.readText() }

    fun text(name: String): String = File(dir, name).readText()

    fun list(name: String): ItemList = parseItemList(text(name))
}

/** The card whose id ends in [key]. */
fun ItemList.item(key: String): Item = items.first { it.id.endsWith(":$key") }

/** The ask with [key], whatever its card. */
fun ItemList.ask(key: String): Ask = items.flatMap { it.asks }.first { it.key == key }

fun Item.action(id: String): Action = actions.first { it.id == id }
