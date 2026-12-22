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

    private fun peer(id: String, time: Long, present: Boolean = true, until: Long = 100, address: String = "$id.ts.net") =
        PresenceEntry(present, if (present) until else null, lastInputAtMs = time - 1, observedAtMs = time, machine = id, address = address)

    private val listed = listOf(Machine("cremini.ts.net"), Machine("enoki.ts.net", identity = Identity("enoki", "key")))

    @Test
    fun `a peer's report applies to the machine with its id when newer, and else changes nothing`() {
        val ms = listed.relay("cremini.ts.net", listOf(peer("enoki", 5)))
        assertEquals(Presence(true, 100, 5, input = 4), ms[1].presence)
        assertEquals(ms, ms.relay("cremini.ts.net", listOf(peer("enoki", 3, present = false))))
        assertEquals(Presence(false, 0, 6, input = 5), ms.relay("cremini.ts.net", listOf(peer("enoki", 6, present = false)))[1].presence)
        assertEquals(emptyList<Relayed>(), ms.flatMap { it.relayed })
    }

    @Test
    fun `a report of a peer the phone has no machine for is kept under its id, on the machine whose card carried it, newest wins`() {
        val ms = listed.relay("cremini.ts.net", listOf(peer("shiitake", 5)))
        assertEquals(listOf(Relayed("shiitake", "shiitake.ts.net", Presence(true, 100, 5, input = 4))), ms[0].relayed)
        assertEquals(100L, quietUntil(ms, now = 50, awayAfter = 10))
        assertEquals(ms, ms.relay("enoki.ts.net", listOf(peer("shiitake", 4))))
        val moved = ms.relay("enoki.ts.net", listOf(peer("shiitake", 7, until = 200)))
        assertEquals(emptyList<Relayed>(), moved[0].relayed)
        assertEquals(listOf(Relayed("shiitake", "shiitake.ts.net", Presence(true, 200, 7, input = 6))), moved[1].relayed)
    }

    @Test
    fun `once a machine learns a peer's id, what was kept under it merges into the machine, the newer kept`() {
        val ms = listOf(Machine("cremini.ts.net"), Machine("shiitake.ts.net", presence = Presence(true, 100, 3))).relay("cremini.ts.net", listOf(peer("shiitake", 5, until = 300)))
        val learned = ms.identified("shiitake.ts.net", Identity("shiitake", "key"))
        assertEquals(Identity("shiitake", "key"), learned[1].identity)
        assertEquals(Presence(true, 300, 5, input = 4), learned[1].presence)
        assertEquals(emptyList<Relayed>(), learned.flatMap { it.relayed })

        val older = listOf(Machine("cremini.ts.net"), Machine("shiitake.ts.net", presence = Presence(true, 100, 9))).relay("cremini.ts.net", listOf(peer("shiitake", 5)))
            .identified("shiitake.ts.net", Identity("shiitake", "key"))
        assertEquals(Presence(true, 100, 9), older[1].presence)
        assertEquals(emptyList<Relayed>(), older.flatMap { it.relayed })
    }

    @Test
    fun `a card with no report of a peer changes nothing, and an old present report quiets only until its lease`() {
        val ms = listed.relay("cremini.ts.net", listOf(peer("enoki", 5, until = 100), peer("shiitake", 5, until = 80)))
        assertEquals(ms, ms.relay("cremini.ts.net", emptyList()))
        assertEquals(ms, ms.relay("cremini.ts.net", listOf(PresenceEntry(false, null, 1, null, 9))))
        assertEquals(100L, quietUntil(ms, now = 90, awayAfter = 10))
        assertNull(quietUntil(ms, now = 100, awayAfter = 10))
    }
}
