package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneOffset

class DebugTest {
    private val agent = Agent("t1", "", "", "claude-code", "idle")
    private fun item(debug: Debug?) = Item("t1:7:w9:turn", agent, emptyList(), emptyList(), "label", debug = debug)

    @Test
    fun `a card's info reads when the agent reported, its pid and turn, and shows the label laid out and the card without what was read`() {
        val written = 1797768000000 // 2026-12-20 12:00:00 UTC
        val label = """{"version":4,"writer":"dnbg","time":$written,"pid":7,"turn":9,"ended":true,"asks":[]}"""
        val info = debugInfo(item(Debug(7, 12, label = label, labelState = "ended")), written + 30_000, written + 5 * 60_000, ZoneOffset.UTC)!!
        assertEquals(
            listOf(
                "Agent reported 2026-12-20 12:00:00, 5m ago",
                "Cards fetched 2026-12-20 12:00:30, 4m ago",
                "Terminal pid 7, Herdr turn 12, idle",
            ),
            info.lines,
        )
        assertTrue(info.label!!.startsWith("{\n  \"version\": 4,"))
        assertEquals(item(null), wire.decodeFromString(Item.serializer(), info.card))
    }

    @Test
    fun `a card's info says when the label is another agent's, refused, or missing, and is null from a crook that sends none`() {
        val other = """{"version":4,"writer":"w","time":1,"pid":8,"turn":2,"ended":false,"asks":[]}"""
        assertTrue("Reported by another agent, pid 8" in debugInfo(item(Debug(7, 3, label = other, labelState = "otherAgent")), null, 1000)!!.lines)
        // A refused label is not another agent's, whatever pid it carries.
        val refusedOther = """{"version":3,"writer":"w","pid":8,"turn":2,"ended":false,"asks":[]}"""
        assertEquals(
            listOf("Terminal pid 7, Herdr turn 3, idle", "Report refused: version 3"),
            debugInfo(item(Debug(7, 3, label = refusedOther, labelError = "version 3", labelState = "refused")), null, 0)!!.lines,
        )
        val refused = debugInfo(item(Debug(7, 3, "Stopped", "not json", "invalid character", "refused")), null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "Herdr says: Stopped", "Report refused: invalid character"), refused.lines)
        assertEquals("not json", refused.label)
        val none = debugInfo(item(Debug(7, 3, labelState = "none")), null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "The agent has reported nothing"), none.lines)
        assertNull(none.label)
        assertNull(debugInfo(item(null), null, 0))
    }
}
