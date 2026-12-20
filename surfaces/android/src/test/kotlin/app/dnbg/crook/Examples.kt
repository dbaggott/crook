package app.dnbg.crook

import java.io.File

/** The protocol's examples, read from protocol/examples/ itself. */
object Examples {
    private val dir = File(System.getProperty("protocol.examples")!!)

    fun of(schema: String): Map<String, String> =
        dir.listFiles()!!.filter { it.name.startsWith("$schema.") }.associate { it.name to it.readText() }

    fun text(name: String): String = File(dir, name).readText()

    fun list(name: String): ItemList = parseItemList(text(name))
}

/** The golden card layouts, read from surfaces/card-layout/ itself, by the item-list example each is of. */
object Layouts {
    private val dir = File(System.getProperty("card.layouts")!!)

    /** card-layout.json is item-list.json's, card-layout.<name>.json item-list.<name>.json's. */
    fun of(itemList: String): String = itemList.replaceFirst("item-list", "card-layout")

    fun names(): List<String> = dir.listFiles()!!.map { it.name }.filter { it.startsWith("card-layout") && !it.endsWith(".schema.json") }

    fun text(name: String): String = File(dir, name).readText()
}

/** The card whose id ends in [key]. */
fun ItemList.item(key: String): Item = items.first { it.id.endsWith(":$key") }

/** The ask with [key], whatever its card. */
fun ItemList.ask(key: String): Ask = items.flatMap { it.asks }.first { it.key == key }

fun Item.action(id: String): Action = actions.first { it.id == id }
