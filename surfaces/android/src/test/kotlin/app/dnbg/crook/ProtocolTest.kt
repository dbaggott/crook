package app.dnbg.crook

import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class ProtocolTest {
    // Writing back what was read gives the example again, so nothing in it
    // was dropped or misread.
    @Test
    fun `every item list example is read whole`() {
        val examples = Examples.of("item-list")
        assertTrue(examples.isNotEmpty())
        for ((name, text) in examples) {
            assertEquals(name, Json.parseToJsonElement(text), wire.encodeToJsonElement(ItemList.serializer(), parseItemList(text)))
        }
    }

    @Test
    fun `every act result example is read whole`() {
        val examples = Examples.of("act-result")
        assertTrue(examples.isNotEmpty())
        for ((name, text) in examples) {
            assertEquals(name, Json.parseToJsonElement(text), wire.encodeToJsonElement(ActResult.serializer(), parseActResult(text)))
        }
    }

    @Test
    fun `every assistant state example is read whole, and a change is written as its examples are`() {
        val examples = Examples.of("assistant-state")
        assertTrue(examples.isNotEmpty())
        for ((name, text) in examples) {
            assertEquals(name, Json.parseToJsonElement(text), wire.encodeToJsonElement(AssistantState.serializer(), parseAssistantState(text)))
        }
        fun written(change: AssistantRequest) = wire.encodeToJsonElement(AssistantRequest.serializer(), change)
        assertEquals(Json.parseToJsonElement(Examples.text("assistant-request.off.json")), written(AssistantRequest(on = false)))
        val whole = Examples.text("assistant-request.json")
        assertEquals(Json.parseToJsonElement(whole), written(wire.decodeFromString(AssistantRequest.serializer(), whole)))
    }

    @Test
    fun `a press is written as the act request examples are`() {
        fun check(name: String, item: Item, ask: Ask?, action: Action, input: Input) = assertEquals(
            name,
            Json.parseToJsonElement(Examples.text(name)),
            wire.encodeToJsonElement(ActRequest.serializer(), actRequest(item, ask, action, input)),
        )
        val turn = Examples.list("item-list.json").item("turn")
        check("act-request.json", turn, null, turn.action("dismiss"), Input())
        check(
            "act-request.reply.json", turn, null, turn.action("reply"),
            Input(answers = listOf(Answer("90aecfa2", "Not yet, the tests are red"), Answer("old-flag", "Drop it, and say so in the changelog"))),
        )
        val prompt = Examples.list("item-list.prompt.json").items.single()
        check(
            "act-request.answer.json", prompt, null, prompt.action("answer"),
            Input(answers = listOf(Answer(prompt.asks[0].key, "Teal, if it stays readable"), Answer(prompt.asks[1].key, options = listOf("Large")))),
        )
        val several = Examples.list("item-list.several-answers.json").items.single()
        check(
            "act-request.several-answers.json", several, null, several.action("answer"),
            Input(answers = listOf(Answer(several.asks[0].key, "Capers", listOf("Cheese", "Basil")), Answer(several.asks[1].key, options = listOf("Stacked")))),
        )
        val merges = Examples.list("item-list.several-merges.json").items.single()
        check(
            "act-request.several-merges.json", merges, null, merges.action("reply"),
            Input(answers = filledIn(merges, mapOf("email" to listOf("Mine")), emptyMap())),
        )
        val picker = Examples.list("item-list.picker.json").items.single()
        val ask = picker.asks.single()
        check("act-request.option.json", picker, ask, ask.actions.last(), Input(text = "A pear"))
    }

    @Test
    fun `a reaction is sent in the form of its example`() {
        val example = wire.decodeFromString(ReactRequest.serializer(), Examples.text("react-request.json"))
        val ask = example.card.asks.single()
        val item = Examples.list("item-list.json").items.first().let { item ->
            item.copy(
                id = example.item,
                request = example.request,
                agent = item.agent.copy(title = example.card.title, folder = example.card.folder, harness = example.card.harness, integration = example.card.integration),
                asks = listOf(Ask(ask.key, ask.kind, ask.text, ask.options.map { Option(it) }, subject = Subject(ask.subject!!), actions = emptyList())),
            )
        }
        val sent = wire.encodeToJsonElement(ReactRequest.serializer(), reactRequest(item, example.reaction, example.on))
        assertEquals(wire.parseToJsonElement(Examples.text("react-request.json")), sent)
    }

    @Test
    fun `another version of the protocol is refused, saying which side to update`() {
        val older = assertThrows(SerializationException::class.java) { parseItemList("""{"protocolVersion": 4, "items": []}""") }
        assertTrue(older.message!!.contains("Update crook"))
        val newer = assertThrows(SerializationException::class.java) { parseItemList("""{"protocolVersion": 8, "lists": []}""") }
        assertTrue(newer.message!!.contains("Update the app"))
    }
}
