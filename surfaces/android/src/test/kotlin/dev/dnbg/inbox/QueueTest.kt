package dev.dnbg.inbox

import org.junit.Assert.assertEquals
import org.junit.Test

class QueueTest {
    private val cards = Examples.list("item-list.json")

    private fun machine(host: String, list: ItemList) = Machine(host, list, readAt = 1, link = Link.Reachable)

    @Test
    fun `two machines' cards are one queue, grouped by agent, with the same terminal on each kept apart`() {
        val groups = queue(listOf(machine("enoki.ts.net", cards), machine("cremini.ts.net", Examples.list("item-list.pressed.json"))))
        assertEquals(
            listOf("enoki.ts.net" to "t8", "enoki.ts.net" to "cremini/t2", "enoki.ts.net" to "t12", "cremini.ts.net" to "t12"),
            groups.map { it.key.host to it.key.id },
        )
        assertEquals(listOf(1, 1, 2, 1), groups.map { it.cards.size })
        assertEquals(groups.size, groups.map { it.key }.toSet().size)
        assertEquals(5, groups.flatMap { it.cards }.map { it.key }.toSet().size)
    }

    @Test
    fun `an agent's actions are on its group once and an item's on its card, Merge first and Dismiss last`() {
        val group = queue(listOf(machine("m", Examples.list("item-list.merge.json")))).first()
        assertEquals(listOf("jump", "snooze-agent"), group.actions.map { it.id })
        assertEquals(listOf("merge", "reply", "open", "snooze", "dismiss"), group.cards.single().actions.map { it.id })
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
        fun place(where: String, title: String) = whereLine(Agent("t1", where, title, "codex", "done"))
        assertEquals("tab 1", place("api / 1", "api"))
        assertEquals("tests", place("api / tests", "api"))
        assertEquals("plugins / 2", place("plugins / 2", "api"))
        assertEquals("", place("", "api"))
    }
}
