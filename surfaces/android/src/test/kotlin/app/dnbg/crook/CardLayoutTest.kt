package app.dnbg.crook

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Assert.assertEquals
import org.junit.Test

class CardLayoutTest {
    private val itemLists = Examples.of("item-list")

    @Test
    fun `every golden layout is of an item list example`() {
        assertEquals(itemLists.keys.map(Layouts::of).sorted(), Layouts.names().sorted())
    }

    @Test
    fun `each card is laid out as its golden file says`() {
        for ((name, text) in itemLists) {
            val layouts = JsonArray(
                parseItemList(text).items.map { item ->
                    buildJsonObject {
                        put("item", item.id)
                        put("layout", Json.encodeToJsonElement(CardLayout.serializer(), cardLayout(item)))
                    }
                },
            )
            assertEquals(Layouts.of(name), Json.parseToJsonElement(Layouts.text(Layouts.of(name))), layouts)
        }
    }

    @Test
    fun `a card-level link is in the corner row, in the card's order among its navigate actions`() {
        val item = Examples.list("item-list.json").items.first()
        val link = Action("docs", "Docs", "navigate", target = Target(url = "https://example.com/docs"))
        assertEquals(listOf("react", "context", "info", "docs", "jump", "snooze"), cardLayout(item.copy(actions = listOf(link) + item.actions)).corner)
    }
}
