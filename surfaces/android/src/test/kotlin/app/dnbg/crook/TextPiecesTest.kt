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

    // A piece that is more than text is in braces, its marks first, as in the file.
    private fun written(pieces: List<TextPiece>) = pieces.joinToString("") { p ->
        val marks = listOfNotNull("bold".takeIf { p.bold }, p.press?.name?.lowercase()).joinToString(" ")
        if (marks.isEmpty()) p.text else "{$marks:${p.text}${p.url?.let { ">$it" }.orEmpty()}}"
    }

    @Test
    fun `an agent's Markdown shows as blocks, with its code to copy and its links to open`() {
        for (case in Json.parseToJsonElement(Layouts.text("context-blocks.json")).jsonArray.map { it.jsonObject }) {
            val got = contextBlocks(case.getValue("text").jsonPrimitive.content).map { b ->
                when (b) {
                    is ContextBlock.Heading -> listOf("heading", written(contextPieces(b.text)))
                    is ContextBlock.Item -> listOf("item ${b.depth} ${b.marker}", written(contextPieces(b.text)))
                    is ContextBlock.Paragraph -> listOf("text", written(contextPieces(b.text)))
                    is ContextBlock.Code -> listOf("code", b.text)
                    is ContextBlock.Table -> listOf("table", b.text)
                }
            }
            assertEquals(case.getValue("blocks").jsonArray.map { block -> block.jsonArray.map { it.jsonPrimitive.content } }, got)
        }
    }
}
