package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneOffset

class DebugTest {
    private fun item(report: Report?, message: String? = null) =
        Item("t1:7:w9:turn", Agent("t1", "", "", "claude-code", "idle", 7, 3, message), emptyList(), emptyList(), "label", report = report)

    @Test
    fun `a card's info reads when the agent reported, the crook that listed it, its pid and turn, and shows the label laid out and the card without the report`() {
        val written = 1797768000000 // 2026-12-20 12:00:00 UTC
        val label = """{"version":6,"writer":"crook","time":$written,"pid":7,"turn":9,"ended":true,"asks":[]}"""
        val info = debugInfo(item(Report(label, state = "ended")), written + 30_000, "3.0.0", written + 5 * 60_000, ZoneOffset.UTC)!!
        assertEquals(
            listOf(
                "Agent reported 2026-12-20 12:00:00, 5m ago",
                "Cards fetched 2026-12-20 12:00:30, 4m ago",
                "crook 3.0.0",
                "Terminal pid 7, Herdr turn 3, idle",
            ),
            info.lines,
        )
        assertTrue(info.label!!.startsWith("{\n  \"version\": 5,"))
        assertEquals(item(null), wire.decodeFromString(Item.serializer(), info.card))
    }

    @Test
    fun `a card's info says when the label is another agent's, refused, or missing, and is null from a crook that sends no report`() {
        val other = """{"version":6,"writer":"w","time":1,"pid":8,"turn":2,"ended":false,"asks":[]}"""
        assertTrue("Reported by another agent, pid 8" in debugInfo(item(Report(other, state = "otherAgent")), null, null, 1000)!!.lines)
        // A refused label is not another agent's, whatever pid it carries.
        val refusedOther = """{"version":3,"writer":"w","pid":8,"turn":2,"ended":false,"asks":[]}"""
        assertEquals(
            listOf("Terminal pid 7, Herdr turn 3, idle", "Report refused: version 3"),
            debugInfo(item(Report(refusedOther, "version 3", "refused")), null, null, 0)!!.lines,
        )
        val refused = debugInfo(item(Report("not json", "invalid character", "refused"), "Stopped"), null, null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "Herdr says: Stopped", "Report refused: invalid character"), refused.lines)
        assertEquals("not json", refused.label)
        val none = debugInfo(item(Report(state = "none")), null, null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "The agent has reported nothing"), none.lines)
        assertNull(none.label)
        assertNull(debugInfo(item(null), null, null, 0))
    }
}
