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

fun ItemList.item(id: String): Item = items.first { it.id.endsWith(":$id") }

fun Item.action(id: String): Action = actions.first { it.id == id }
