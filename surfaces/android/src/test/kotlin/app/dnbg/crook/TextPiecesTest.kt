package app.dnbg.crook

import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonArray
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertEquals
import org.junit.Test

class TextPiecesTest {
    @Test
    fun `what was in backticks copies, web links open, and the text stays as it was`() {
        for (case in Json.parseToJsonElement(Layouts.text("text-spans.json")).jsonArray.map { it.jsonObject }) {
            val text = case.getValue("text").jsonPrimitive.content
            val pieces = textPieces(text)
            assertEquals(text, pieces.joinToString("") { it.text })
            val want = case.getValue("presses").jsonArray.map { press -> press.jsonArray.map { it.jsonPrimitive.content } }
            assertEquals(want, pieces.filter { it.press != null }.map { listOf(it.press!!.name.lowercase(), it.text) })
        }
    }
}
