package app.dnbg.crook

import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlin.time.Duration.Companion.milliseconds
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import mockwebserver3.Dispatcher
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.RecordedRequest
import mockwebserver3.SocketEffect
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class InboxTest {
    /** A server whose list and press answer a test sets as it goes. */
    private class FakeMachine : Dispatcher() {
        @Volatile var list: ItemList? = Examples.list("item-list.json")
        @Volatile var press: MockResponse = MockResponse.Builder().body(Examples.text("act-result.json")).build()
        val presses = CopyOnWriteArrayList<String>()
        val reads = CopyOnWriteArrayList<String>()
        val web = MockWebServer().also { it.dispatcher = this }.also { it.start() }

        override fun dispatch(request: RecordedRequest): MockResponse {
            if (request.method == "POST") {
                presses += request.body!!.utf8()
                return press
            }
            reads += request.url.encodedQuery.orEmpty()
            val list = list ?: return MockResponse.Builder().code(503).body("""{"protocolVersion":7,"result":"error","message":"could not read its records"}""").build()
            return MockResponse.Builder().body(wire.encodeToString(ItemList.serializer(), list)).build()
        }
    }

    @get:Rule
    val folder = TemporaryFolder()

    private val servers = mutableMapOf<String, FakeMachine>()
    private var clock = 1_000L

    private fun server(host: String) = servers.getOrPut(host) { FakeMachine() }

    private fun inbox(scope: CoroutineScope) =
        Inbox(Store(folder.root.resolve("inbox.json")), scope, now = { clock }) { host ->
            HttpServer(server(host).web.url("/"))
        }

    @After
    fun close() = servers.values.forEach { it.web.close() }

    /** Runs [body] with an inbox that follows [hosts], as while the app is in front. */
    private fun following(vararg hosts: String, body: suspend CoroutineScope.(Inbox) -> Unit) = runBlocking {
        val running = Job(coroutineContext[Job])
        val scope = CoroutineScope(coroutineContext + running)
        val inbox = inbox(scope)
        hosts.forEach(inbox::add)
        scope.launch { inbox.follow() }
        body(inbox)
        running.cancelAndJoin()
    }

    private suspend fun Inbox.until(what: (List<Machine>) -> Boolean): List<Machine> =
        withTimeout(5.seconds) { machines.first(what) }

    private suspend fun Inbox.read() = until { all -> all.all { it.link == Link.Reachable } }

    private fun List<Machine>.cardOrNull(key: String, host: String = "enoki") =
        queue(this, clock).find { it.key.host == host && it.item.id.endsWith(":$key") }

    private fun List<Machine>.card(key: String, host: String = "enoki") = cardOrNull(key, host)!!

    private val answers = listOf(Answer("old-flag", "Drop it"))

    @Test
    fun `two machines' cards are one queue`() = following("enoki", "cremini") { inbox ->
        val cards = queue(inbox.read(), clock)
        assertEquals(listOf("enoki", "enoki", "enoki", "cremini", "cremini", "cremini"), cards.map { it.key.host })
        assertTrue(cards.all { it.enabled })
    }

    @Test
    fun `the first list after the app comes to the front, and one pulled to refresh, have their facts read again`() = following("enoki") { inbox ->
        inbox.read()
        assertTrue(inbox.readNow("enoki"))
        inbox.refresh()
        withTimeout(5.seconds) { while (server("enoki").reads.size < 3) delay(10) }
        assertEquals(listOf("fresh", "", "fresh"), server("enoki").reads)
    }

    @Test
    fun `a reaction reaches its machine also when the card was pressed at once after it, and shows again if its asks return`() = following("enoki") { inbox ->
        val card = inbox.read().card("turn").item
        val (_, context) = server("enoki").list!!.reactions
        inbox.react("enoki", card, context)
        assertEquals(setOf("context"), inbox.machines.value.single().reactions(card))
        inbox.press("enoki", card, null, card.actions.first { it.id == "reply" }, Input(answers = answers))
        server("enoki").list = server("enoki").list!!.let { it.copy(items = it.items - card) }
        inbox.until { it.single().run { items.none { i -> i.id == card.id } && reacting.isEmpty() } }
        assertEquals(setOf("context"), inbox.machines.value.single().reactions(card.copy(id = card.id + "-again")))
        assertTrue(inbox.machines.value.single().reactions(card.copy(id = "other", request = null)).isEmpty())
        withTimeout(5.seconds) { while (server("enoki").presses.size < 2) delay(10) }
        val sent = server("enoki").presses.first { "reaction" in it }
        assertEquals(reactRequest(card, "context", on = true), wire.decodeFromString(ReactRequest.serializer(), sent))
        assertTrue(inbox.machines.value.single().said.none { it.unkept })
    }

    @Test
    fun `reactions on their way show over what was kept, and one that fails leaves that`() {
        val item = Examples.list("item-list.json").items.first()
        val (context, format) = listOf(Reaction("context", "c"), Reaction("format", "f"))
        val on = Reacting(1, item, context, on = true)
        val off = Reacting(2, item, context, on = false)
        val other = Reacting(3, item, format, on = true)
        val sent = Machine("enoki", Examples.list("item-list.json"), readAt = 1).react(on).react(off).react(other)
        assertEquals(setOf("format"), sent.reactions(item))
        val lost = sent.reacted(on, Outcome.Lost("no route")).reacted(off, Outcome.Lost("no route"))
        assertEquals(setOf("format"), lost.reactions(item))
        assertTrue(lost.said.last().text.contains("may not have been taken back"))
        assertEquals(mapOf(item.agent.key to Reacted(item.reactKey, setOf("format"))), lost.reacted(other, Outcome.Done(null)).reacted)
    }

    @Test
    fun `a card that is away from the list for once has its reactions still when it is back`() {
        val list = Examples.list("item-list.json")
        val turn = list.items.first { it.request != null }
        val prompt = turn.copy(id = "1-2:3:blocked-ab", request = null, agent = turn.agent.copy(name = "1-2"))
        val before = Machine("enoki").read(list.copy(items = listOf(turn, prompt)), at = 1, ended = emptySet())
        val machine = listOf(turn, prompt).fold(before) { m, item ->
            val made = Reacting(1, item, Reaction("context", "c"), on = true)
            m.react(made).reacted(made, Outcome.Done(null))
        }
        val unread = prompt.copy(id = "1-2:3:unread", unread = true)
        val away = machine.read(list.copy(items = listOf(unread)), at = 2, ended = emptySet())
        assertTrue(away.reactions(unread).isEmpty())
        val repeated = turn.copy(id = turn.id + "-again")
        val back = away.read(list.copy(items = listOf(repeated, prompt)), at = 3, ended = emptySet())
        for (item in back.items) assertEquals(item.id, setOf("context"), back.reactions(item))
        assertTrue(back.reactions(turn.copy(request = turn.request + "0")).isEmpty())
    }

    @Test
    fun `a reaction the machine does not take is off again`() = following("enoki") { inbox ->
        val card = inbox.read().card("turn").item
        server("enoki").press = MockResponse.Builder().code(500).body("""{"protocolVersion":7,"result":"error","message":"the disk is full"}""").build()
        inbox.react("enoki", card, Reaction("context", "Needed more context"))
        val machine = inbox.until { it.single().said.isNotEmpty() }.single()
        assertTrue(machine.reactions(card).isEmpty())
        assertTrue("the disk is full" in machine.said.single().text)
        assertEquals(listOf(card.id), queue(listOf(machine), clock).filter { it.enabled }.map { it.item.id }.filter { it == card.id })
    }

    @Test
    fun `the open app reads nothing while nothing happens`() = following("enoki") { inbox ->
        inbox.read()
        delay(3_000)
        assertEquals(1, server("enoki").reads.size)
    }

    @Test
    fun `a read that failed is tried again with growing pauses until one works, and only in front`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = Inbox(Store(folder.root.resolve("inbox.json")), CoroutineScope(coroutineContext + running), now = { clock }, firstRetry = 100.milliseconds) { HttpServer(server(it).web.url("/")) }
        inbox.add("enoki")
        server("enoki").list = null
        val front = launch { inbox.follow() }
        withTimeout(10.seconds) { while (server("enoki").reads.size < 3) delay(10) }
        // After 100 and 200 milliseconds, the next pause is 400.
        delay(250)
        assertEquals(3, server("enoki").reads.size)
        server("enoki").list = Examples.list("item-list.json")
        inbox.read()
        val reads = server("enoki").reads.size
        delay(3_000)
        assertEquals(reads, server("enoki").reads.size)
        front.cancelAndJoin()
        server("enoki").list = null
        delay(3_000)
        assertEquals(reads, server("enoki").reads.size)
        running.cancelAndJoin()
    }

    @Test
    fun `the reads after a press end`() = following("enoki") { inbox ->
        val turn = inbox.read().card("turn").item.id
        // The server still names the card as pressed.
        server("enoki").list = Examples.list("item-list.json").copy(pressed = listOf(turn))
        inbox.pressOn("turn", "dismiss")
        delay(9_000)
        val reads = server("enoki").reads.size
        assertTrue("read again after the press: $reads", reads > 2)
        delay(3_000)
        assertEquals(reads, server("enoki").reads.size)
    }

    @Test
    fun `a machine that fails keeps its last cards, off, and the other's stay on`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        server("cremini").list = null
        inbox.refresh()
        val failed = inbox.until { all -> all.any { it.link is Link.Failed } }
        val cremini = failed.first { it.host == "cremini" }
        assertEquals(Link.Failed("could not read its records", Fault.CARDS), cremini.link)
        assertEquals(1_000L, cremini.readAt)
        assertFalse(failed.card("turn", "cremini").enabled)
        assertTrue(failed.card("turn", "enoki").enabled)

        server("cremini").web.close()
        clock = 2_000L
        inbox.refresh()
        val gone = inbox.until { all -> all.first { it.host == "enoki" }.readAt == 2_000L && all.first { it.host == "cremini" }.link != cremini.link }
        assertEquals(1_000L, gone.first { it.host == "cremini" }.readAt)
        // Nothing listens at the port any more: the machine refuses the connection.
        assertEquals(Fault.UNPUBLISHED, (gone.first { it.host == "cremini" }.link as Link.Failed).fault)
        assertTrue(gone.card("turn", "enoki").enabled)
    }

    @Test
    fun `one failed read is not shown while the next one is on its way`() = following("enoki") { inbox ->
        inbox.read()
        val links = CopyOnWriteArrayList<Link>()
        val watching = launch { inbox.machines.collect { all -> links += all.single().link } }
        server("enoki").list = null
        inbox.refresh()
        withTimeout(5.seconds) { while (server("enoki").reads.size < 2) delay(10) }
        assertTrue(inbox.machines.value.single().reading)
        server("enoki").list = Examples.list("item-list.json")
        val read = inbox.until { all -> !all.single().reading }
        assertEquals(Link.Reachable, read.single().link)
        watching.cancel()
        assertTrue("links seen: $links", links.none { it is Link.Failed })
    }

    @Test
    fun `a pull to refresh is reading at once, and returns once its read has ended`() = following("enoki") { inbox ->
        inbox.until { all -> all.single().link == Link.Reachable && !all.single().reading }
        val before = server("enoki").reads.size
        inbox.refresh()
        assertTrue(inbox.machines.value.single().reading)
        withTimeout(5.seconds) { inbox.refreshed() }
        assertFalse(inbox.machines.value.single().reading)
        assertTrue(server("enoki").reads.size > before)
    }

    @Test
    fun `a read for an event goes through the retry that hides one failure`() = following("enoki") { inbox ->
        inbox.read()
        server("enoki").list = null
        launch {
            withTimeout(5.seconds) { while (server("enoki").reads.size < 2) delay(10) }
            server("enoki").list = Examples.list("item-list.json")
        }
        assertTrue(withTimeout(5.seconds) { inbox.readNow("enoki") })
    }

    @Test
    fun `a failure that is tried again turns the machine's buttons off`() = following("enoki") { inbox ->
        inbox.read()
        server("enoki").list = null
        inbox.refresh()
        val retrying = inbox.until { all -> all.single().link == Link.Waiting }
        assertTrue(retrying.single().reading)
        assertFalse(retrying.card("turn").enabled)
        server("enoki").list = Examples.list("item-list.json")
        inbox.read()
    }

    @Test
    fun `a slow machine does not hold up another`() = following("enoki", "slow") { inbox ->
        server("slow").web.dispatcher = object : Dispatcher() {
            override fun dispatch(request: RecordedRequest) = MockResponse.Builder().headersDelay(30, TimeUnit.SECONDS).build()
        }
        val all = inbox.until { all -> all.first { it.host == "enoki" }.link == Link.Reachable }
        assertEquals(Link.Waiting, all.first { it.host == "slow" }.link)
    }

    @Test
    fun `the last cards survive a restart, off until the machine answers`() {
        following("enoki") { inbox ->
            inbox.read()
            withTimeout(5.seconds) {
                while (Store(folder.root.resolve("inbox.json")).load().machines.singleOrNull()?.list == null) delay(10)
            }
        }
        runBlocking {
            val running = Job(coroutineContext[Job])
            val restarted = inbox(CoroutineScope(coroutineContext + running)).machines.value
            assertEquals(1_000L, restarted.single().readAt)
            assertEquals(Examples.list("item-list.json"), restarted.single().list)
            assertFalse(restarted.card("turn").enabled)
            running.cancelAndJoin()
        }
    }

    @Test
    fun `a save that fails stops nothing, and a later one succeeds`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val scope = CoroutineScope(coroutineContext + running)
        val missing = folder.root.resolve("missing")
        val store = Store(missing.resolve("inbox.json"))
        val inbox = Inbox(store, scope, now = { ++clock }) { HttpServer(server(it).web.url("/")) }
        inbox.add("enoki")
        scope.launch { inbox.follow() }
        val first = inbox.read().single().readAt!!
        withTimeout(5.seconds) {
            while (inbox.machines.value.single().readAt!! <= first + 2) {
                inbox.refresh()
                delay(10)
            }
        }
        missing.mkdir()
        withTimeout(5.seconds) {
            while (store.load().machines.isEmpty()) {
                inbox.refresh()
                delay(10)
            }
        }
        running.cancelAndJoin()
    }

    @Test
    fun `cards are off once the app leaves the front`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = inbox(CoroutineScope(coroutineContext + running))
        inbox.add("enoki")
        val front = launch { inbox.follow() }
        inbox.read()
        front.cancelAndJoin()
        assertFalse(inbox.machines.value.card("turn").enabled)
        running.cancelAndJoin()
    }

    private fun Inbox.pressOn(key: String, action: String, input: Input = Input(), host: String = "enoki") {
        val item = machines.value.card(key, host).item
        press(host, item, null, item.action(action), input)
    }

    private fun Inbox.reply() = pressOn("turn", "reply", Input(answers = answers))

    @Test
    fun `a press shows that it runs and then its result`() = following("enoki") { inbox ->
        inbox.read()
        for ((answer, outcome) in mapOf(
            "act-result.json" to Outcome.Done(null),
            "act-result.stale.json" to Outcome.Stale,
            "act-result.error.json" to Outcome.Failed("Reply needs an answer"),
        )) {
            server("enoki").press = MockResponse.Builder().body(Examples.text(answer)).build()
            inbox.reply()
            val running = inbox.machines.value.single().presses.values.single()
            assertEquals(null, running.outcome)
            assertNull("off the list from the touch", inbox.machines.value.cardOrNull("turn"))
            inbox.until { it.cardOrNull("turn")?.press?.outcome == outcome }
            inbox.until { it.card("turn").enabled }
        }
    }

    /** The server still gives the old list, with the card in `pressed`, until the press is reflected. */
    private fun staysOffUntilReflected(answer: MockResponse, ended: (Outcome?) -> Boolean, shown: Boolean) = following("enoki") { inbox ->
        val before = inbox.read()
        val old = server("enoki").list!!
        val item = before.card("turn").item
        server("enoki").press = answer
        server("enoki").list = old.copy(pressed = listOf(item.id))
        inbox.reply()
        inbox.until { ended(it.single().presses[item.id]?.outcome) }

        // Lists requested after the press ended still name it.
        repeat(3) {
            val read = ++clock
            val after = inbox.until { it.single().readAt == read }
            assertEquals(shown, after.cardOrNull("turn") != null)
            assertFalse(after.cardOrNull("turn")?.enabled ?: false)
            assertTrue(after.card("stopped-c1982a96").enabled)
        }

        server("enoki").list = old
        assertTrue(ended(inbox.until { it.cardOrNull("turn")?.enabled == true }.card("turn").press?.outcome))
        assertEquals(1, server("enoki").presses.size)
    }

    @Test
    fun `an answered press's card is gone until a list reflects it, which then decides`() =
        staysOffUntilReflected(MockResponse.Builder().body(Examples.text("act-result.json")).build(), { it == Outcome.Done(null) }, shown = false)

    @Test
    fun `a lost press's card stays, off, until a list reflects it, and the press is sent once`() =
        staysOffUntilReflected(MockResponse.Builder().onResponseStart(SocketEffect.CloseSocket()).build(), { it is Outcome.Lost }, shown = true)

    @Test
    fun `a list requested before the press ended does not bring its card back`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val press = Press(1, item, null, item.action("reply"), Input(answers = answers), Outcome.Done(null))
        val machine = Machine("enoki", list, 1, Link.Reachable, mapOf(item.id to press))
        assertFalse(item in machine.read(list, 2, ended = emptySet()).shown(2))
        assertTrue(item in machine.read(list, 2, ended = setOf(1)).shown(2))
        assertTrue(machine.read(list, 2, ended = setOf(1)).pressable(item))
    }

    @Test
    fun `a press takes its card off from the touch until it comes to nothing or a list that reflects it still has the card`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val ask = list.ask("90aecfa2")
        fun shownAfter(ask: Ask?, action: String, outcome: Outcome?, settled: Boolean = false): Boolean {
            val press = Press(1, item, ask, (ask?.actions ?: item.actions).first { it.id == action })
            val started = Machine("enoki", list, 1, Link.Reachable).start(press)
            val ended = outcome?.let { started.end(press, it) } ?: started
            val after = if (settled) ended.read(list, 2, ended = setOf(1)) else ended
            return item in after.shown(2)
        }
        assertFalse(shownAfter(null, "reply", null))
        assertFalse(shownAfter(null, "dismiss", null))
        assertFalse(shownAfter(null, "reply", Outcome.Done(null)))
        assertFalse(shownAfter(null, "dismiss", Outcome.Done(null)))
        assertTrue("a list that reflects it still has it", shownAfter(null, "reply", Outcome.Done(null), settled = true))
        assertFalse(shownAfter(ask, "merge", null))
        assertFalse(shownAfter(ask, "merge", Outcome.Done("Merged into main.")))
        assertTrue(shownAfter(ask, "merge", Outcome.Failed("Not merged: dirty")))
        assertTrue(shownAfter(null, "reply", Outcome.Stale))
        assertTrue(shownAfter(null, "reply", Outcome.Failed("x")))
        assertTrue(shownAfter(null, "reply", Outcome.Lost("timeout")))
    }

    @Test
    fun `a merge that went through says so, keeps text typed for another ask, and one that failed brings its card back with the reason`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val merge = list.ask("90aecfa2")
        val press = Press(1, item, merge, merge.actions.first { it.id == "merge" })
        val started = Machine("enoki", list, 1, Link.Reachable).fill(item, item.action("reply"), answers).start(press)
        val merged = started.end(press, Outcome.Done("Merged into main."))
        assertEquals(listOf(Said(1, item.id, agentTitle(item.agent), "Merged into main.")), merged.said)
        assertEquals(listOf(given()), merged.read(list.copy(items = list.items - item), 2, setOf(1)).left.map { it.answers })
        assertEquals("the next press on the card", emptyList<Said>(), merged.start(press.copy(number = 2)).said)
        val failed = started.end(press, Outcome.Failed("Not merged: dirty"))
        assertTrue(item in failed.shown(2))
        assertEquals(emptyList<Said>(), failed.said)
        assertEquals(listOf(null, "Not merged: dirty"), failed.unsent.map { it.reason })
        assertEquals("no message", emptyList<Said>(), started.end(press, Outcome.Done(null)).said)
    }

    @Test
    fun `a pressed card that leaves the list takes its press with it`() = following("enoki") { inbox ->
        inbox.read()
        val old = server("enoki").list!!
        inbox.pressOn("turn", "dismiss")
        server("enoki").list = old.copy(items = old.items.filter { !it.id.endsWith(":turn") })
        val after = inbox.until { it.single().presses.isEmpty() }
        assertEquals(2, after.single().items.size)
    }

    @Test
    fun `a snoozed card is away, over a restart too, until its time is up`() {
        following("enoki") { inbox ->
            val item = inbox.read().card("turn").item
            inbox.snooze("enoki", item, 60_000)
            assertEquals(null, inbox.machines.value.cardOrNull("turn"))
            withTimeout(5.seconds) { while (Store(folder.root.resolve("inbox.json")).load().machines.single().snoozes.isEmpty()) delay(10) }
        }
        following { inbox ->
            assertEquals(null, inbox.read().cardOrNull("turn"))
            clock += 60_000
            assertNotNull(inbox.machines.value.cardOrNull("turn"))
        }
    }

    @Test
    fun `a card snoozed until it changes stays away however long, until its agent moves on`() = following("enoki") { inbox ->
        val item = inbox.read().card("turn").item
        assertEquals(UNTIL_CHANGED, inbox.snooze("enoki", item, UNTIL_CHANGED))
        clock += 365L * 24 * 60 * 60_000
        assertEquals(null, inbox.machines.value.cardOrNull("turn"))
    }

    @Test
    fun `the operator knows of a request that a snooze took away, once they wake it`() = following("enoki") { inbox ->
        val item = inbox.read().card("turn").item
        assertTrue(inbox.knows("enoki", item))
        inbox.snooze("enoki", item, 60_000)
        assertFalse(inbox.knows("enoki", item))
        inbox.wake("enoki", item.id)
        assertTrue(inbox.knows("enoki", item))
    }

    private fun FakeMachine.drop(key: String) {
        list = list!!.copy(items = list!!.items.filter { !it.id.endsWith(":$key") })
    }

    private fun given(question: String = Examples.list("item-list.json").ask("old-flag").text) = listOf(Given("old-flag", question, "Drop it"))

    private fun keptOnceItsCardLeft(answer: String, reason: String) = following("enoki") { inbox ->
        server("enoki").press = MockResponse.Builder().body(Examples.text(answer)).build()
        val agent = agentTitle(inbox.read().card("turn").item.agent)
        inbox.reply()
        inbox.until { it.cardOrNull("turn")?.enabled == true }
        assertEquals("while the card stays", emptyList<Unsent>(), inbox.machines.value.single().left)
        server("enoki").drop("turn")
        inbox.refresh()
        val left = inbox.until { it.single().left.isNotEmpty() }.single().left.single()
        assertEquals(Unsent(1, agent, null, "reply", "Reply", answers = given(), reason = reason), left)
        inbox.dismiss("enoki", left)
        assertEquals(emptyList<Unsent>(), inbox.machines.value.single().unsent)
    }

    @Test
    fun `a press that did nothing is kept with its answers over a restart before its card left`() {
        val store = Store(folder.root.resolve("inbox.json"))
        server("enoki").press = MockResponse.Builder().body(Examples.text("act-result.error.json")).build()
        following("enoki") { inbox ->
            inbox.read()
            inbox.reply()
            withTimeout(5.seconds) { while (store.load().machines.singleOrNull()?.unsent.isNullOrEmpty()) delay(10) }
        }
        following { inbox ->
            val machine = inbox.read().single()
            assertEquals(emptyList<Unsent>(), machine.left)
            assertEquals(listOf(given()), machine.drafts(inbox.machines.value.card("turn").item.id).map { it.answers })
            server("enoki").drop("turn")
            inbox.refresh()
            val left = inbox.until { it.single().left.isNotEmpty() }.single().left.single()
            assertEquals(listOf("reply", "Reply needs an answer"), listOf(left.action, left.reason))
        }
    }

    @Test
    fun `the next press on a card takes the place of one that did nothing, but not of its answers`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val merge = list.ask("90aecfa2")
        fun Machine.pressed(number: Long, ask: Ask?, action: String, input: Input, outcome: Outcome) =
            Press(number, item, ask, (ask?.actions ?: item.actions).first { it.id == action }, input).let { start(it).end(it, outcome) }
        val failed = Machine("enoki", list, 1, Link.Reachable)
            .pressed(1, null, "reply", Input(answers = answers), Outcome.Stale)
            .pressed(2, merge, "merge", Input(), Outcome.Failed("not ready"))
        assertEquals(listOf("reply", "merge"), failed.unsent.map { it.action })
        val dismissed = failed.pressed(3, null, "dismiss", Input(), Outcome.Done(null))
        assertEquals(listOf(given()), dismissed.read(list.copy(items = list.items - item), 2, setOf(3)).left.map { it.answers })
        assertEquals(emptyList<Unsent>(), failed.pressed(3, null, "reply", Input(answers = answers), Outcome.Done(null)).unsent.filter { it.filled })
    }

    @Test
    fun `a stale press is kept, with its answers, once its card left`() =
        keptOnceItsCardLeft("act-result.stale.json", "nothing was done, because the card had changed")

    @Test
    fun `a failed press is kept, with its answers, once its card left`() =
        keptOnceItsCardLeft("act-result.error.json", "Reply needs an answer")

    @Test
    fun `a press that was done or lost leaves nothing behind its card`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        for (outcome in listOf(Outcome.Done(null), Outcome.Lost("timeout"))) {
            val press = Press(1, item, null, item.action("reply"), Input(answers = answers), outcome)
            val machine = Machine("enoki", list, 1, Link.Reachable, mapOf(item.id to press))
            val after = machine.read(list.copy(items = list.items - item), 2, ended = setOf(1))
            assertEquals("$outcome", emptyList<Unsent>(), after.unsent)
            assertTrue(after.presses.isEmpty())
        }
    }

    @Test
    fun `answers not sent are kept once their card left, over a restart too`() {
        val store = Store(folder.root.resolve("inbox.json"))
        lateinit var unsent: Unsent
        following("enoki") { inbox ->
            val item = inbox.read().card("turn").item
            fun fill(text: String) = inbox.fill("enoki", item, item.action("reply"), if (text.isEmpty()) emptyList() else listOf(Answer("old-flag", text)))
            fill("Drop")
            fill("")
            assertTrue("cleared", inbox.machines.value.single().unsent.isEmpty())
            fill("Drop it, bec")
            withTimeout(5.seconds) { while (store.load().machines.singleOrNull()?.unsent.isNullOrEmpty()) delay(10) }
            assertEquals(listOf("Drop it, bec"), inbox.machines.value.card("turn").drafts.flatMap { it.answers }.map { it.text })
            server("enoki").drop("turn")
            inbox.refresh()
            unsent = inbox.until { it.single().left.isNotEmpty() }.single().unsent.single()
            assertEquals("Drop it, bec", unsent.answers.single().text)
            withTimeout(5.seconds) { while (store.load().machines.single().unsent != listOf(unsent)) delay(10) }
        }
        assertEquals(listOf(unsent), store.load().machines.single().unsent)
        following { inbox -> assertEquals(listOf(unsent), inbox.read().single().unsent) }
    }

    @Test
    fun `sent answers are no draft, and another press leaves them`() = following("enoki") { inbox ->
        val item = inbox.read().card("turn").item
        inbox.fill("enoki", item, item.action("reply"), answers)
        val merge = item.asks.first { it.key == "90aecfa2" }
        inbox.press("enoki", item, merge, merge.actions.first { it.id == "merge" })
        assertEquals(listOf("Drop it"), inbox.machines.value.single().drafts(item.id).flatMap { it.answers }.map { it.text })
        inbox.until { it.cardOrNull("turn")?.enabled == true }
        inbox.press("enoki", item, null, item.action("reply"), Input(answers = answers))
        assertTrue(inbox.machines.value.single().unsent.isEmpty())
    }

    @Test
    fun `a failed read says when it is tried again, and the one that works ends that`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        val reads = inbox.machines.value.first { it.host == "cremini" }.reads
        server("cremini").list = null
        inbox.refresh("cremini")
        val failed = inbox.until { all -> all.first { it.host == "cremini" }.link is Link.Failed }.first { it.host == "cremini" }
        // Shown at the second failure, whose pause is the second one.
        assertEquals(clock + 4_000, failed.retryAt)
        assertEquals(true, failed.answeredLast)
        assertEquals(reads + 2, failed.reads)
        assertEquals(1, server("enoki").reads.size)
        server("cremini").list = Examples.list("item-list.json")
        inbox.refresh("cremini")
        val back = inbox.until { all -> all.first { it.host == "cremini" }.link == Link.Reachable }.first { it.host == "cremini" }
        assertEquals(null, back.retryAt)
        assertEquals(true, back.answeredLast)
    }

    @Test
    fun `a machine replaced by another is a new one in its place, unless that one is listed`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        inbox.replace("enoki", "cremini")
        assertEquals(listOf("enoki", "cremini"), inbox.machines.value.map { it.host })
        inbox.replace("enoki", "mushroom")
        val now = inbox.until { all -> all.first().link == Link.Reachable }
        assertEquals(listOf("mushroom", "cremini"), now.map { it.host })
        assertEquals(1, server("mushroom").reads.size)
        assertTrue(queue(now, clock).none { it.key.host == "enoki" })
    }

    @Test
    fun `a removed machine's cards go`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        inbox.remove("cremini")
        assertEquals(listOf("enoki"), inbox.machines.value.map { it.host })
    }

    @Test
    fun `a machine's name is taken from what was typed or pasted`() {
        assertEquals("mac.tail1234.ts.net", hostOf(" Mac.tail1234.ts.net. "))
        assertEquals("mac.tail1234.ts.net", hostOf("https://mac.tail1234.ts.net:8738/"))
        assertEquals(null, hostOf("my mac"))
        assertEquals(null, hostOf("  "))
    }

    /** [list], as of [time], on a machine whose last read failed. */
    private fun unreachable(list: ItemList, time: Long = 100) =
        Machine("enoki", list.copy(observedAtMs = time), readAt = 1, link = Link.Failed("no answer"), answeredLast = false)

    private fun event(kind: String, at: Long, card: Item? = null, agent: String? = null, agents: List<String> = emptyList()) =
        Event(PROTOCOL_VERSION, "enoki", at, kind, card, agent, agents)

    @Test
    fun `a newer event takes away the cards it says their agents moved on from, and nothing else`() {
        val list = Examples.list("item-list.json")
        val turn = list.item("turn")
        val machine = unreachable(list)
        fun leftAfter(event: Event) = machine.heard(event).items.map { it.id.substringAfterLast(":") }
        val all = list.items.map { it.id.substringAfterLast(":") }
        assertEquals("another card", all - "turn", leftAfter(event(Event.CARD, 200, turn.copy(id = turn.id + "0"))))
        assertEquals("gone", all - "turn", leftAfter(event(Event.GONE, 200, agent = turn.agent.key)))
        assertEquals("current", listOf("turn"), leftAfter(event(Event.CURRENT, 200, agents = listOf(turn.agent.key))))
        assertEquals("the same card", all, leftAfter(event(Event.CARD, 200, turn)))
        assertEquals("facts", all, leftAfter(event(Event.FACTS, 200, agent = turn.agent.key)))
        assertEquals("an older card", all, leftAfter(event(Event.CARD, 50, turn.copy(id = turn.id + "0"))))
        assertEquals("a gone as old", all, leftAfter(event(Event.GONE, 100, agent = turn.agent.key)))
        assertEquals("any event is newer than ls", all - "turn", unreachable(list, time = 0).heard(event(Event.GONE, 1, agent = turn.agent.key)).items.map { it.id.substringAfterLast(":") })
    }

    @Test
    fun `a card whose screen could not be read leaves its agent's blocked card in place`() {
        val list = Examples.list("item-list.json")
        val blocked = list.item("blocked-b8140e27")
        val unread = Examples.list("item-list.unread.json").items.single().copy(id = blocked.id.replace("22", "23"), agent = blocked.agent)
        assertTrue(blocked in unreachable(list).heard(event(Event.CARD, 200, unread)).items)
        val turn = list.item("turn")
        assertFalse(turn in unreachable(list).heard(event(Event.CARD, 200, unread.copy(agent = turn.agent))).items)
    }

    @Test
    fun `a card an event takes away leaves what was not sent on it, as a read does, and records no read`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val press = Press(1, item, null, item.action("reply"), Input(answers = answers), Outcome.Done(null), settled = true)
        val machine = unreachable(list).fill(item, item.action("reply"), answers).copy(presses = mapOf(item.id to press))
        val after = machine.heard(event(Event.GONE, 200, agent = item.agent.key))
        assertEquals(listOf(given()), after.left.map { it.answers })
        assertTrue(after.presses.isEmpty())
        assertEquals(listOf(machine.link, machine.readAt, machine.answeredLast, 100L), listOf(after.link, after.readAt, after.answeredLast, after.list!!.observedAtMs))
    }

    @Test
    fun `a press that did nothing on a card an event took away while it ran is kept among what was not sent`() {
        val list = Examples.list("item-list.json")
        val item = list.item("turn")
        val press = Press(1, item, null, item.action("reply"), Input(answers = answers))
        val trimmed = unreachable(list).start(press).heard(event(Event.GONE, 200, agent = item.agent.key))
        assertEquals(listOf(given()), trimmed.end(press, Outcome.Stale).left.map { it.answers })
    }

    @Test
    fun `an event with the app away takes the cards away from what is saved`() = runBlocking {
        val store = Store(folder.root.resolve("inbox.json"))
        val list = Examples.list("item-list.json")
        val turn = list.item("turn")
        store.save(Saved(listOf(SavedMachine("enoki", list, readAt = 1))))
        val running = Job(coroutineContext[Job])
        val inbox = Inbox(store, CoroutineScope(coroutineContext + running), now = { clock }) { HttpServer(server(it).web.url("/")) }
        inbox.heard("enoki", event(Event.GONE, 200, agent = turn.agent.key))
        withTimeout(5.seconds) { while (store.load().machines.single().list!!.items.any { it.id == turn.id }) delay(10) }
        assertEquals(list.items - turn, store.load().machines.single().list!!.items)
        running.cancelAndJoin()
    }

    /** An inbox over machines saved with [lists], each by its host, as after the app was last in front. */
    private fun CoroutineScope.savedInbox(vararg lists: Pair<String, ItemList?>, firstRetry: kotlin.time.Duration = 2.seconds): Inbox {
        val store = Store(folder.root.resolve("inbox.json"))
        store.save(Saved(lists.map { (host, list) -> SavedMachine(host, list, readAt = 1) }))
        return Inbox(store, this, now = { clock }, firstRetry = firstRetry) { HttpServer(server(it).web.url("/")) }
    }

    private suspend fun Inbox.connected() = withTimeout(5.seconds) { fronts.first { it.since != 0L && !it.connecting } }

    private fun Inbox.machine(host: String) = machines.value.first { it.host == host }

    @Test
    fun `the app connects until every machine with cards has answered`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val list = Examples.list("item-list.json")
        val inbox = CoroutineScope(coroutineContext + running).savedInbox("enoki" to list, "cremini" to list)
        assertEquals(Front(), inbox.fronts.value)
        server("cremini").list = null
        CoroutineScope(coroutineContext + running).launch { inbox.follow() }
        inbox.until { all -> all.first { it.host == "enoki" }.link == Link.Reachable }
        withTimeout(5.seconds) { while (server("cremini").reads.isEmpty()) delay(10) }
        // Cremini's first failure is not shown: the read after it may put it right.
        assertTrue(inbox.fronts.value.connecting)
        assertEquals(Front(clock, connecting = true), inbox.fronts.value)
        server("cremini").list = list
        inbox.connected()
        assertEquals(Link.Reachable, inbox.machine("cremini").link)
        running.cancelAndJoin()
    }

    @Test
    fun `a machine with cards that fails holds the app connecting until its failure is shown`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = CoroutineScope(coroutineContext + running).savedInbox("enoki" to Examples.list("item-list.json"), firstRetry = 100.milliseconds)
        server("enoki").list = null
        CoroutineScope(coroutineContext + running).launch { inbox.follow() }
        inbox.connected()
        assertTrue(inbox.machine("enoki").link is Link.Failed)
        assertEquals(2, server("enoki").reads.size)
        running.cancelAndJoin()
    }

    @Test
    fun `a machine with no cards does not hold the app connecting, however it fails`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val list = Examples.list("item-list.json")
        val inbox = CoroutineScope(coroutineContext + running).savedInbox("enoki" to list, "cremini" to list.copy(items = emptyList()), "slow" to null)
        server("cremini").list = null
        server("slow").web.close()
        CoroutineScope(coroutineContext + running).launch { inbox.follow() }
        inbox.connected()
        assertEquals(Link.Reachable, inbox.machine("enoki").link)
        assertEquals(Link.Waiting, inbox.machine("cremini").link)
        running.cancelAndJoin()
    }

    @Test
    fun `with no machine in play the app is not connecting at all`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = CoroutineScope(coroutineContext + running).savedInbox("enoki" to null)
        CoroutineScope(coroutineContext + running).launch(start = kotlinx.coroutines.CoroutineStart.UNDISPATCHED) { inbox.follow() }
        assertEquals(Front(clock, connecting = false), inbox.fronts.value)
        running.cancelAndJoin()
    }

    @Test
    fun `a newer card event puts its machine in play until a read as new`() {
        val list = Examples.list("item-list.json")
        val empty = unreachable(list.copy(items = emptyList()))
        val card = list.item("turn")
        assertFalse(empty.inPlay)
        val heard = empty.heard(event(Event.CARD, 200, card))
        assertEquals(200L, heard.heardCardAt)
        assertTrue(heard.inPlay)
        assertEquals("the newest is kept", 300L, heard.heard(event(Event.CARD, 300, card)).heard(event(Event.CARD, 250, card)).heardCardAt)
        assertEquals("not newer than the list", null, empty.heard(event(Event.CARD, 100, card)).heardCardAt)
        assertEquals("not a card", null, empty.heard(event(Event.GONE, 200, agent = card.agent.key)).heardCardAt)
        assertEquals("an older read", 200L, heard.read(list.copy(items = emptyList(), observedAtMs = 150), 1, emptySet()).heardCardAt)
        val read = heard.read(list.copy(items = emptyList(), observedAtMs = 200), 1, emptySet())
        assertEquals("a read as new", null, read.heardCardAt)
        assertFalse(read.inPlay)
    }

    @Test
    fun `a card event holds the app connecting, over a restart too`() = runBlocking {
        val list = Examples.list("item-list.json").copy(items = emptyList())
        val first = Job(coroutineContext[Job])
        val inbox = CoroutineScope(coroutineContext + first).savedInbox("enoki" to list)
        inbox.heard("enoki", event(Event.CARD, 200, Examples.list("item-list.json").item("turn")))
        val store = Store(folder.root.resolve("inbox.json"))
        withTimeout(5.seconds) { while (store.load().machines.single().heardCardAt != 200L) delay(10) }
        first.cancelAndJoin()

        val running = Job(coroutineContext[Job])
        val restarted = Inbox(store, CoroutineScope(coroutineContext + running), now = { clock }) { HttpServer(server(it).web.url("/")) }
        assertTrue(restarted.machine("enoki").inPlay)
        server("enoki").list = null
        CoroutineScope(coroutineContext + running).launch(start = kotlinx.coroutines.CoroutineStart.UNDISPATCHED) { restarted.follow() }
        withTimeout(5.seconds) { while (server("enoki").reads.isEmpty()) delay(10) }
        assertTrue(restarted.fronts.value.connecting)
        server("enoki").list = list.copy(observedAtMs = 300)
        restarted.connected()
        assertEquals(null, restarted.machine("enoki").heardCardAt)
        running.cancelAndJoin()
    }

    @Test
    fun `each coming to the front connects again`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = CoroutineScope(coroutineContext + running).savedInbox("enoki" to Examples.list("item-list.json"))
        val front = launch(start = kotlinx.coroutines.CoroutineStart.UNDISPATCHED) { inbox.follow() }
        assertTrue(inbox.fronts.value.connecting)
        inbox.connected()
        front.cancelAndJoin()

        clock = 2_000L
        val again = launch(start = kotlinx.coroutines.CoroutineStart.UNDISPATCHED) { inbox.follow() }
        assertEquals(Front(2_000L, connecting = true), inbox.fronts.value)
        inbox.connected()
        again.cancelAndJoin()
        running.cancelAndJoin()
    }

    @Test
    fun `an unticked merge stays so with the draft, and is no line of its own once its card leaves`() {
        val list = Examples.list("item-list.several-merges.json")
        val item = list.items.single()
        val (infra, shop) = item.asks
        val send = item.action("reply")
        val machine = Machine("enoki", list, 1, Link.Reachable)
        val ticks = filledIn(item, emptyMap(), emptyMap())
        assertEquals("ticks alone are nothing to keep", emptyList<Unsent>(), machine.fill(item, send, ticks).unsent)
        val one = machine.fill(item, send, ticks.filter { it.ask == shop.key })
        assertEquals(listOf(infra.key), one.drafts(item.id).single().unticked)
        assertEquals(emptyList<Unsent>(), one.copy(unsent = one.unsent.map { it.copy(on = null) }).left)
        val press = Press(1, item, null, send, Input(answers = ticks.filter { it.ask == shop.key }))
        val failed = one.start(press).end(press, Outcome.Failed("dirty")).drafts(item.id).single()
        assertEquals(listOf(infra.key), failed.unticked)
        assertEquals("Merge", failed.answers.single().ticked)
        val dismiss = Press(2, item, null, item.action("dismiss"), Input())
        val back = one.start(dismiss).end(dismiss, Outcome.Failed("no answer"))
        assertEquals("another press that failed", listOf(infra.key), back.drafts(item.id).single { it.action == send.id }.unticked)
    }
}
