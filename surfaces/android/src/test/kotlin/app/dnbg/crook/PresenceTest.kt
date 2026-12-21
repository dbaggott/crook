package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PresenceTest {
    private fun present(until: Long) = Presence(true, until, time = 1)

    private fun away(input: Long, locked: Boolean = false) = Presence(false, 0, time = 1, input = input, locked = locked)

    private fun machine(host: String, presence: Presence?) = Machine(host, presence = presence)

    @Test
    fun `any one machine that says someone is at it quiets the phone, until the latest end`() {
        val machines = listOf(machine("a", present(until = 80)), machine("b", away(input = 0)), machine("c", present(until = 90)), machine("d", null))
        assertEquals(90L, quietUntil(machines, now = 50, awayAfter = 10))
    }

    @Test
    fun `a presence that has run out quiets nothing`() {
        assertNull(quietUntil(listOf(machine("a", present(until = 50))), now = 50, awayAfter = 10))
    }

    @Test
    fun `an away keeps the phone quiet until the threshold has passed since the last input, and a locked one ends it at once`() {
        assertEquals(60L, quietUntil(listOf(machine("a", away(input = 30))), now = 50, awayAfter = 30))
        assertNull(quietUntil(listOf(machine("a", away(input = 20))), now = 50, awayAfter = 30))
        assertNull(quietUntil(listOf(machine("a", away(input = 30, locked = true))), now = 50, awayAfter = 30))
        assertEquals(80L, quietUntil(listOf(machine("a", away(input = 30)), machine("b", away(input = 50))), now = 50, awayAfter = 30))
    }

    @Test
    fun `a machine keeps its newest presence, whatever order the events come in`() {
        fun event(time: Long, present: Boolean, locked: Boolean? = null) =
            Event(PROTOCOL_VERSION, "a", time, Event.PRESENCE, present = present, presentUntilMs = if (present) 100 else null, lastInputAtMs = time - 1, locked = locked)
        val m = Machine("a").heard(event(5, true)).heard(event(3, false))
        assertEquals(Presence(true, 100, 5, input = 4), m.presence)
        assertEquals(Presence(false, 0, 6, input = 5, locked = true), m.heard(event(6, false, locked = true)).presence)
        assertEquals(m.presence, m.heard(Event(PROTOCOL_VERSION, "a", 9, Event.GONE, agent = "t1")).presence)
    }

    @Test
    fun `a card's report of its own machine applies by the same rule, and a peer's report or none changes nothing`() {
        fun card(vararg entries: PresenceEntry) = Event(PROTOCOL_VERSION, "a", 9, Event.CARD, presence = entries.toList())
        fun entry(time: Long, present: Boolean, machine: String? = null) =
            PresenceEntry(present, if (present) 100 else null, lastInputAtMs = time - 1, observedAtMs = time, machine = machine)
        val m = Machine("a").heard(card(entry(5, true)))
        assertEquals(Presence(true, 100, 5, input = 4), m.presence)
        assertEquals(Presence(false, 0, 6, input = 5), m.heard(card(entry(6, false))).presence)
        assertEquals(m.presence, m.heard(card(entry(3, false))).presence)
        assertEquals(m.presence, m.heard(card()).presence)
        assertEquals(m.presence, m.heard(card(entry(7, false, machine = "peer"))).presence)
    }
}
