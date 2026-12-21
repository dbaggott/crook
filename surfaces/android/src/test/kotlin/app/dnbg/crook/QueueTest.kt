package app.dnbg.crook

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class QueueTest {
    private val cards = Examples.list("item-list.json")

    private fun machine(host: String, list: ItemList) = Machine(host, list, readAt = 1, link = Link.Reachable)

    @Test
    fun `two machines' cards are one queue, one for each agent, with the same terminal on each kept apart`() {
        val queue = queue(listOf(machine("enoki.ts.net", cards), machine("cremini.ts.net", Examples.list("item-list.pressed.json"))), now = 0)
        assertEquals(
            listOf("enoki.ts.net" to "t8", "enoki.ts.net" to "cremini/t2", "enoki.ts.net" to "t12", "cremini.ts.net" to "t12"),
            queue.map { it.key.host to it.item.agent.address },
        )
        assertEquals(queue.size, queue.map { it.key }.toSet().size)
        assertEquals(listOf(true, true, true, false), queue.map { it.enabled })
    }

    @Test
    fun `a card's category is the most urgent of its asks' kinds`() {
        fun of(vararg kinds: String) = categoryOf(cards.items.first().copy(asks = kinds.map { Ask(it, it, "", actions = emptyList()) }))
        assertEquals(Category.WAITING, of("blocked"))
        assertEquals(Category.WAITING, of("error"))
        assertEquals(Category.WAITING, of("question"))
        assertEquals(Category.WAITING, of("check"))
        assertEquals(Category.UNKNOWN, of("stopped"))
        assertEquals(Category.DONE, of("merge"))
        assertEquals(Category.DONE, of("done"))
        assertEquals(Category.LIMITED, of("limited"))
        assertEquals(Category.LIMITED, of("limited", "done"))
        assertEquals(Category.UNKNOWN, of("limited", "stopped"))
        assertEquals(Category.DONE, of("merge", "merge"))
        assertEquals(Category.WAITING, of("merge", "question"))
        assertEquals(Category.UNKNOWN, of("merge", "stopped"))
    }

    @Test
    fun `an ask's buttons have Merge first`() {
        assertEquals(listOf("merge", "open"), orderActions(cards.ask("90aecfa2").actions).map { it.id })
        val unnamed = Examples.list("item-list.merge.json").ask("5d0c71fe").actions
        assertEquals(listOf("Merge", "Open"), orderActions(unnamed).map { it.label })
        assertEquals(Weight.PRIMARY, actionWeight(orderActions(unnamed).first()))
    }

    @Test
    fun `what is filled in is an answer for each ask that has one, a choice before a text`() {
        val turn = cards.item("turn")
        assertEquals(listOf(Answer("old-flag", "Drop it")), filledIn(turn, emptyMap(), mapOf("90aecfa2" to " ", "old-flag" to "Drop it")))
        assertTrue(canSend(turn, filledIn(turn, emptyMap(), mapOf("old-flag" to "Drop it"))))
        assertFalse(canSend(turn, emptyList()))
        val prompt = Examples.list("item-list.prompt.json").items.single()
        val (colour, size) = prompt.asks.map { it.key }
        val one = filledIn(prompt, mapOf(size to "Large"), mapOf(size to "Huge"))
        assertEquals(listOf(Answer(size, option = "Large")), one)
        assertFalse("a prompt takes every answer at once", canSend(prompt, one))
        assertTrue(canSend(prompt, filledIn(prompt, mapOf(size to "Large"), mapOf(colour to "Teal"))))
    }

    @Test
    fun `a snoozed card is away until its time is up, or until its agent has another card`() {
        val blocked = cards.item("blocked-b8140e27")
        val snoozed = machine("m", cards).snooze(blocked, until = 100)
        assertEquals(listOf("stopped-c1982a96", "turn"), snoozed.shown(50).map { it.id.substringAfterLast(":") })
        assertEquals(3, snoozed.shown(100).size)

        // A list without the agent, as when its terminal could not be read, ends no snooze.
        val without = snoozed.read(cards.copy(items = cards.items - blocked), 60, emptySet())
        assertEquals(1, without.snoozes.size)
        assertEquals(2, without.read(cards, 70, emptySet()).shown(70).size)

        val moved = snoozed.read(cards.copy(items = cards.items.map { if (it == blocked) it.copy(id = it.id + "0") else it }), 60, emptySet())
        assertEquals(emptyList<Snooze>(), moved.snoozes)
        assertEquals(3, moved.shown(60).size)
    }

    @Test
    fun `a blocked card's snooze hides its agent's card whose screen could not be read, and outlasts it`() {
        val blocked = cards.item("blocked-b8140e27")
        val unread = Examples.list("item-list.unread.json").items.single()
        val snoozed = machine("m", cards).snooze(blocked, until = 100)
        val after = snoozed.read(cards.copy(items = cards.items.map { if (it == blocked) unread.copy(id = it.id.replace("22", "23")) else it }), 60, emptySet())
        assertEquals(1, after.snoozes.size)
        assertEquals(2, after.shown(60).size)
        val turn = cards.item("turn")
        val notBlocked = machine("m", cards).snooze(turn, until = 100).read(cards.copy(items = cards.items - turn + unread.copy(agent = turn.agent)), 60, emptySet())
        assertEquals(emptyList<Snooze>(), notBlocked.snoozes)
    }

    @Test
    fun `a snooze is one snoozed card, its own while listed, and otherwise one it covers`() {
        val blocked = cards.item("blocked-b8140e27")
        val unread = Examples.list("item-list.unread.json").items.single().copy(id = blocked.id.replace("22", "23"), agent = blocked.agent)
        val snoozed = machine("m", cards.copy(items = cards.items + unread)).snooze(blocked, until = 100)
        assertEquals(listOf(blocked.id), snoozed.snoozed(50).map { it.first.id })
        val gone = snoozed.copy(list = cards.copy(items = cards.items - blocked + unread))
        assertEquals(listOf(unread.id), gone.snoozed(50).map { it.first.id })
        assertEquals(emptyList<Item>(), snoozed.snoozed(100).map { it.first })
    }

    @Test
    fun `a subject is worded as on the desktop`() {
        fun subject(closes: String?) = Subject("https://github.com/acme/api/pull/570", facts = listOfNotNull(closes?.let { Fact("closes", it) }))
        assertEquals("acme/api #570", subjectLine(subject(null)))
        assertEquals("acme/api #570", subjectLine(subject("none")))
        assertEquals(
            "acme/api #570 · closes #561, acme/web #7",
            subjectLine(subject("https://github.com/acme/api/issues/561, https://github.com/acme/web/issues/7")),
        )
        assertEquals("https://example.com/x", subjectRef("https://example.com/x"))
    }

    @Test
    fun `a place drops the space that repeats the agent's title`() {
        fun place(where: String, title: String) = whereLine(title, where)
        assertEquals("tab 1", place("api / 1", "api"))
        assertEquals("tests", place("api / tests", "api"))
        assertEquals("plugins / 2", place("plugins / 2", "api"))
        assertEquals("", place("", "api"))
    }

    @Test
    fun `a snooze ends for good only at a newer event that says its agent moved on`() {
        val turn = cards.item("turn")
        val snoozed = machine("m", cards).snooze(turn, until = 1_000, time = 100)
        fun after(kind: String, at: Long, card: Item? = null, agent: String? = null, agents: List<String> = emptyList()) =
            snoozed.heard(Event(PROTOCOL_VERSION, "m", at, kind, card, agent, agents)).snoozes.size
        val other = turn.copy(id = turn.id + "0")
        assertEquals("another card", 0, after(Event.CARD, 200, other))
        assertEquals("gone", 0, after(Event.GONE, 200, agent = turn.agent.address))
        assertEquals("current without it", 0, after(Event.CURRENT, 200))
        assertEquals("the same card", 1, after(Event.CARD, 200, turn))
        assertEquals("current with it", 1, after(Event.CURRENT, 200, agents = listOf(turn.agent.address)))
        assertEquals("facts", 1, after(Event.FACTS, 200, agent = turn.agent.address))
        assertEquals("an older card", 1, after(Event.CARD, 50, other))
        assertEquals("an older gone", 1, after(Event.GONE, 100, agent = turn.agent.address))
        assertEquals("another agent's", 1, after(Event.GONE, 200, agent = "elsewhere"))
        assertEquals(turn, snoozed.snoozes.single().card)
    }

    @Test
    fun `a snooze until the morning ends at the next nine o'clock`() {
        val zone = java.time.ZoneId.of("America/New_York")
        fun at(day: Int, hour: Int) = java.time.ZonedDateTime.of(2026, 12, day, hour, 0, 0, 0, zone).toInstant().toEpochMilli()
        fun morning(now: Long) = snoozeChoices(now, zone).last().let { (label, millis) -> label to now + millis }
        assertEquals("Tomorrow morning" to at(20, 9), morning(at(19, 15)))
        assertEquals("This morning" to at(19, 9), morning(at(19, 2)))
        assertEquals("Tomorrow morning" to at(20, 9), morning(at(19, 9)))
    }

    @Test
    fun `a picked time is its next one, today or else tomorrow`() {
        val zone = java.time.ZoneId.of("America/New_York")
        fun at(day: Int, hour: Int, minute: Int = 0) = java.time.ZonedDateTime.of(2026, 12, day, hour, minute, 0, 0, zone).toInstant().toEpochMilli()
        assertEquals(at(19, 17, 30) - at(19, 15), untilNext(at(19, 15), 17, 30, zone))
        assertEquals(at(20, 14) - at(19, 15), untilNext(at(19, 15), 14, 0, zone))
    }
}
