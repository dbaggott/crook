package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PresenceTest {
    private fun presence(present: Boolean = true, until: Long = 100, heard: Long = 10) = Presence(present, until, time = 1, heard = heard)

    private fun machine(host: String, presence: Presence?) = Machine(host, presence = presence)

    @Test
    fun `any one machine that says someone is at it quiets the phone, until the latest end`() {
        val machines = listOf(machine("a", presence(until = 80)), machine("b", presence(present = false)), machine("c", presence(until = 90)), machine("d", null))
        assertEquals(90L, quietUntil(machines, now = 50, opened = 0))
    }

    @Test
    fun `a presence that has run out, or was heard before the app was opened, quiets nothing`() {
        assertNull(quietUntil(listOf(machine("a", presence(until = 50))), now = 50, opened = 0))
        assertNull(quietUntil(listOf(machine("a", presence(heard = 10))), now = 50, opened = 10))
        assertEquals(100L, quietUntil(listOf(machine("a", presence(heard = 11))), now = 50, opened = 10))
    }

    @Test
    fun `a machine keeps its newest presence, whatever order the events come in`() {
        fun event(time: Long, present: Boolean) = Event(PROTOCOL_VERSION, "a", time, Event.PRESENCE, present = present, until = if (present) 100 else null)
        val m = Machine("a").heard(event(5, true), at = 20).heard(event(3, false), at = 21)
        assertEquals(Presence(true, 100, 5, 20), m.presence)
        assertEquals(Presence(false, 0, 6, 22), m.heard(event(6, false), at = 22).presence)
        assertEquals(m.presence, m.heard(Event(PROTOCOL_VERSION, "a", 9, Event.GONE, agent = "t1"), at = 23).presence)
    }
}
