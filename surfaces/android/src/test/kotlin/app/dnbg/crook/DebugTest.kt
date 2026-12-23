package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.time.ZoneOffset

class DebugTest {
    private val agent = Agent("7-1", "", "claude-code", "idle", 7, 3, integration = "herdr", address = "t1")

    private fun item(report: Report?, message: String? = null) =
        Item("7-1:w9:turn", agent.copy(message = message), emptyList(), emptyList(), "report", report = report)

    @Test
    fun `a card's info reads when the agent reported, the crook that listed it, its pid and turn, and shows the report laid out and the card without the report`() {
        val written = 1797768000000 // 2026-12-20 12:00:00 UTC
        val report = """{"version":8,"writer":"crook","time":$written,"turn":9,"ended":true,"asks":[]}"""
        val info = debugInfo(item(Report(report, state = "ended")), written + 30_000, "3.0.0", written + 5 * 60_000, ZoneOffset.UTC)!!
        assertEquals(
            listOf(
                "Agent reported 2026-12-20 12:00:00, 5m ago",
                "Cards fetched 2026-12-20 12:00:30, 4m ago",
                "crook 3.0.0",
                "Terminal pid 7, Herdr turn 3, idle",
            ),
            info.lines,
        )
        assertTrue(info.report!!.startsWith("{\n  \"version\": 8,"))
        assertEquals(item(null), wire.decodeFromString(Item.serializer(), info.card))
    }

    @Test
    fun `a card's info says when the report is refused or missing, and is null from a crook that sends none`() {
        val refused = debugInfo(item(Report("not json", "invalid character", "refused"), "Stopped"), null, null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "Herdr says: Stopped", "Report refused: invalid character"), refused.lines)
        assertEquals("not json", refused.report)
        val none = debugInfo(item(Report(state = "none")), null, null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "The agent has reported nothing"), none.lines)
        assertNull(none.report)
        assertNull(debugInfo(item(null), null, null, 0))
    }

    @Test
    fun `a card's info names no Herdr where Herdr says nothing of the agent`() {
        val none = item(Report(state = "none")).copy(agent = agent.copy(address = null, integration = null, message = "Overloaded"))
        assertEquals(listOf("Process 7, turn 3, idle", "Its status says: Overloaded", "The agent has reported nothing"), debugInfo(none, null, null, 0)!!.lines)
    }
}
