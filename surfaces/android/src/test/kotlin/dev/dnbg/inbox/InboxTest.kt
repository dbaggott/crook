package dev.dnbg.inbox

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
        val web = MockWebServer().also { it.dispatcher = this }.also { it.start() }

        override fun dispatch(request: RecordedRequest): MockResponse {
            if (request.method == "POST") {
                presses += request.body!!.utf8()
                return press
            }
            val list = list ?: return MockResponse.Builder().code(503).body("""{"version":1,"result":"error","message":"could not reach Herdr"}""").build()
            return MockResponse.Builder().body(wire.encodeToString(ItemList.serializer(), list)).build()
        }
    }

    @get:Rule
    val folder = TemporaryFolder()

    private val servers = mutableMapOf<String, FakeMachine>()
    private var clock = 1_000L

    private fun server(host: String) = servers.getOrPut(host) { FakeMachine() }

    private fun inbox(scope: CoroutineScope) =
        Inbox(Store(folder.root.resolve("inbox.json")), scope, now = { clock }, interval = 50.milliseconds) { host ->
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

    private fun List<Machine>.card(id: String, host: String = "enoki") =
        queue(this).flatMap { it.cards }.first { it.key.host == host && it.item.id.endsWith(":$id") }

    @Test
    fun `two machines' cards are one queue`() = following("enoki", "cremini") { inbox ->
        val groups = queue(inbox.read())
        assertEquals(listOf("enoki", "enoki", "enoki", "cremini", "cremini", "cremini"), groups.map { it.key.host })
        assertTrue(groups.flatMap { it.cards }.all { it.enabled })
    }

    @Test
    fun `a machine that fails keeps its last cards, off, and the other's stay on`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        server("cremini").list = null
        val failed = inbox.until { all -> all.any { it.link is Link.Failed } }
        val cremini = failed.first { it.host == "cremini" }
        assertEquals(Link.Failed("could not reach Herdr"), cremini.link)
        assertEquals(1_000L, cremini.readAt)
        assertFalse(failed.card("old-flag", "cremini").enabled)
        assertTrue(failed.card("old-flag", "enoki").enabled)

        server("cremini").web.close()
        clock = 2_000L
        val gone = inbox.until { all -> all.first { it.host == "enoki" }.readAt == 2_000L && all.first { it.host == "cremini" }.link != cremini.link }
        assertEquals(1_000L, gone.first { it.host == "cremini" }.readAt)
        assertTrue(gone.card("old-flag", "enoki").enabled)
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
            assertFalse(restarted.card("old-flag").enabled)
            running.cancelAndJoin()
        }
    }

    @Test
    fun `a save that fails stops nothing, and a later one succeeds`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val scope = CoroutineScope(coroutineContext + running)
        val missing = folder.root.resolve("missing")
        val store = Store(missing.resolve("inbox.json"))
        val inbox = Inbox(store, scope, now = { ++clock }, interval = 50.milliseconds) { HttpServer(server(it).web.url("/")) }
        inbox.add("enoki")
        scope.launch { inbox.follow() }
        val first = inbox.read().single().readAt!!
        inbox.until { it.single().readAt!! > first + 2 }
        missing.mkdir()
        withTimeout(5.seconds) { while (store.load().machines.isEmpty()) delay(10) }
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
        assertFalse(inbox.machines.value.card("old-flag").enabled)
        running.cancelAndJoin()
    }

    private fun Inbox.pressOn(id: String, action: String, input: String? = null, host: String = "enoki") {
        val item = machines.value.card(id, host).item
        press(host, item, item.action(action), input)
    }

    @Test
    fun `a press shows that it runs and then its result`() = following("enoki") { inbox ->
        inbox.read()
        for ((answer, outcome) in mapOf(
            "act-result.json" to Outcome.Done(null),
            "act-result.stale.json" to Outcome.Stale,
            "act-result.error.json" to Outcome.Failed("reply needs --text"),
        )) {
            server("enoki").press = MockResponse.Builder().body(Examples.text(answer)).build()
            inbox.pressOn("old-flag", "reply", "Drop it")
            val running = inbox.machines.value.card("old-flag")
            assertNotNull(running.press)
            assertEquals(null, running.press!!.outcome)
            assertFalse(running.enabled)
            inbox.until { it.card("old-flag").press?.outcome == outcome }
            inbox.until { it.card("old-flag").enabled }
        }
    }

    /** The server still gives the old list, with the card in `pressed`, until the press is reflected. */
    private fun staysOffUntilReflected(answer: MockResponse, ended: (Outcome?) -> Boolean) = following("enoki") { inbox ->
        val before = inbox.read()
        val old = server("enoki").list!!
        val item = before.card("old-flag").item
        server("enoki").press = answer
        server("enoki").list = old.copy(pressed = listOf(item.id))
        inbox.pressOn("old-flag", "reply", "Drop it")
        inbox.until { ended(it.card("old-flag").press?.outcome) }

        // Lists requested after the press ended still name it.
        repeat(3) {
            val read = ++clock
            val after = inbox.until { it.single().readAt == read }
            assertFalse(after.card("old-flag").enabled)
            assertTrue(after.card("90aecfa2").enabled)
        }

        server("enoki").list = old
        assertTrue(ended(inbox.until { it.card("old-flag").enabled }.card("old-flag").press?.outcome))
        assertEquals(1, server("enoki").presses.size)
    }

    @Test
    fun `an answered press's card stays off until a list reflects it`() =
        staysOffUntilReflected(MockResponse.Builder().body(Examples.text("act-result.json")).build()) { it == Outcome.Done(null) }

    @Test
    fun `a lost press's card stays off until a list reflects it, and the press is sent once`() =
        staysOffUntilReflected(MockResponse.Builder().onResponseStart(SocketEffect.CloseSocket()).build()) { it is Outcome.Lost }

    @Test
    fun `a list requested before the press ended does not turn its card on`() {
        val list = Examples.list("item-list.json")
        val item = list.item("old-flag")
        val press = Press(1, item, item.action("reply"), "Drop it", Outcome.Done(null))
        val machine = Machine("enoki", list, 1, Link.Reachable, mapOf(press.shownOn to press))
        assertFalse(machine.read(list, 2, ended = emptySet()).pressable(item))
        assertTrue(machine.read(list, 2, ended = setOf(1)).pressable(item))
    }

    @Test
    fun `an agent's press turns off every card of the agent and no other`() = following("enoki") { inbox ->
        inbox.read()
        server("enoki").press = MockResponse.Builder().body(Examples.text("act-result.json")).headersDelay(1, TimeUnit.SECONDS).build()
        inbox.pressOn("old-flag", "snooze-agent", "4h")
        val all = inbox.machines.value
        assertFalse(all.card("old-flag").enabled)
        assertFalse(all.card("90aecfa2").enabled)
        assertTrue(all.card("blocked-b8140e27").enabled)
        assertNotNull(queue(all).first { it.key.id == "t12" }.press)
    }

    @Test
    fun `a pressed card that leaves the list takes its press with it`() = following("enoki") { inbox ->
        inbox.read()
        val old = server("enoki").list!!
        inbox.pressOn("old-flag", "dismiss")
        server("enoki").list = old.copy(items = old.items.filter { !it.id.endsWith(":old-flag") })
        val after = inbox.until { it.single().presses.isEmpty() }
        assertEquals(3, after.single().items.size)
    }

    private fun FakeMachine.drop(id: String) {
        list = list!!.copy(items = list!!.items.filter { !it.id.endsWith(":$id") })
    }

    private fun keptOnceItsCardLeft(answer: String, reason: String) = following("enoki") { inbox ->
        server("enoki").press = MockResponse.Builder().body(Examples.text(answer)).build()
        val agent = agentTitle(inbox.read().card("old-flag").item.agent)
        inbox.pressOn("old-flag", "reply", "Drop it")
        inbox.until { it.card("old-flag").enabled }
        assertEquals("while the card stays", emptyList<Unsent>(), inbox.machines.value.single().left)
        server("enoki").drop("old-flag")
        val left = inbox.until { it.single().left.isNotEmpty() }.single().left.single()
        assertEquals(Unsent(1, agent, "reply", "Reply", "Drop it", reason), left)
        inbox.dismiss("enoki", left)
        assertEquals(emptyList<Unsent>(), inbox.machines.value.single().unsent)
    }

    @Test
    fun `a press that did nothing is kept over a restart before its card left`() {
        val store = Store(folder.root.resolve("inbox.json"))
        for ((action, input, text) in listOf(Triple("reply", "Drop it", "Drop it"), Triple("snooze", "1h", null))) {
            server("enoki").list = Examples.list("item-list.json")
            server("enoki").press = MockResponse.Builder().body(Examples.text("act-result.error.json")).build()
            following("enoki") { inbox ->
                inbox.read()
                inbox.pressOn("old-flag", action, input)
                withTimeout(5.seconds) { while (store.load().machines.singleOrNull()?.unsent.isNullOrEmpty()) delay(10) }
            }
            following { inbox ->
                val machine = inbox.read().single()
                assertEquals(emptyList<Unsent>(), machine.left)
                assertEquals(listOfNotNull(text), machine.drafts(inbox.machines.value.card("old-flag").item.id).map { it.text })
                server("enoki").drop("old-flag")
                val left = inbox.until { it.single().left.isNotEmpty() }.single().left.single()
                assertEquals(listOf(action, text, "reply needs --text"), listOf(left.action, left.text, left.reason))
                inbox.dismiss("enoki", left)
                withTimeout(5.seconds) { while (store.load().machines.single().unsent.isNotEmpty()) delay(10) }
            }
        }
    }

    @Test
    fun `the next press on a card takes the place of one that did nothing, but not of its text`() {
        val list = Examples.list("item-list.json")
        val item = list.item("old-flag")
        fun Machine.pressed(number: Long, action: String, input: String?, outcome: Outcome) =
            Press(number, item, item.action(action), input).let { start(it).end(it, outcome) }
        val failed = Machine("enoki", list, 1, Link.Reachable)
            .pressed(1, "reply", "Drop it", Outcome.Stale)
            .pressed(2, "snooze", "1h", Outcome.Stale)
        assertEquals(listOf("reply", "snooze"), failed.unsent.map { it.action })
        val dismissed = failed.pressed(3, "dismiss", null, Outcome.Done(null))
        assertEquals(listOf("Drop it"), dismissed.read(list.copy(items = list.items - item), 2, setOf(3)).left.map { it.text })
        assertEquals(emptyList<Unsent>(), failed.pressed(3, "reply", "Drop it", Outcome.Done(null)).unsent)
    }

    @Test
    fun `a stale press is kept, with its text, once its card left`() =
        keptOnceItsCardLeft("act-result.stale.json", "nothing was done, because the card had changed")

    @Test
    fun `a failed press is kept, with its text, once its card left`() =
        keptOnceItsCardLeft("act-result.error.json", "reply needs --text")

    @Test
    fun `a press that was done or lost leaves nothing behind its card`() {
        val list = Examples.list("item-list.json")
        val item = list.item("old-flag")
        for (outcome in listOf(Outcome.Done(null), Outcome.Lost("timeout"))) {
            val press = Press(1, item, item.action("reply"), "Drop it", outcome)
            val machine = Machine("enoki", list, 1, Link.Reachable, mapOf(press.shownOn to press))
            val after = machine.read(list.copy(items = list.items - item), 2, ended = setOf(1))
            assertEquals("$outcome", emptyList<Unsent>(), after.unsent)
            assertTrue(after.presses.isEmpty())
        }
    }

    @Test
    fun `text not sent is kept once its card left, over a restart too`() {
        val store = Store(folder.root.resolve("inbox.json"))
        lateinit var unsent: Unsent
        following("enoki") { inbox ->
            val item = inbox.read().card("old-flag").item
            fun type(text: String) = inbox.draft("enoki", item, item.action("reply"), text)
            type("Drop")
            type("")
            assertTrue("cleared", inbox.machines.value.single().unsent.isEmpty())
            type("Drop it, bec")
            withTimeout(5.seconds) { while (store.load().machines.singleOrNull()?.unsent.isNullOrEmpty()) delay(10) }
            assertEquals(listOf("Drop it, bec"), inbox.machines.value.card("old-flag").drafts.map { it.text })
            server("enoki").drop("old-flag")
            unsent = inbox.until { it.single().left.isNotEmpty() }.single().unsent.single()
            assertEquals("Drop it, bec", unsent.text)
            withTimeout(5.seconds) { while (store.load().machines.single().unsent != listOf(unsent)) delay(10) }
        }
        assertEquals(listOf(unsent), store.load().machines.single().unsent)
        following { inbox -> assertEquals(listOf(unsent), inbox.read().single().unsent) }
    }

    @Test
    fun `a sent text is no draft, and another press leaves one`() = following("enoki") { inbox ->
        val item = inbox.read().card("old-flag").item
        inbox.draft("enoki", item, item.action("reply"), "Drop it")
        inbox.press("enoki", item, item.action("snooze"), "1h")
        assertEquals(listOf("Drop it"), inbox.machines.value.card("old-flag").drafts.map { it.text })
        inbox.until { it.card("old-flag").enabled }
        inbox.press("enoki", item, item.action("reply"), "Drop it")
        assertTrue(inbox.machines.value.single().unsent.isEmpty())
    }

    @Test
    fun `a removed machine's cards go`() = following("enoki", "cremini") { inbox ->
        inbox.read()
        inbox.remove("cremini")
        assertEquals(listOf("enoki"), inbox.machines.value.map { it.host })
    }

    @Test
    fun `at the app's own interval, a changed list shows within 5 seconds`() = runBlocking {
        val running = Job(coroutineContext[Job])
        val scope = CoroutineScope(coroutineContext + running)
        val inbox = Inbox(Store(folder.root.resolve("inbox.json")), scope) { HttpServer(server(it).web.url("/")) }
        inbox.add("enoki")
        scope.launch { inbox.follow() }
        inbox.read()
        server("enoki").list = Examples.list("item-list.merge.json")
        inbox.until { all -> queue(all).map { it.key.id } == listOf("t3", "t5") }
        running.cancelAndJoin()
    }

    @Test
    fun `a machine's name is taken from what was typed or pasted`() {
        assertEquals("mac.tail1234.ts.net", hostOf(" Mac.tail1234.ts.net. "))
        assertEquals("mac.tail1234.ts.net", hostOf("https://mac.tail1234.ts.net:8738/"))
        assertEquals(null, hostOf("my mac"))
        assertEquals(null, hostOf("  "))
    }
}
