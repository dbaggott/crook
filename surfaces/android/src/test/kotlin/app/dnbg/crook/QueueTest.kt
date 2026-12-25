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
            listOf("cremini.ts.net" to "48810-1766246000000000", "enoki.ts.net" to "6120-1766246000000000", "enoki.ts.net" to "51234-1766246000000000", "enoki.ts.net" to "48810-1766246000000000"),
            queue.map { it.key.host to it.item.agent.key },
        )
        assertEquals(queue.size, queue.map { it.key }.toSet().size)
        assertEquals(listOf(false, true, true, true), queue.map { it.enabled })
    }

    @Test
    fun `the cards are in the other surfaces' order, whatever order the machines were added in`() {
        val item = cards.items.first()
        fun of(vararg addresses: String?) = cards.copy(items = addresses.map { item.copy(id = "$it", agent = item.agent.copy(address = it, name = "9-1")) })
        val queue = queue(listOf(machine("oak2", of("t12", "t2", null)), machine("birch", of("t3"))), now = 0)
        assertEquals(listOf("birch" to "t3", "oak2" to "null", "oak2" to "t2", "oak2" to "t12"), queue.map { it.key.host to it.item.id })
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
        assertTrue(canSend(turn, filledIn(turn, mapOf("old-flag" to listOf("Drop it")), emptyMap())))
        assertFalse(canSend(turn, emptyList()))
        val prompt = Examples.list("item-list.prompt.json").items.single()
        val (colour, size) = prompt.asks.map { it.key }
        val one = filledIn(prompt, mapOf(size to listOf("Large")), mapOf(size to "Huge"))
        assertEquals(listOf(Answer(size, options = listOf("Large"))), one)
        assertFalse("a prompt takes every answer at once", canSend(prompt, one))
        assertTrue(canSend(prompt, filledIn(prompt, mapOf(size to listOf("Large")), mapOf(colour to "Teal"))))
    }

    @Test
    fun `a question that takes several answers takes options and a text together, and any other one alone`() {
        val prompt = Examples.list("item-list.several-answers.json").items.single()
        val (toppings, layout) = prompt.asks
        val chosen = chooseOption(toppings, chooseOption(toppings, emptyList(), "Basil"), "Cheese")
        assertEquals(listOf("Cheese", "Basil"), chosen)
        assertEquals(listOf("Basil"), chooseOption(toppings, chosen, "Cheese"))
        assertEquals(listOf("Side by side"), chooseOption(layout, listOf("Stacked"), "Side by side"))
        assertEquals(
            listOf(Answer(toppings.key, "Capers", chosen), Answer(layout.key, options = listOf("Stacked"))),
            filledIn(prompt, mapOf(toppings.key to chosen, layout.key to listOf("Stacked")), mapOf(toppings.key to "Capers", layout.key to "Wide")),
        )
        assertFalse(canSend(prompt, filledIn(prompt, mapOf(toppings.key to emptyList(), layout.key to listOf("Stacked")), emptyMap())))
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
        // A snooze of a request neither hides a status card of its agent nor ends at one.
        val turn = cards.item("turn")
        val notBlocked = machine("m", cards).snooze(turn, until = 100).read(cards.copy(items = cards.items - turn + unread.copy(agent = turn.agent)), 60, emptySet())
        assertEquals(listOf(turn.id), notBlocked.snoozes.map { it.id })
        assertTrue(notBlocked.shown(60).any { it.unread && it.agent == turn.agent })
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
    fun `a snooze of a status card ends for good only at a newer event that says its agent moved on`() {
        val turn = cards.item("turn").copy(request = null, digest = null)
        val snoozed = machine("m", cards).snooze(turn, until = 1_000, time = 100)
        fun after(kind: String, at: Long, card: Item? = null, agent: String? = null, agents: List<String> = emptyList()) =
            snoozed.heard(Event(PROTOCOL_VERSION, "m", at, kind, card, agent, agents)).snoozes.size
        val other = turn.copy(id = turn.id + "0")
        assertEquals("another card", 0, after(Event.CARD, 200, other))
        assertEquals("gone", 0, after(Event.GONE, 200, agent = turn.agent.key))
        assertEquals("current without it", 0, after(Event.CURRENT, 200))
        assertEquals("the same card", 1, after(Event.CARD, 200, turn))
        assertEquals("current with it", 1, after(Event.CURRENT, 200, agents = listOf(turn.agent.key)))
        assertEquals("facts", 1, after(Event.FACTS, 200, agent = turn.agent.key))
        assertEquals("an older card", 1, after(Event.CARD, 50, other))
        assertEquals("an older gone", 1, after(Event.GONE, 100, agent = turn.agent.key))
        assertEquals("another agent's", 1, after(Event.GONE, 200, agent = "1-1"))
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

    /** The card of agent [name] on [host], [n] its turn: a next card of the same agent has another [n]. */
    private fun card(host: String, name: String, n: Int = 1): Card {
        val item = cards.item("turn").let { it.copy(id = "$name:1:w$n:turn", agent = it.agent.copy(name = name)) }
        return Card(Key(host, item.id), item, enabled = true, press = null, drafts = emptyList())
    }

    /** Each slot as its agent's name, `-` for an empty one, `~` before a put-away one. */
    private fun List<Slot>.shape() = map {
        when (it) {
            is Slot.Showing -> it.card.item.id.substringBefore(":1:")
            is Slot.Empty -> "-"
            is Slot.Away -> "~" + it.agent.name
        }
    }

    private fun arranged(slots: List<Slot>, shown: List<Card>, away: List<Card> = emptyList(), taken: Set<Key> = emptySet(), heights: Map<Key, Int> = emptyMap()) =
        arrange(slots, shown, away, taken, heights)

    @Test
    fun `a new agent's card goes at the end whatever its machine, and the same name on two machines is two agents`() {
        val a = card("enoki", "a")
        val b = card("enoki", "b")
        val first = arranged(emptyList(), listOf(a, b))
        assertEquals(listOf("a", "b"), first.shape())
        val elsewhere = card("cremini", "a")
        val next = arranged(first, listOf(elsewhere, a, b))
        assertEquals(listOf("a", "b", "a"), next.shape())
        assertEquals(listOf("enoki", "enoki", "cremini"), next.map { it.agent.host })
    }

    @Test
    fun `an agent's next card takes its slot, or its space, and no other agent's fills it`() {
        val (a, b, c) = listOf("a", "b", "c").map { card("enoki", it) }
        val start = arranged(emptyList(), listOf(a, b, c))
        val replaced = arranged(start, listOf(a, card("enoki", "b", 2), c))
        assertEquals(listOf("a", "b", "c"), replaced.shape())
        assertEquals("b:1:w2:turn", replaced[1].card!!.item.id)
        val left = arranged(replaced, listOf(a, c))
        assertEquals(listOf("a", "-", "c"), left.shape())
        val another = card("enoki", "d")
        val arrived = arranged(left, listOf(a, c, another))
        assertEquals(listOf("a", "-", "c", "d"), arrived.shape())
        val back = arranged(arrived, listOf(a, card("enoki", "b", 3), c, another))
        assertEquals(listOf("a", "b", "c", "d"), back.shape())
    }

    @Test
    fun `a card taken off at the touch takes its slot, and comes back at the end, whichever of an event and the press's reply comes first`() {
        val (a, b, c) = listOf("a", "b", "c").map { card("enoki", it) }
        val start = arranged(emptyList(), listOf(a, b, c))
        // Pressed: still listed, but no longer shown.
        val pressed = arranged(start, listOf(a, c), taken = setOf(b.key))
        assertEquals(listOf("a", "c"), pressed.shape())
        // An event then takes it off the list, or the press comes to nothing and it is shown again.
        assertEquals(listOf("a", "c"), arranged(pressed, listOf(a, c)).shape())
        assertEquals(listOf("a", "c", "b"), arranged(pressed, listOf(a, b, c)).shape())
    }

    @Test
    fun `a put-away card keeps its place until its Undo ends, and leaves no slot when it left meanwhile`() {
        val (a, b, c) = listOf("a", "b", "c").map { card("enoki", it) }
        val start = arranged(emptyList(), listOf(a, b, c))
        val away = arranged(start, listOf(a, c), away = listOf(b))
        assertEquals(listOf("a", "~b", "c"), away.shape())
        assertEquals("an Undo puts it back in its place", listOf("a", "b", "c"), arranged(away, listOf(a, b, c)).shape())
        assertEquals("the offer ended, and the act took it", listOf("a", "c"), arranged(away, listOf(a, c), taken = setOf(b.key)).shape())
        assertEquals("its card left while the offer ran", listOf("a", "c"), arranged(away, listOf(a, c), away = emptyList()).shape())
    }

    @Test
    fun `a next card shorter than the slot keeps the slot's height, and an empty one keeps its card's`() {
        val (a, b) = listOf("a", "b").map { card("enoki", it) }
        val start = arranged(emptyList(), listOf(a, b))
        val heights = mapOf(a.key to 300, b.key to 200)
        val next = card("enoki", "a", 2)
        assertEquals(listOf(300, 0), arranged(start, listOf(next, b), heights = heights).map { it.height })
        assertEquals(listOf(0, 200), arranged(start, listOf(a), heights = heights).map { it.height })
        assertEquals("the same card keeps none", listOf(0, 0), arranged(start, listOf(a, b), heights = heights).map { it.height })
    }

    @Test
    fun `no empty slot stays once no card is left`() {
        val (a, b) = listOf("a", "b").map { card("enoki", it) }
        val start = arranged(emptyList(), listOf(a, b))
        assertEquals(listOf("-", "b"), arranged(start, listOf(b)).shape())
        assertEquals(emptyList<String>(), arranged(arranged(start, listOf(b)), emptyList()).shape())
        assertEquals("a put-away card stays", listOf("~b"), arranged(start, emptyList(), away = listOf(b)).shape())
    }

    /** The example's turn card again, as its turn [turn], of the request [request], with the asks [digest] names. */
    private fun repeat(turn: Int, request: String = "48810-1766246000000000:w7", digest: String = "5d1e7c42") =
        cards.item("turn").copy(id = "48810-1766246000000000:w$turn:turn", request = request, digest = digest)

    private fun event(kind: String, at: Long, card: Item? = null, agent: String? = null, agents: List<String> = emptyList()) =
        Event(PROTOCOL_VERSION, "m", at, kind, card, agent, agents)

    @Test
    fun `a snooze of a request holds over its repeats, and a card of another request ends it`() {
        val turn = cards.item("turn")
        val snoozed = machine("m", cards).snooze(turn, until = 1_000, time = 100)
        val repeated = snoozed.heard(event(Event.CARD, 200, repeat(10)))
        assertEquals(listOf(1_000L), repeated.snoozes.map { it.until })
        assertEquals(repeat(10).id, repeated.snoozes.single().card!!.id)
        assertTrue(repeated.snoozes.single().covers(repeat(11)))
        // Its own turn runs: the card goes, and the snooze stays without it.
        for (gone in listOf(event(Event.GONE, 300, agent = turn.agent.key), event(Event.CURRENT, 300))) {
            val working = repeated.heard(gone)
            assertEquals(1, working.snoozes.size)
            assertEquals(null, working.snoozes.single().card)
            assertEquals(emptyList<Pair<Item, Snooze>>(), working.snoozed(0))
        }
        // A status card of its agent neither ends it nor is hidden by it, and the snooze holds no card while it shows.
        val blocked = cards.item("blocked-b8140e27").copy(agent = turn.agent)
        val prompted = repeated.heard(event(Event.CARD, 300, blocked))
        assertEquals(1, prompted.snoozes.size)
        assertEquals(null, prompted.snoozes.single().card)
        assertFalse(repeated.snoozes.single().covers(blocked))
        assertEquals(repeat(13).id, prompted.heard(event(Event.CARD, 400, repeat(13))).snoozes.single().card!!.id)
        // A list says the same, and one without the agent says nothing of it.
        val listed = repeated.snoozes.single().listed(cards.copy(items = listOf(blocked), observedAtMs = 300))
        assertEquals(null, listed.card)
        assertEquals(repeat(10).id, repeated.snoozes.single().listed(cards.copy(items = emptyList(), observedAtMs = 300)).card!!.id)
        assertEquals(0, repeated.heard(event(Event.CARD, 300, repeat(12, request = "48810-1766246000000000:w12"))).snoozes.size)
        assertEquals("an older card of another request", 1, repeated.heard(event(Event.CARD, 150, repeat(12, request = "48810-1766246000000000:w12"))).snoozes.size)
    }

    @Test
    fun `a snooze with no time limit holds only the same asks`() {
        val turn = cards.item("turn")
        val snoozed = machine("m", cards).snooze(turn, until = UNTIL_CHANGED).snoozes.single()
        assertTrue(snoozed.covers(repeat(10)))
        assertFalse(snoozed.covers(repeat(10, digest = "0000beef")))
        // One with a time limit holds its request in other words too.
        assertTrue(machine("m", cards).snooze(turn, until = 1_000).snoozes.single().covers(repeat(10, digest = "0000beef")))
    }

    @Test
    fun `the operator knows of the requests of the cards a read shows, until they act on one`() {
        val turn = cards.item("turn")
        val read = Machine("m").read(cards, 60, emptySet())
        assertTrue(read.knows(turn))
        assertTrue(read.knows(repeat(10)))
        assertFalse(read.knows(repeat(10, request = "48810-1766246000000000:w10")))
        assertFalse("a status card has no request", read.knows(cards.item("blocked-b8140e27")))
        assertFalse(read.snooze(turn, until = 1_000).knows(turn))
        assertFalse(read.unaware(turn.agent.key).knows(turn))
        // A snoozed card is not shown, so a read does not make it known.
        val snoozed = Machine("m").snooze(turn, until = 1_000).read(cards, 60, emptySet())
        assertFalse(snoozed.knows(turn))
        // A press of the request that runs.
        val pressing = Machine("m").start(Press(1, turn, null, Action("reply", "Reply", "effect", "answers")))
        assertTrue(pressing.knows(repeat(10)))
        assertFalse(pressing.end(pressing.presses.values.single(), Outcome.Stale).knows(repeat(10)))
    }

    @Test
    fun `an agent is called by its title, or else its place, its folder or its name, and is said to run in its place or its folder`() {
        val agent = Agent("7-1", "api", "codex", "idle", 7, 1, integration = "herdr", address = "t1", where = "acme / 1", folder = "/src/acme-api")
        assertEquals("api", agentTitle(agent))
        assertEquals("t1", agentTitle(agent.copy(title = "")))
        assertEquals("acme-api", agentTitle(agent.copy(title = "", address = null)))
        assertEquals("7-1", agentTitle(agent.copy(title = "", address = null, folder = null)))
        assertEquals("acme / 1 · mac", placeLine("mac.ts.net", agent))
        assertEquals("/src/acme-api · mac", placeLine("mac.ts.net", agent.copy(where = "")))
        assertEquals("mac", placeLine("mac.ts.net", agent.copy(where = "", folder = null)))
    }

    @Test
    fun `a machine whose core could not read Herdr is partly up, with the cards it has`() {
        val list = Examples.list("item-list.upgraded.json")
        val machine = machine("m", list).copy(link = Link.Reachable)
        assertEquals(Health.PARTLY, machine.health)
        assertEquals(list.items, machine.shown(0))
        assertEquals(Health.UP, machine.copy(list = list.copy(unreadable = emptyList())).health)
    }

    @Test
    fun `a card's merges are ticked until the operator takes a tick off or answers otherwise`() {
        val card = Examples.list("item-list.several-merges.json").items.single()
        val (infra, shop) = card.asks
        val both = filledIn(card, emptyMap(), emptyMap())
        assertEquals(listOf(infra, shop).map { Answer(it.key, action = tickOf(card, it)!!.id) }, both)
        assertEquals("Merge 2", sendLabel(both))
        assertEquals("Merge 2 and send", sendLabel(filledIn(card, mapOf("email" to listOf("Mine")), emptyMap())))
        val one = filledIn(card, emptyMap(), emptyMap(), setOf(infra.key))
        assertEquals(listOf(shop.key), one.map { it.ask })
        assertEquals("Merge 1", sendLabel(one))
        val held = filledIn(card, emptyMap(), mapOf(shop.key to "Not yet"), setOf(infra.key))
        assertEquals(listOf(Answer(shop.key, "Not yet")), held)
        assertEquals("Send", sendLabel(held))
        assertFalse(canSend(card, filledIn(card, emptyMap(), emptyMap(), setOf(infra.key, shop.key))))
        assertTrue("a notification has no Merge that would leave the others", notificationButtons(card, 3_600_000).none { isMerge(it.action) })
    }
}
