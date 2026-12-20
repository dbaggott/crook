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
    fun `a card's info reads its label's time, pid and turn, and shows the label laid out and the card without what was read`() {
        val written = 1797768000000 // 2026-12-20 12:00:00 UTC
        val label = """{"version":4,"writer":"dnbg","time":$written,"pid":7,"turn":9,"ended":true,"asks":[]}"""
        val info = debugInfo(item(Debug(7, 12, label = label)), written + 30_000, written + 5 * 60_000, ZoneOffset.UTC)!!
        assertEquals(
            listOf(
                "Label written 2026-12-20 12:00:00, 5m ago",
                "Listed 2026-12-20 12:00:30, 4m ago",
                "Terminal pid 7, Herdr turn 12, idle",
                "Label version 4 by dnbg, turn 9, ended",
            ),
            info.lines,
        )
        assertTrue(info.label!!.startsWith("{\n  \"version\": 4,"))
        assertEquals(item(null), wire.decodeFromString(Item.serializer(), info.card))
    }

    @Test
    fun `a card's info says when the label is another agent's, refused, or missing, and is null from a crook that sends none`() {
        val other = """{"version":4,"writer":"w","time":1,"pid":8,"turn":2,"ended":false,"asks":[]}"""
        assertTrue("Label version 4 by w, turn 2, started, written for pid 8: another agent's" in debugInfo(item(Debug(7, 3, label = other)), null, 1000)!!.lines)
        val refused = debugInfo(item(Debug(7, 3, "Stopped", "not json", "invalid character")), null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "Herdr says: Stopped", "Label refused: invalid character"), refused.lines)
        assertEquals("not json", refused.label)
        val none = debugInfo(item(Debug(7, 3)), null, 0)!!
        assertEquals(listOf("Terminal pid 7, Herdr turn 3, idle", "No crook label"), none.lines)
        assertNull(none.label)
        assertNull(debugInfo(item(null), null, 0))
    }
}
