package app.dnbg.crook

import android.app.Notification
import android.app.NotificationManager
import android.content.Context
import android.content.Intent
import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.RuntimeEnvironment
import org.robolectric.Shadows.shadowOf

private const val HOST = "enoki.ts.net"

@RunWith(RobolectricTestRunner::class)
class NotificationsTest {
    @get:Rule
    val folder = TemporaryFolder()

    private val context: Context get() = RuntimeEnvironment.getApplication()
    private val manager get() = context.getSystemService(NotificationManager::class.java)
    private var clock = 10_000L
    private lateinit var notifications: Notifications

    private var settings = Settings()

    /** When the quiet the machines' presence makes ends, or null for none. */
    private var quietUntil: () -> Long? = { null }

    /** The times the quiet was to be settled again at. */
    private val wakes = mutableListOf<Long>()

    @Before
    fun start() {
        notifications = Notifications(context, settings = { settings }, now = { clock }, quietUntil = { quietUntil() }, wakeAt = { wakes += it })
    }

    private val reply = Action("reply", "Reply", "effect", "answers")
    private val dismiss = Action("dismiss", "Dismiss", "effect")

    /** The card [turn] of the agent [agent], with [asks], of the request its agent's turn [request] raised, if given. */
    private fun card(turn: String, agent: String = "101-5", asks: List<Ask> = listOf(Ask("q", "question", "Text of $turn", actions = emptyList())), actions: List<Action> = listOf(reply, dismiss), unread: Boolean = false, request: String? = null) =
        Item("$agent:$turn:card", Agent(agent, "orchard", "claude-code", "done", 7, 1, integration = "herdr", address = "at $agent", where = "orchard / 1"), asks, actions, "report", unread, request = request?.let { "$agent:$it" }, digest = request?.let { "d" })

    private fun blocked(turn: String, agent: String = "101-5", unread: Boolean = false) =
        card(turn, agent, listOf(Ask("blocked-$turn", "blocked", "Allow it?", actions = emptyList())), emptyList(), unread)

    private var time = 100L

    private fun event(kind: String, card: Item? = null, agent: String? = null, agents: List<String> = emptyList(), at: Long = ++time) =
        Event(PROTOCOL_VERSION, HOST, at, kind, card, agent, agents)

    private fun apply(e: Event, snoozed: Snooze? = null) = notifications.apply(HOST, e, snoozed)
    private fun cardEvent(card: Item, at: Long = ++time) = apply(event(Event.CARD, card, at = at))

    private fun showing(): Map<String, Notification> = manager.activeNotifications.filter { it.tag?.startsWith("$HOST ") == true }
        .associate { it.tag.substringAfter(' ') to it.notification }
    private fun shown(agent: String = "101-5") = Notifications.shownIn(showing().getValue(agent).extras)!!
    private fun text(n: Notification) = n.extras.getCharSequence(Notification.EXTRA_BIG_TEXT)?.toString()
    private fun labels(n: Notification) = n.actions.orEmpty().map { it.title.toString() }

    /** Whether posting [n] over one that shows makes no sound. */
    private fun silent(n: Notification) = n.flags and Notification.FLAG_ONLY_ALERT_ONCE != 0

    /** Whether [n] is on a channel that makes a sound, alerting when posted. */
    private fun sounds(n: Notification) = !silent(n) && manager.getNotificationChannel(n.channelId).importance == NotificationManager.IMPORTANCE_HIGH

    @Test
    fun `while someone is at a machine a card posts silently, and when that ends the newest quiet card sounds once`() {
        quietUntil = { 50_000 }
        cardEvent(card("w1"))
        clock += 1
        cardEvent(card("w1", agent = "102-5"))
        assertEquals(listOf(false, false), showing().values.map(::sounds))
        assertEquals("cards-silent", showing().getValue("101-5").channelId)
        assertTrue(shown("101-5").quiet && shown("102-5").quiet)

        notifications.settleQuiet()
        // Each quiet card asked for the wake too.
        assertEquals(listOf(50_000L, 50_000L, 50_000L), wakes)
        assertEquals(listOf(false, false), showing().values.map(::sounds))

        quietUntil = { null }
        notifications.settleQuiet()
        assertTrue(sounds(showing().getValue("102-5")))
        assertFalse(sounds(showing().getValue("101-5")))
        assertEquals("cards-silent", showing().getValue("101-5").channelId)
        assertFalse(shown("101-5").quiet || shown("102-5").quiet)

        // Nothing is owed any more.
        cardEvent(card("w2", agent = "103-5"))
        val before = showing().mapValues { it.value.`when` to it.value.channelId }
        notifications.settleQuiet()
        assertEquals(before, showing().mapValues { it.value.`when` to it.value.channelId })
    }

    @Test
    fun `a quiet card has the quiet settled when it ends, though no presence event asked for that`() {
        quietUntil = { 50_000 }
        cardEvent(card("w1"))
        assertEquals(listOf(50_000L), wakes)
    }

    @Test
    fun `the catch-up sounds only a card whose machine has a sound, and nothing when none has`() {
        quietUntil = { 50_000 }
        cardEvent(card("w1"))
        settings = Settings().machine(HOST) { it.alerting(Category.WAITING, Alert.SILENT) }
        quietUntil = { null }
        notifications.settleQuiet()
        assertFalse(sounds(showing().getValue("101-5")))
        assertFalse(shown().quiet)
    }

    @Test
    fun `opening the app clears the quiet marks with no sound`() {
        quietUntil = { 50_000 }
        cardEvent(card("w1"))
        notifications.opened()
        assertFalse(shown().quiet)
        assertFalse(sounds(showing().getValue("101-5")))
        quietUntil = { null }
        notifications.settleQuiet()
        assertFalse(sounds(showing().getValue("101-5")))
    }

    @Test
    fun `a card that sounds after the quiet pays what the quiet cards owe`() {
        quietUntil = { 50_000 }
        cardEvent(card("w1"))
        quietUntil = { null }
        cardEvent(card("w1", agent = "102-5"))
        assertTrue(sounds(showing().getValue("102-5")))
        assertFalse(shown("101-5").quiet)
    }

    @Test
    fun `presence leaves Silent and Off machines as they are`() {
        quietUntil = { 50_000 }
        settings = Settings().machine(HOST) { it.alerting(Category.WAITING, Alert.SILENT) }
        cardEvent(card("w1"))
        assertEquals("cards-silent", showing().getValue("101-5").channelId)
        assertFalse(shown().quiet)
        settings = Settings().machine(HOST) { it.alerting(Category.WAITING, Alert.OFF) }
        notifications.forget(HOST)
        cardEvent(card("w2"))
        assertTrue(showing().isEmpty())
    }

    @Test
    fun `with the switch off, a card sounds whoever is at a machine`() {
        quietUntil = { 50_000 }
        settings = Settings(quietAtComputer = false)
        cardEvent(card("w1"))
        assertTrue(sounds(showing().getValue("101-5")))
        assertFalse(shown().quiet)
        notifications.settleQuiet()
        assertEquals(emptyList<Long>(), wakes)
    }

    @Test
    fun `a snooze that is up while someone is at a machine posts silently`() {
        quietUntil = { 50_000 }
        notifications.snoozeUp(HOST, card("w1"), 5)
        assertFalse(sounds(showing().getValue("101-5")))
        assertTrue(shown().quiet)
    }

    @Test
    fun `a machine's own sound has a channel of its own, which goes once no machine has that sound and nothing shows on it`() {
        val gong = "content://media/internal/audio/media/7"
        manager.getNotificationChannel("cards").let { manager.createNotificationChannel(it.apply { enableVibration(false) }) }
        settings = Settings().machine(HOST) { it.copy(sound = gong) }
        cardEvent(card("w1"))
        val channel = manager.getNotificationChannel(showing().getValue("101-5").channelId)
        assertEquals(gong, channel.sound.toString())
        assertEquals(NotificationManager.IMPORTANCE_HIGH, channel.importance)
        assertFalse(channel.shouldVibrate())
        settings = Settings()
        notifications.settled(listOf(HOST))
        assertEquals(setOf("101-5"), showing().keys)
        notifications.forget(HOST)
        notifications.settled(listOf(HOST))
        assertNull(manager.getNotificationChannel(channel.id))
    }

    @Test
    fun `notifications are not allowed when a channel the settings post to is blocked`() {
        settings = Settings().alerting(Category.WAITING, Alert.SILENT)
        assertTrue(notifications.allowed)
        manager.createNotificationChannel(manager.getNotificationChannel("cards-silent").apply { importance = NotificationManager.IMPORTANCE_NONE })
        assertFalse(notifications.allowed)
    }

    @Test
    fun `a silent machine's cards show without a sound, and an off one's not at all`() {
        settings = Settings().machine(HOST) { it.alerting(Category.WAITING, Alert.SILENT) }
        cardEvent(card("w1"))
        assertEquals(NotificationManager.IMPORTANCE_LOW, manager.getNotificationChannel(showing().getValue("101-5").channelId).importance)
        settings = settings.machine(HOST) { it.alerting(Category.WAITING, Alert.OFF) }
        notifications.settled(listOf(HOST))
        assertEquals(emptyMap<String, Notification>(), showing())
        cardEvent(card("w2"))
        assertEquals(emptyMap<String, Notification>(), showing())
    }

    @Test
    fun `a card notifies with its machine's own alert for its category, else all machines', on the channels there were`() {
        val merge = card("w1", asks = listOf(Ask("m", "merge", "Merge it", actions = emptyList())))
        fun channelOf(agent: String) = showing().getValue(agent).channelId
        cardEvent(merge)
        cardEvent(card("w1", agent = "102-5"))
        assertEquals("cards-silent", channelOf("101-5"))
        assertEquals("cards", channelOf("102-5"))
        settings = Settings().machine(HOST) { it.alerting(Category.DONE, Alert.SOUND) }
        cardEvent(merge.copy(id = "101-5:w2:card"))
        assertEquals("cards", channelOf("101-5"))
        settings = Settings().alerting(Category.DONE, Alert.OFF)
        notifications.settled(listOf(HOST))
        assertEquals(setOf("102-5"), showing().keys)
        cardEvent(merge.copy(id = "101-5:w3:card"))
        assertEquals(setOf("102-5"), showing().keys)
        assertEquals(setOf("cards", "cards-silent"), manager.notificationChannels.map { it.id }.toSet())
    }

    @Test
    fun `an agent's next card in a category that is off takes its earlier notification away`() {
        settings = Settings().alerting(Category.DONE, Alert.OFF)
        cardEvent(card("w1"))
        cardEvent(card("w2", asks = listOf(Ask("m", "merge", "Merge it", actions = emptyList()))))
        assertEquals(emptyMap<String, Notification>(), showing())
    }

    @Test
    fun `a notification's Snooze lasts as long as the settings said when it was posted`() {
        settings = Settings(snooze = 15 * 60_000L)
        cardEvent(card("w1"))
        assertEquals(listOf("Reply", "Dismiss", "Snooze 15 minutes"), labels(showing().getValue("101-5")))
        settings = Settings()
        assertEquals(15 * 60_000L, shown().snooze)
    }

    @Test
    fun `an agent has one notification, which its next card replaces with a sound`() {
        cardEvent(card("w1"))
        val first = showing().getValue("101-5")
        assertEquals("orchard", first.extras.getString(Notification.EXTRA_TITLE))
        assertEquals("tab 1 · enoki", first.extras.getCharSequence(Notification.EXTRA_SUB_TEXT).toString())
        assertEquals(listOf("Reply", "Dismiss", "Snooze 20 minutes"), labels(first))
        assertTrue(first.actions.all { it.isAuthenticationRequired })
        cardEvent(card("w2"))
        assertEquals(setOf("101-5"), showing().keys)
        assertEquals(card("w2").id, shown().card.id)
        assertFalse(silent(showing().getValue("101-5")))
        cardEvent(card("w1", agent = "102-5"))
        assertEquals(setOf("101-5", "102-5"), showing().keys)
    }

    @Test
    fun `the same card again changes nothing, nor does an older event`() {
        cardEvent(card("w1"), at = 200)
        val posted = shown()
        cardEvent(card("w1"), at = 300)
        assertEquals(posted, shown())
        cardEvent(card("w2"), at = 150)
        apply(event(Event.GONE, agent = "101-5", at = 150))
        apply(event(Event.CURRENT, at = 150))
        assertEquals(posted, shown())
    }

    @Test
    fun `gone and current take away what they say is gone`() {
        cardEvent(card("w1"))
        cardEvent(card("w1", agent = "102-5"))
        cardEvent(card("w1", agent = "103-5"))
        apply(event(Event.GONE, agent = "101-5"))
        assertEquals(setOf("102-5", "103-5"), showing().keys)
        apply(event(Event.CURRENT, agents = listOf("102-5", "103-5")))
        assertEquals(setOf("102-5", "103-5"), showing().keys)
        apply(event(Event.CURRENT, agents = emptyList()))
        assertEquals(emptySet<String>(), showing().keys)
    }

    @Test
    fun `a facts event changes no notification, one swiped away included`() {
        cardEvent(card("w1"))
        cardEvent(card("w1", agent = "102-5"))
        manager.cancel("$HOST 102-5", 0)
        val before = shown()
        apply(event(Event.FACTS, agent = "101-5"))
        apply(event(Event.FACTS, agent = "102-5"))
        assertEquals(before, shown())
        assertEquals(setOf("101-5"), showing().keys)
    }

    @Test
    fun `an unread card changes nothing while a blocked card of its agent shows or is snoozed`() {
        cardEvent(blocked("3"))
        cardEvent(blocked("4", unread = true))
        assertEquals(blocked("3").id, shown().card.id)

        val snoozed = Snooze(blocked("3", agent = "102-5").id, "102-5", blocked = true, until = Long.MAX_VALUE)
        apply(event(Event.CARD, blocked("4", agent = "102-5", unread = true)), snoozed)
        assertNull(showing()["102-5"])

        cardEvent(blocked("4", agent = "103-5", unread = true))
        assertTrue(shown("103-5").card.unread)
    }

    @Test
    fun `a running snooze of the same card holds its event back`() {
        val snoozed = Snooze(card("w1").id, "101-5", blocked = false, until = Long.MAX_VALUE)
        apply(event(Event.CARD, card("w1")), snoozed)
        assertNull(showing()["101-5"])
    }

    @Test
    fun `a notification holds the whole of an ask within Android's limit, and numbers several`() {
        val long = "Keep the old flag?\n".repeat(53)
        cardEvent(card("w1", asks = listOf(Ask("q", "question", long, actions = emptyList()))))
        assertEquals(long.trim(), text(showing().getValue("101-5")))
        val two = listOf(Ask("a", "question", "First?", actions = emptyList()), Ask("b", "question", "Second?", actions = emptyList()))
        cardEvent(card("w2", asks = two))
        assertEquals("1. First?\n\n2. Second?", text(showing().getValue("101-5")))
        fun fruit(vararg options: String) = Ask("q", "question", "Fruit?", options.map { Option(it) }, actions = emptyList())
        assertEquals("Fruit?", notificationText(card("w3", asks = listOf(fruit("Apple", "Banana")))))
        assertEquals("Fruit?\n- A\n- B\n- C\n- D", notificationText(card("w3", asks = listOf(fruit("A", "B", "C", "D")))))
        assertEquals("1. Fruit?\n- A\n- B\n\n2. First?", notificationText(card("w3", asks = listOf(fruit("A", "B"), two[0]))))
        assertEquals(MAX_TEXT, notificationText(card("w3", asks = listOf(Ask("q", "question", "x".repeat(2000), actions = emptyList())))).length)
    }

    @Test
    fun `reading a list takes away the notifications of its cards and of those gone, but not a newer card's, and posts none`() {
        cardEvent(card("w1"), at = 100)
        cardEvent(card("w1", agent = "102-5"), at = 300)
        cardEvent(blocked("3", agent = "103-5"), at = 100)
        cardEvent(card("w1", agent = "104-5"), at = 100)
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1", agent = "104-5"), blocked("4", agent = "103-5", unread = true), card("w9", agent = "105-5")), observedAtMs = 200))
        assertEquals(setOf("102-5"), showing().keys)
        // The list that an event was made from has the event's own time.
        cardEvent(card("w2", agent = "104-5"), at = 400)
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w2", agent = "104-5")), observedAtMs = 400))
        assertFalse("104-5" in showing())
    }

    @Test
    fun `reading a list leaves a card's notification while its press runs, and the press that then fails alerts on it`() {
        val list = ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1", request = "w1")), observedAtMs = 200)
        cardEvent(card("w1", request = "w1"), at = 100)
        clock += 1000
        assertTrue(notifications.begin(shown(), shown().buttons.first()))
        notifications.listed(HOST, list)
        assertEquals(Shown.State.RUNNING, shown().press)
        notifications.end(HOST, card("w1", request = "w1"), "Reply", Outcome.Failed("no Herdr"))
        assertTrue(sounds(showing().getValue("101-5")))
        notifications.listed(HOST, list)
        assertTrue(showing().isEmpty())
    }

    @Test
    fun `a card seen in the app does not notify when its server sends it again, nor an event older than the list, and the agent's next card does`() {
        val seen = ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1", request = "w1")), observedAtMs = 100)
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, seen, readAt = 100))))
        process(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1"), at = 200))
            take(inbox, event(Event.CARD, card("w0", request = "w0"), at = 50))
            take(inbox, event(Event.CARD, card("w1", agent = "102-5"), at = 50))
            assertTrue(showing().isEmpty())
            take(inbox, event(Event.CARD, card("w2", request = "w2"), at = 300))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a prompt with the id of one seen in the app notifies, since the agent may have stopped at it again`() {
        val seen = ItemList(PROTOCOL_VERSION, "dev", items = listOf(blocked("3")), observedAtMs = 100)
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, seen, readAt = 100))))
        process(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, blocked("3"), at = 200))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `an older event of an agent that an incomplete list leaves out still notifies`() {
        val seen = ItemList(PROTOCOL_VERSION, "dev", items = emptyList(), observedAtMs = 100, unreadable = listOf(Unreadable("herdr", "Herdr", "no Herdr is running")))
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, seen, readAt = 100))))
        process(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1"), at = 50))
            assertEquals(setOf("101-5"), showing().keys)
        }
    }

    /** Presses Reply on a card in the app, leaves the app, applies [meanwhile], and has the press end with [outcome], before the app leaves the front when [early]. */
    private fun pressedAndLeft(outcome: Outcome, early: Boolean = false, meanwhile: suspend (Inbox) -> Unit = {}) = runBlocking {
        manager.cancelAll()
        val answer = CompletableDeferred<Unit>()
        val pressed = CompletableDeferred<Unit>()
        val fake = FakeServer(outcome).apply { cards = { ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1", request = "w1")), observedAtMs = 100) } }
        val pressedCard = card("w1", request = "w1")
        val server = object : Server by fake {
            override suspend fun press(request: ActRequest): Outcome {
                pressed.complete(Unit)
                answer.await()
                return outcome
            }
        }
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(server) { inbox, _ ->
            val front = launch { inbox.follow() }
            withTimeout(5.seconds) { inbox.machines.first { it.single().link == Link.Reachable } }
            inbox.press(HOST, pressedCard, pressedCard.asks.single(), reply, Input(answers = listOf(Answer("q", "Drop it"))))
            pressed.await()
            if (early) {
                answer.complete(Unit)
                withTimeout(5.seconds) { inbox.machines.first { it.single().presses.values.none { p -> p.outcome == null } } }
            }
            front.cancelAndJoin()
            meanwhile(inbox)
            answer.complete(Unit)
            withTimeout(5.seconds) { inbox.machines.first { it.single().presses.values.none { p -> p.outcome == null } } }
            delay(if (early) 2_200 else 50)
        }
    }

    @Test
    fun `a press made in the app that does not go through after the operator left alerts, unless its card is gone`() {
        for (outcome in listOf(Outcome.Stale, Outcome.Failed("no Herdr"), Outcome.Lost("timeout"))) {
            pressedAndLeft(outcome)
            assertTrue("$outcome", sounds(showing().getValue("101-5")))
            assertTrue("$outcome", shown().result!!.startsWith("Reply: "))
        }
        pressedAndLeft(Outcome.Failed("no Herdr"), early = true)
        assertTrue("the answer came as the operator left", sounds(showing().getValue("101-5")))
        pressedAndLeft(Outcome.Done(null))
        assertTrue(showing().isEmpty())
        pressedAndLeft(Outcome.Failed("no Herdr")) {
            take(it, event(Event.CARD, card("w2", request = "w1"), at = 200))
            assertFalse("a repeat while the press runs", sounds(showing().getValue("101-5")))
        }
        assertEquals(card("w2").id, shown().card.id)
        assertTrue("the repeat, once the press failed", sounds(showing().getValue("101-5")))
        pressedAndLeft(Outcome.Lost("timeout")) { take(it, event(Event.GONE, agent = "101-5", at = 200)) }
        assertTrue(showing().isEmpty())
        settings = Settings(alerts = Category.entries.associateWith { Alert.OFF })
        pressedAndLeft(Outcome.Failed("no Herdr"))
        assertTrue(showing().isEmpty())
    }

    @Test
    fun `the buttons answer first, then Dismiss, then Snooze`() {
        fun labelsOf(card: Item) = notificationButtons(card, HOUR).map { it.label }
        fun option(n: Int, typed: Boolean = false) = Action("option-$n-aa", "Option $n", "effect", "text".takeIf { typed })
        fun picker(vararg options: Action) = card("w1", asks = listOf(Ask("p", "blocked", "Pick", actions = options.toList())), actions = emptyList())
        assertEquals(listOf("Reply", "Dismiss", "Snooze 1 hour"), labelsOf(card("w1")))
        assertEquals(listOf("Reply", "Dismiss", "Snooze 1 hour"), labelsOf(Examples.list("item-list.json").item("stopped-c1982a96")))
        assertEquals(listOf("Option 1", "Option 2", "Snooze 1 hour"), labelsOf(picker(option(1), option(2))))
        val long = picker(option(1), option(2)).let { it.copy(asks = it.asks.map { ask -> ask.copy(text = "y".repeat(1500)) }) }
        assertEquals("what is cut can't be allowed", listOf("Snooze 1 hour"), labelsOf(long))
        assertEquals(listOf("Option 1", "Option 2", "Something else"), labelsOf(picker(option(1), option(2), option(3, typed = true).copy(label = "Something else"))))
        assertEquals(listOf("Snooze 1 hour"), labelsOf(picker(option(1), option(2), option(3), option(4))))
        val answer = Action("answer", "Answer", "effect", "choices")
        val prompt = card("w1", asks = listOf(Ask("q", "blocked", "Fruit?", listOf(Option("Apple"), Option("Banana")), actions = emptyList())), actions = listOf(answer))
        assertEquals(listOf("Apple", "Banana", "Reply"), labelsOf(prompt))
        assertEquals(listOf("Reply", "Snooze 1 hour"), labelsOf(prompt.copy(asks = prompt.asks.map { it.copy(multiSelect = true) })))
        val question = card("w1", asks = listOf(Ask("q", "question", "Fruit?", listOf(Option("Apple"), Option("Banana")), actions = emptyList())))
        assertEquals(listOf("Apple", "Banana", "Reply"), labelsOf(question))
        assertEquals(listOf("reply" to "Apple", "reply" to "Banana", "reply" to null), notificationButtons(question, HOUR).map { it.action.id to it.option })
        for (id in listOf("merge", "merge-3f1c2a9")) {
            val merge = Action(id, "Merge", "effect")
            val several = card("w1", asks = listOf(Ask("a", "question", "One?", actions = emptyList()), Ask("m", "merge", "Merge it", actions = listOf(merge))))
            assertEquals(listOf("Merge", "Dismiss", "Snooze 1 hour"), labelsOf(several))
        }
        val questions = prompt.copy(asks = prompt.asks + Ask("r", "blocked", "Size?", listOf(Option("S"), Option("M")), actions = emptyList()))
        assertEquals(listOf("Snooze 1 hour"), labelsOf(questions))
    }

    @Test
    fun `tapping a notification opens its card`() {
        cardEvent(card("w1"))
        val intent: Intent = shadowOf(showing().getValue("101-5").contentIntent).savedIntent
        assertEquals(MainActivity::class.java.name, intent.component!!.className)
        assertEquals(listOf(HOST, card("w1").id), listOf(EXTRA_HOST, EXTRA_CARD).map(intent::getStringExtra))
    }

    @Test
    fun `the notification that cards may have been missed goes when the app is opened`() {
        notifications.missed()
        assertEquals(1, manager.activeNotifications.count { it.tag == "missed" })
        notifications.opened()
        assertEquals(0, manager.activeNotifications.count { it.tag == "missed" })
    }

    @Test
    fun `a press shows that it runs, and then its result`() {
        cardEvent(card("w1"))
        clock += 1000
        val button = shown().buttons.first()
        assertTrue(notifications.begin(shown(), button))
        assertFalse(notifications.begin(shown(), button))
        assertEquals(emptyList<String>(), labels(showing().getValue("101-5")))
        notifications.end(HOST, card("w1"), "Reply", Outcome.Done(null))
        assertTrue(shown().result!!.contains("done"))
        notifications.end(HOST, card("w1"), "Reply", Outcome.Failed("no Herdr"))
        notifications.doneSeen(HOST, card("w1").id)
        assertTrue("a failure stays", shown().result!!.contains("no Herdr"))
        notifications.end(HOST, card("w1"), "Reply", Outcome.Done(null))
        cardEvent(card("w2"))
        notifications.doneSeen(HOST, card("w1").id)
        assertEquals("the agent's next card stays", card("w2").id, shown().card.id)
        notifications.end(HOST, card("w2"), "Reply", Outcome.Done(null))
        notifications.doneSeen(HOST, card("w2").id)
        assertTrue(showing().isEmpty())
    }

    /** A machine that answers every press with [outcome], and each read with [cards]. */
    private class FakeServer(private val outcome: Outcome) : Server {
        val presses = CopyOnWriteArrayList<ActRequest>()
        val reads = CopyOnWriteArrayList<Boolean>()

        @Volatile var cards: suspend () -> ItemList = { ItemList(PROTOCOL_VERSION, "dev", items = emptyList(), observedAtMs = 1) }
        override suspend fun cards(fresh: Boolean) = this.cards.invoke().also { reads += fresh }
        override suspend fun press(request: ActRequest) = outcome.also { presses += request }
        override suspend fun react(request: ReactRequest): Outcome = Outcome.Done(null)
        override suspend fun register(request: RegisterRequest): Identity? = null
        override suspend fun unregister(request: UnregisterRequest) = Unit
    }

    private val inboxFile by lazy { folder.root.resolve("inbox.json") }
    private val pressFolder by lazy { folder.root.resolve("presses") }
    private val typed get() = NotificationPress(HOST, card("w1"), "q", reply, "Reply", "Drop it")

    private val pushes = object : Pushes {
        override val phone = "phone"
        override suspend fun registration() = null
        override fun listed(host: String, list: ItemList) = notifications.listed(host, list)
        override fun undone(host: String, card: Item, listed: Item?, time: Long, action: Action, outcome: Outcome) = notifications.undone(host, card, listed, time, action.label, outcome)
        override fun removed(host: String) = notifications.forget(host)
    }

    /** Runs [body] with the app's inbox as the app's process starts it, closed. */
    private fun process(server: Server, body: suspend CoroutineScope.(Inbox, NotificationPresses) -> Unit) = runBlocking {
        val running = Job(coroutineContext[Job])
        val inbox = Inbox(Store(inboxFile), CoroutineScope(coroutineContext + running), pushes = pushes) { server }
        body(inbox, NotificationPresses(pressFolder, inbox, notifications))
        running.cancelAndJoin()
    }

    /** Runs [body] with the app in front, on a machine read once. */
    private fun inFront(body: suspend CoroutineScope.(Inbox, FakeServer) -> Unit) = runBlocking {
        val server = FakeServer(Outcome.Done(null))
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        process(server) { inbox, _ ->
            val front = launch { inbox.follow() }
            withTimeout(5.seconds) { inbox.machines.first { it.single().link == Link.Reachable } }
            body(inbox, server)
            front.cancelAndJoin()
        }
    }

    /** Takes [event] as the app does, to the end. */
    private suspend fun take(inbox: Inbox, event: Event) = coroutineScope { receive(event, inbox, notifications, this) }

    @Test
    fun `a card with the app in front reads the list at once, and notifies only when that read fails`() = inFront { inbox, server ->
        server.cards = { ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1")), observedAtMs = 500) }
        take(inbox, event(Event.CARD, card("w1")))
        assertEquals(card("w1").id, inbox.machines.value.single().items.single().id)
        assertTrue(showing().isEmpty())

        server.cards = { throw IOException("no route") }
        take(inbox, event(Event.CARD, card("w2"), at = 600))
        assertEquals(card("w2").id, shown().card.id)
    }

    @Test
    fun `a presence event quiets the cards with the app closed, reads no list, and its away sounds the catch-up`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        val server = FakeServer(Outcome.Done(null))
        process(server) { inbox, _ ->
            quietUntil = { inbox.quietUntil(settings.awayAfter) }
            // The inbox goes by the phone's clock.
            val until = System.currentTimeMillis() + 1_800_000
            take(inbox, Event(PROTOCOL_VERSION, HOST, ++time, Event.PRESENCE, present = true, presentUntilMs = until))
            assertEquals(listOf(until), wakes)
            take(inbox, event(Event.CARD, card("w1")))
            assertFalse(sounds(showing().getValue("101-5")))
            take(inbox, Event(PROTOCOL_VERSION, HOST, ++time, Event.PRESENCE, present = false))
            assertTrue(sounds(showing().getValue("101-5")))
            assertTrue(server.reads.isEmpty())
        }
    }

    /**
     * Runs [body] with the app closed on [hosts], its inbox on the test's
     * clock, and the quiet that the machines' presence makes.
     */
    private fun presenceOn(vararg hosts: String, body: suspend CoroutineScope.(Inbox) -> Unit) = presenceAmong(hosts.map { SavedMachine(it) }, body)

    /** Runs [body] as [presenceOn] does, on [machines] as saved. */
    private fun presenceAmong(machines: List<SavedMachine>, body: suspend CoroutineScope.(Inbox) -> Unit) = runBlocking {
        Store(inboxFile).save(Saved(machines))
        val running = Job(coroutineContext[Job])
        val inbox = Inbox(Store(inboxFile), CoroutineScope(coroutineContext + running), now = { clock }, pushes = pushes) { FakeServer(Outcome.Done(null)) }
        quietUntil = { inbox.quietUntil(settings.awayAfter) }
        body(inbox)
        running.cancelAndJoin()
    }

    /** Takes a presence of [host] whose last input was at [input]: present for 30 minutes, or away. */
    private suspend fun presence(inbox: Inbox, present: Boolean, input: Long, host: String = HOST, locked: Boolean? = null) = take(
        inbox,
        Event(PROTOCOL_VERSION, host, ++time, Event.PRESENCE, present = present, presentUntilMs = if (present) clock + 30 * MINUTE else null, lastInputAtMs = input, locked = locked),
    )

    /** A card event of [card] carrying a report of its machine: present for 30 minutes, or away. */
    private fun carrying(card: Item, present: Boolean, locked: Boolean? = null): Event {
        val report = PresenceEntry(present, if (present) clock + 30 * MINUTE else null, clock, locked, observedAtMs = ++time)
        return Event(PROTOCOL_VERSION, HOST, ++time, Event.CARD, card, presence = listOf(report))
    }

    /** A card event of [card] carrying a peer's report: [id]'s, at [address], present for 30 minutes. */
    private fun carryingPeer(card: Item, id: String, address: String): Event {
        val report = PresenceEntry(true, clock + 30 * MINUTE, clock, observedAtMs = ++time, machine = id, address = address)
        return Event(PROTOCOL_VERSION, HOST, ++time, Event.CARD, card, presence = listOf(report))
    }

    @Test
    fun `a card carrying a peer's present report posts quietly while the phone last held that machine away`() {
        val away = Presence(false, 0, time = 1, input = clock - 20 * MINUTE)
        presenceAmong(listOf(SavedMachine(HOST), SavedMachine("other.ts.net", presence = away, identity = Identity("other", "key")))) { inbox ->
            take(inbox, carryingPeer(card("w1"), "other", "other.ts.net"))
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
            assertTrue(inbox.machines.value.single { it.host == "other.ts.net" }.presence!!.present)
        }
    }

    @Test
    fun `a peer's present report under an id the phone has no machine for quiets the phone, also in a new process, until it ends`() {
        presenceOn(HOST) { inbox ->
            take(inbox, carryingPeer(card("w1"), "shiitake", "shiitake.ts.net"))
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
            withTimeout(5.seconds) { while (Store(inboxFile).load().machines.all { it.relayed.isEmpty() }) delay(10) }
        }
        // As QuietWorker finds it, with the app started for it alone.
        presenceAmong(Store(inboxFile).load().machines) { inbox ->
            assertEquals(clock + 30 * MINUTE, inbox.quietUntil(settings.awayAfter))
            clock += 30 * MINUTE
            assertNull(inbox.quietUntil(settings.awayAfter))
        }
    }

    @Test
    fun `a card that says someone is at its machine posts quietly, though the machine was last known away`() {
        presenceOn(HOST) { inbox ->
            presence(inbox, false, clock - 20 * MINUTE)
            take(inbox, carrying(card("w1"), present = true))
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a card that ends the quiet sounds once, itself, and the cards posted quietly earlier stay silent`() {
        presenceOn(HOST) { inbox ->
            presence(inbox, true, clock)
            take(inbox, event(Event.CARD, card("w1")))
            assertTrue(shown().quiet)
            take(inbox, carrying(card("w1", agent = "102-5"), present = false, locked = true))
            assertTrue(sounds(showing().getValue("102-5")))
            assertFalse(sounds(showing().getValue("101-5")))
            assertFalse(shown().quiet)
        }
    }

    @Test
    fun `a card that ends the quiet without a sound of its own sounds the newest card owed one`() {
        presenceOn(HOST) { inbox ->
            presence(inbox, true, clock)
            take(inbox, event(Event.CARD, card("w1")))
            val done = card("w1", agent = "102-5", asks = listOf(Ask("d", "done", "Done.", actions = emptyList())))
            take(inbox, carrying(done, present = false, locked = true))
            assertFalse(sounds(showing().getValue("102-5")))
            assertTrue(sounds(showing().getValue("101-5")))
            assertFalse(shown().quiet)
        }
    }

    @Test
    fun `an away keeps the phone quiet until Away after has passed since the last input, and then the catch-up sounds`() {
        settings = Settings(awayAfter = 10 * MINUTE)
        presenceOn(HOST) { inbox ->
            val input = clock - 2 * MINUTE
            presence(inbox, false, input)
            take(inbox, event(Event.CARD, card("w1")))
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
            assertEquals(input + 10 * MINUTE, wakes.last())
            clock = input + 10 * MINUTE
            notifications.settleQuiet()
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a present that comes before Away after has passed cancels the catch-up`() {
        settings = Settings(awayAfter = 10 * MINUTE)
        presenceOn(HOST) { inbox ->
            val input = clock - 2 * MINUTE
            presence(inbox, false, input)
            take(inbox, event(Event.CARD, card("w1")))
            clock += 5 * MINUTE
            presence(inbox, true, clock)
            assertEquals(clock + 30 * MINUTE, wakes.last())
            clock = input + 10 * MINUTE
            notifications.settleQuiet()
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a lock ends the quiet at once, also after an away without one`() {
        settings = Settings(awayAfter = 15 * MINUTE)
        presenceOn(HOST) { inbox ->
            presence(inbox, false, clock - 2 * MINUTE)
            take(inbox, event(Event.CARD, card("w1")))
            assertTrue(shown().quiet)
            presence(inbox, false, clock, locked = true)
            assertTrue(sounds(showing().getValue("101-5")))
            assertFalse(shown().quiet)
        }
    }

    @Test
    fun `leaving one machine while another says someone is at it sounds nothing, until the last of them ends`() {
        val other = "cremini.ts.net"
        presenceOn(HOST, other) { inbox ->
            presence(inbox, true, clock, host = other)
            val until = clock + 30 * MINUTE
            take(inbox, event(Event.CARD, card("w1")))
            presence(inbox, false, clock - 2 * MINUTE)
            clock += 10 * MINUTE
            notifications.settleQuiet()
            assertTrue(shown().quiet)
            assertEquals(until, wakes.last())
            clock = until
            notifications.settleQuiet()
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `lowering Away after moves the catch-up, and sounds it at once when that time has passed`() {
        settings = Settings(awayAfter = 15 * MINUTE)
        presenceOn(HOST) { inbox ->
            val input = clock - 2 * MINUTE
            presence(inbox, false, input)
            take(inbox, event(Event.CARD, card("w1")))
            assertEquals(input + 15 * MINUTE, wakes.last())
            settings = settings.copy(awayAfter = 10 * MINUTE)
            notifications.settleQuiet()
            assertEquals(input + 10 * MINUTE, wakes.last())
            assertTrue(shown().quiet)
            clock = input + 6 * MINUTE
            settings = settings.copy(awayAfter = 5 * MINUTE)
            notifications.settleQuiet()
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `opening the app leaves the phone quiet while a machine says someone is at it`() {
        presenceOn(HOST) { inbox ->
            presence(inbox, true, clock)
            notifications.opened()
            take(inbox, event(Event.CARD, card("w1")))
            assertTrue(shown().quiet)
            assertFalse(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `every kind of event with the app in front reads the list`() = inFront { inbox, server ->
        val before = server.reads.size
        for (kind in listOf(Event.GONE, Event.FACTS, Event.CURRENT)) take(inbox, event(kind, agent = "101-5".takeIf { kind != Event.CURRENT }))
        assertEquals(before + 3, server.reads.size)
    }

    private fun keptWhenClosed(outcome: Outcome, reason: String, mayHaveArrived: Boolean = false) {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, ItemList(PROTOCOL_VERSION, "dev", items = emptyList()), 1))))
        cardEvent(card("w1"))
        val server = FakeServer(outcome)
        process(server) { _, presses -> presses.run(presses.accept(typed)) }
        assertEquals(listOf(ActRequest(card("w1").id, "reply", answers = listOf(Answer("q", "Drop it")))), server.presses)

        apply(event(Event.GONE, agent = "101-5"))
        assertTrue(showing().isEmpty())
        process(server) { inbox, _ ->
            val front = launch { inbox.follow() }
            val open = withTimeout(5.seconds) { inbox.machines.first { it.single().link == Link.Reachable } }.single()
            val given = listOf(Given("q", "Text of w1", "Drop it"))
            assertEquals(listOf(Unsent(1, "orchard", null, "reply", "Reply", null, given, reason, null, mayHaveArrived)), open.left)
            front.cancelAndJoin()
        }
    }

    @Test
    fun `a stale reply is in the queue when the app is opened, with its text`() =
        keptWhenClosed(Outcome.Stale, "nothing was done, because the card had changed")

    @Test
    fun `a failed reply is in the queue when the app is opened, with its text`() =
        keptWhenClosed(Outcome.Failed("no Herdr"), "no Herdr")

    @Test
    fun `a lost reply is in the queue when the app is opened, with its text and that it may have arrived`() =
        keptWhenClosed(Outcome.Lost("timeout"), "no answer (timeout)", mayHaveArrived = true)

    @Test
    fun `a lost reply fills in its card's answer box, marked, while the card is there`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1"))), 1))))
        process(FakeServer(Outcome.Lost("timeout"))) { inbox, presses ->
            presses.run(presses.accept(typed))
            val drafts = inbox.machines.value.single().drafts(card("w1").id)
            assertEquals(listOf(true), drafts.map { it.mayHaveArrived })
        }
    }

    @Test
    fun `a press that was done leaves nothing in the queue, and clears an earlier failure`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST, ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1"))), 1))))
        process(FakeServer(Outcome.Failed("no Herdr"))) { inbox, presses ->
            presses.run(presses.accept(typed))
            assertEquals(1, inbox.machines.value.single().unsent.size)
        }
        process(FakeServer(Outcome.Done(null))) { inbox, presses ->
            presses.run(presses.accept(typed))
            assertTrue(inbox.machines.value.single().unsent.isEmpty())
        }
        assertTrue(pressFolder.list()!!.isEmpty())
    }

    @Test
    fun `a press is sent once, though its answer is lost or Android ends the app and runs its job again`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        val lost = FakeServer(Outcome.Lost("timeout"))
        process(lost) { _, presses ->
            val id = presses.accept(typed)
            presses.run(id)
            presses.run(id)
        }
        assertEquals(1, lost.presses.size)

        // The app ends after the press was sent and before its answer.
        val ended = object : Server by lost {
            override suspend fun press(request: ActRequest): Outcome {
                lost.press(request)
                throw InterruptedException()
            }
        }
        lateinit var id: String
        process(ended) { _, presses ->
            id = presses.accept(typed)
            runCatching { presses.run(id) }
        }
        process(lost) { inbox, presses ->
            assertEquals(listOf(id), presses.waiting())
            presses.run(id)
            assertTrue(inbox.machines.value.single().unsent.any { it.reason!!.contains("Android stopped the app") })
        }
        assertEquals(2, lost.presses.size)
    }

    @Test
    fun `an event from a machine the app does not have changes nothing, and one from a machine it has is taken whatever its case`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        process(FakeServer(Outcome.Done(null))) { inbox, _ ->
            inbox.snooze(HOST, card("w1"), millis = 60_000, time = 5)
            take(inbox, event(Event.CARD, card("w2")).copy(machine = "other.ts.net"))
            assertTrue(showing().isEmpty())
            assertEquals(1, inbox.machines.value.single().snoozes.size)

            take(inbox, event(Event.CARD, card("w2")).copy(machine = HOST.uppercase()))
            assertEquals(card("w2").id, shown().card.id)
            assertTrue(inbox.machines.value.single().snoozes.isEmpty())
        }
    }

    @Test
    fun `a snooze whose time is up notifies without the network, also for a card that never had a notification`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        val offline = object : Server by FakeServer(Outcome.Done(null)) {
            override suspend fun cards(fresh: Boolean): ItemList = throw IOException("no network")
        }
        process(offline) { inbox, _ ->
            inbox.snooze(HOST, card("w1"), millis = 0, time = 5)
            delay(1)
            snoozeUp(HOST, card("w1").id, inbox, notifications)
            assertEquals(card("w1").id, shown().card.id)
            assertEquals(5L, shown().time)
            assertFalse(silent(showing().getValue("101-5")))
            assertTrue(inbox.machines.value.single().snoozes.isEmpty())
        }
    }

    @Test
    fun `a snooze whose time is up with the app in front puts its card back in the queue and posts none`() = inFront { inbox, server ->
        server.cards = { ItemList(PROTOCOL_VERSION, "dev", items = listOf(card("w1")), observedAtMs = 5) }
        inbox.refresh()
        inbox.machines.first { it.single().items.isNotEmpty() }
        inbox.snooze(HOST, card("w1"), millis = 50)
        assertTrue(inbox.machines.value.single().shown(System.currentTimeMillis()).isEmpty())
        delay(60)
        snoozeUp(HOST, card("w1").id, inbox, notifications)
        assertTrue(showing().isEmpty())
        assertEquals(listOf(card("w1").id), inbox.machines.value.single().shown(System.currentTimeMillis()).map { it.id })
    }

    /** What the operator knows of, by agent, for notifications that [knowing] makes. */
    private val aware = mutableMapOf<String, String>()
    private val alerts = mutableListOf<String>()

    /** Notifications that ask [aware] whether the operator knows of a card's request, and keep each one that alerts there. */
    private fun knowing() {
        notifications = Notifications(
            context, settings = { settings }, now = { clock }, quietUntil = { quietUntil() }, wakeAt = { wakes += it },
            knows = { _, c -> c.request != null && aware[c.agent.key] == c.request },
            alerted = { _, c -> alerts += c.id; c.request?.let { aware[c.agent.key] = it } },
        )
    }

    @Test
    fun `a repeat of a request already alerted for posts silently, whatever came between`() {
        knowing()
        cardEvent(card("w1", request = "w1"))
        assertTrue(sounds(showing().getValue("101-5")))
        assertEquals(listOf(card("w1", request = "w1").id), alerts)
        // Its own turn: the notification goes, as today.
        apply(event(Event.GONE, agent = "101-5"))
        assertTrue(showing().isEmpty())
        cardEvent(card("w3", request = "w1"))
        assertEquals(card("w3", request = "w1").id, shown().card.id)
        assertEquals("cards-silent", showing().getValue("101-5").channelId)
        assertFalse(sounds(showing().getValue("101-5")))
        // A prompt between alerts, and leaves the request known.
        cardEvent(blocked("4"))
        assertTrue(sounds(showing().getValue("101-5")))
        cardEvent(card("w5", request = "w1"))
        assertFalse(sounds(showing().getValue("101-5")))
    }

    @Test
    fun `a request never alerted for alerts, also when its first card was missed`() {
        knowing()
        cardEvent(card("w4", request = "w3"))
        assertTrue(sounds(showing().getValue("101-5")))
        cardEvent(card("w5", request = "w5"))
        assertTrue(sounds(showing().getValue("101-5")))
    }

    @Test
    fun `a quiet card's request still owes its sound, and its repeat owes it too, until the quiet ends`() {
        knowing()
        quietUntil = { 50_000 }
        cardEvent(card("w1", request = "w1"))
        assertTrue(shown().quiet)
        assertEquals(emptyList<String>(), alerts)
        cardEvent(card("w2", request = "w1"))
        assertTrue(shown().quiet)
        cardEvent(card("w1", agent = "102-5", request = "w1"))
        quietUntil = { null }
        notifications.settleQuiet()
        // Only the newest sounds, and both requests count as alerted for.
        assertEquals(mapOf("101-5" to "101-5:w1", "102-5" to "102-5:w1"), aware)
        cardEvent(card("w3", request = "w1"))
        assertFalse(sounds(showing().getValue("101-5")))
    }

    @Test
    fun `a press that did not go through alerts again for a card of its request, and one that did does not`() {
        knowing()
        for (outcome in listOf(Outcome.Stale, Outcome.Failed("no Herdr"), Outcome.Lost("timeout"))) {
            cardEvent(card("w1", request = "w1"))
            clock += 1000
            assertTrue(notifications.begin(shown(), shown().buttons.first()))
            // The touch clears what the operator knows.
            aware.clear()
            notifications.end(HOST, card("w1", request = "w1"), "Reply", outcome)
            assertTrue("$outcome", sounds(showing().getValue("101-5")))
            assertTrue("$outcome", shown().result!!.isNotEmpty())
            apply(event(Event.GONE, agent = "101-5"))
        }
        // A repeat that replaced the pressed card's notification alerts too, unless the operator knows of it again.
        cardEvent(card("w1", request = "w1"))
        cardEvent(card("w2", request = "w1"))
        assertFalse(sounds(showing().getValue("101-5")))
        notifications.end(HOST, card("w1", request = "w1"), "Reply", Outcome.Stale)
        assertFalse("known again by then", sounds(showing().getValue("101-5")))
        aware.clear()
        notifications.end(HOST, card("w1", request = "w1"), "Reply", Outcome.Stale)
        assertTrue(sounds(showing().getValue("101-5")))
        apply(event(Event.GONE, agent = "101-5"))

        cardEvent(card("w1", request = "w1"))
        clock += 1000
        notifications.begin(shown(), shown().buttons.first())
        aware.clear()
        notifications.end(HOST, card("w1", request = "w1"), "Reply", Outcome.Done(null))
        assertFalse(sounds(showing().getValue("101-5")))
    }

    /** Runs [body] with notifications that ask the app's inbox what the operator knows of, as the app makes them. */
    private fun wired(server: Server, body: suspend CoroutineScope.(Inbox, NotificationPresses) -> Unit) = process(server) { inbox, presses ->
        notifications = Notifications(context, settings = { settings }, now = { clock }, quietUntil = { quietUntil() }, wakeAt = { wakes += it }, knows = inbox::knows, alerted = inbox::know)
        body(inbox, NotificationPresses(pressFolder, inbox, notifications))
    }

    @Test
    fun `what the operator knows of outlives the app`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            assertTrue(sounds(showing().getValue("101-5")))
            delay(100)
        }
        manager.cancelAll()
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w2", request = "w1")))
            assertFalse(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a notification's press keeps its request from alerting while it runs, and one refused alerts it again`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Stale)) { inbox, presses ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            clock += 1000
            val press = NotificationPress(HOST, card("w1", request = "w1"), "q", reply, "Reply", "Drop it")
            inbox.touched(HOST, press.card)
            inbox.running(HOST, press.card)
            take(inbox, event(Event.CARD, card("w2", request = "w1")))
            assertFalse("a repeat while the press runs", sounds(showing().getValue("101-5")))
            presses.run(presses.accept(press))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `Merge on a notification says what came of it, and its request alerts when it is back`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            inbox.touched(HOST, card("w1", request = "w1"))
            inbox.ended(NotificationPress(HOST, card("w1", request = "w1"), "m", Action("merge", "Merge", "effect"), "Merge"), Outcome.Done("Merged into main."))
            assertEquals(listOf("Merged into main."), inbox.machines.value.single().said.map { it.text })
            assertEquals("saved at once", inbox.machines.value.single().said, Store(inboxFile).load().machines.single().said)
            take(inbox, event(Event.CARD, card("w2", request = "w1")))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a snooze of a request whose time is up while its agent has no card posts nothing, and its next card alerts`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            inbox.snooze(HOST, card("w1", request = "w1"), millis = 0, time = time)
            notifications.remove(HOST, card("w1", request = "w1").id)
            take(inbox, event(Event.GONE, agent = "101-5"))
            assertEquals(1, inbox.machines.value.single().snoozes.size)
            delay(1)
            snoozeUp(HOST, card("w1", request = "w1").id, inbox, notifications)
            assertTrue(showing().isEmpty())
            take(inbox, event(Event.CARD, card("w2", request = "w1")))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a snooze of a request whose time is up with its card there alerts`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            inbox.snooze(HOST, card("w1", request = "w1"), millis = 0, time = time)
            notifications.remove(HOST, card("w1", request = "w1").id)
            take(inbox, event(Event.CARD, card("w2", request = "w1")))
            assertTrue("the snooze holds the repeat", showing().isEmpty())
            delay(1)
            snoozeUp(HOST, card("w1", request = "w1").id, inbox, notifications)
            assertEquals(card("w2", request = "w1").id, shown().card.id)
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a notification's press that could not be kept alerts its request again`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            // As the receiver does when the press can't be kept: touched, and never running.
            inbox.touched(HOST, card("w1", request = "w1"))
            notifications.end(HOST, card("w1", request = "w1"), "Reply", Outcome.Failed("could not keep the press: disk full"))
            assertTrue(sounds(showing().getValue("101-5")))
        }
    }

    @Test
    fun `a snooze of a request whose time is up while its agent shows a status card posts nothing over it`() {
        Store(inboxFile).save(Saved(listOf(SavedMachine(HOST))))
        wired(FakeServer(Outcome.Done(null))) { inbox, _ ->
            take(inbox, event(Event.CARD, card("w1", request = "w1")))
            inbox.snooze(HOST, card("w1", request = "w1"), millis = 0, time = time)
            notifications.remove(HOST, card("w1", request = "w1").id)
            // The gone before it was replaced on the way, so the prompt's card comes alone.
            take(inbox, event(Event.CARD, blocked("3")))
            assertEquals(1, inbox.machines.value.single().snoozes.size)
            delay(1)
            snoozeUp(HOST, card("w1", request = "w1").id, inbox, notifications)
            assertEquals(blocked("3").id, shown().card.id)
        }
    }

    // Everything below starts from what 6.3.0 wrote: the text of its file and
    // of its notifications, and the names it gave.

    /** A card of 6.3.0 as it wrote it: turn [turn] of terminal t1's process 7, of the request of turn 5. */
    private fun card6(turn: Int) = """{"id":"t1:7:w$turn:turn","agent":{"address":"t1","where":"orchard / 1","title":"orchard","harness":"claude-code","status":"idle","pid":7,"turn":31},""" +
        """"asks":[{"key":"q","kind":"question","text":"Keep the old flag?","actions":[]}],"actions":[{"id":"reply","label":"Reply","kind":"effect","input":"answers"},{"id":"dismiss","label":"Dismiss","kind":"effect"}],""" +
        """"source":"label","request":"t1:7:w5","digest":"5d1e7c42"}"""

    /** The same agent's card since: turn [turn], of the request of turn 5 as it was carried over, or of [request]. */
    private fun card7(turn: Int, request: Int = 5) = Item(
        "7-900:w$turn:turn",
        Agent("7-900", "orchard", "claude-code", "idle", 7, 31, integration = "herdr", address = "t1", where = "orchard / 1"),
        listOf(Ask("q", "question", "Keep the old flag?", actions = emptyList())), listOf(reply, dismiss), "report",
        request = "7-900:w$request", digest = "5d1e7c42",
        former = Former("t1:7:w$turn:turn", "t1", "t1:7:w5").takeIf { request == 5 },
    )

    /** Has the notification of [card6] show, as 6.3.0 posted it at [time]. */
    private fun posted6(turn: Int, time: Long = 100, quiet: Boolean = false) {
        val shown = """{"host":"$HOST","card":${card6(turn)},"time":$time,"posted":$time,"quiet":$quiet}"""
        manager.notify("$HOST t1", 0, Notification.Builder(context, CHANNEL).setSmallIcon(R.drawable.notification).addExtras(android.os.Bundle().apply { putString("app.dnbg.crook.shown", shown) }).build())
    }

    /** An inbox that starts from a file of 6.3.0 with [fields] of the machine, and the notifications that go by it. */
    private fun upgraded(fields: String, body: suspend (Inbox) -> Unit) = runBlocking {
        folder.root.resolve("inbox.json").writeText(
            """{"machines":[{"host":"$HOST","cards":${kotlinx.serialization.json.JsonPrimitive("""{"protocolVersion":6,"crookVersion":"6.3.0","items":[${card6(5)}]}""")},"readAt":90,$fields}]}""",
        )
        val running = Job(coroutineContext[Job])
        val inbox = Inbox(Store(folder.root.resolve("inbox.json")), CoroutineScope(coroutineContext + running), now = { clock }) { throw IOException("off") }
        notifications = Notifications(context, settings = { settings }, now = { clock }, quietUntil = { quietUntil() }, wakeAt = { wakes += it }, knows = inbox::knows, alerted = inbox::know)
        body(inbox)
        running.cancelAndJoin()
    }

    private val known6 = """"aware":{"t1":"t1:7:w5"}"""
    private fun snoozed6(until: Long) = """"snoozes":[{"id":"t1:7:w5:turn","agent":"t1","blocked":false,"until":$until,"card":${card6(5)},"time":100,"request":"t1:7:w5"}]"""

    @Test
    fun `a notification of 6_3_0 moves to its agent's name without a sound, for the same card and for a repeat of it`() {
        for (turn in listOf(5, 6)) upgraded(known6) { inbox ->
            manager.cancelAll()
            posted6(5)
            receive(event(Event.CARD, card7(turn)), inbox, notifications, CoroutineScope(coroutineContext()))
            assertEquals(setOf("7-900"), showing().keys)
            assertEquals(card7(turn).id, shown("7-900").card.id)
            assertFalse(sounds(showing().getValue("7-900")))
            // What the operator has not answered goes on as one request, and a new one alerts.
            receive(event(Event.CARD, card7(7)), inbox, notifications, CoroutineScope(coroutineContext()))
            assertFalse(sounds(showing().getValue("7-900")))
            receive(event(Event.CARD, card7(8, request = 8)), inbox, notifications, CoroutineScope(coroutineContext()))
            assertTrue(sounds(showing().getValue("7-900")))
        }
    }

    @Test
    fun `a notification of 6_3_0 that was dismissed on the phone does not alert again`() = upgraded(known6) { inbox ->
        receive(event(Event.CARD, card7(6)), inbox, notifications, CoroutineScope(coroutineContext()))
        assertFalse(sounds(showing().getValue("7-900")))
    }

    @Test
    fun `the sound a notification of 6_3_0 owes is still owed under its agent's name`() = upgraded(""""aware":{}""") { inbox ->
        posted6(5, quiet = true)
        receive(event(Event.CARD, card7(5)), inbox, notifications, CoroutineScope(coroutineContext()))
        assertTrue(shown("7-900").quiet)
        assertFalse(sounds(showing().getValue("7-900")))
        notifications.settleQuiet()
        assertTrue(sounds(showing().getValue("7-900")))
    }

    @Test
    fun `the card of a report that 6_3_0 refused keeps its snooze and its notification, whatever 6_3_0 said of it`() {
        fun old(json: String) = json.replace("t1:7:w5:turn", "t1:7:31:stopped-0123abcd").replace(""","request":"t1:7:w5","digest":"5d1e7c42"""", "").replace(""","request":"t1:7:w5"""", "")
        val refused = card7(5).copy(
            id = "7-900:31:stopped-ee7d93c7", asks = listOf(Ask("stopped-ee7d93c7", "stopped", "Its report is not valid", actions = emptyList())),
            source = "status", request = null, digest = null, former = Former("t1:7:31:stopped-", "t1"),
        )
        upgraded(old(snoozed6(50_000))) { inbox ->
            receive(event(Event.CARD, refused), inbox, notifications, CoroutineScope(coroutineContext()))
            assertEquals(emptySet<String>(), showing().keys)
            assertEquals(refused.id, inbox.machines.value.single().snoozes.single().id)
        }
        val shown = old("""{"host":"$HOST","card":${card6(5)},"time":100,"posted":100,"quiet":false}""")
        manager.notify("$HOST t1", 0, Notification.Builder(context, CHANNEL).setSmallIcon(R.drawable.notification).addExtras(android.os.Bundle().apply { putString("app.dnbg.crook.shown", shown) }).build())
        cardEvent(refused, at = 200)
        assertEquals(refused.id, shown("7-900").card.id)
        assertFalse(sounds(showing().getValue("7-900")))
    }

    @Test
    fun `an event that names the agents alone leaves what is held under a name of 6_3_0`() = upgraded(snoozed6(50_000)) { inbox ->
        posted6(5)
        receive(event(Event.CURRENT, agents = listOf("9-1")), inbox, notifications, CoroutineScope(coroutineContext()))
        assertEquals(setOf("t1"), showing().keys)
        assertEquals(1, inbox.machines.value.single().snoozes.size)
    }

    @Test
    fun `a list takes away the notification of 6_3_0 whether or not its agent has a card, and an event moves it`() {
        posted6(5)
        cardEvent(card7(5), at = 150)
        assertEquals(setOf("7-900"), showing().keys)
        assertFalse(sounds(showing().getValue("7-900")))
        manager.cancelAll()
        posted6(5)
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", listOf(card7(5)), observedAtMs = 200))
        assertEquals(emptySet<String>(), showing().keys)
        posted6(5)
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", emptyList(), observedAtMs = 200))
        assertEquals(emptySet<String>(), showing().keys)
        // An earlier process of the terminal is another agent.
        posted6(5)
        val other = card7(5).let { it.copy(id = "8-900:w5:turn", agent = it.agent.copy(name = "8-900", pid = 8), former = Former("t1:8:w5:turn", "t1")) }
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", listOf(other), observedAtMs = 200))
        assertEquals(emptySet<String>(), showing().keys)
    }

    @Test
    fun `a list that is not whole takes away no notification of an agent it leaves out`() {
        cardEvent(card("w1"), at = 100)
        cardEvent(card("w1", agent = "102-5"), at = 100)
        val unreadable = listOf(Unreadable("herdr", "Herdr", "no Herdr is running"))
        notifications.listed(HOST, ItemList(PROTOCOL_VERSION, "dev", listOf(card("w2")), observedAtMs = 200, unreadable = unreadable))
        assertEquals(setOf("102-5"), showing().keys)
    }

    @Test
    fun `a snooze of 6_3_0 holds its card's repeats under the agent's name until its time, also asked for by its old name`() = upgraded(snoozed6(50_000)) { inbox ->
        posted6(5)
        notifications.remove(HOST, "t1:7:w5:turn")
        receive(event(Event.CARD, card7(6)), inbox, notifications, CoroutineScope(coroutineContext()))
        assertEquals(emptySet<String>(), showing().keys)
        val snooze = inbox.machines.value.single().snoozes.single()
        assertEquals(listOf("7-900:w5:turn", "7-900", "7-900:w5", 50_000L), listOf(snooze.id, snooze.agent, snooze.request, snooze.until))
        assertEquals(card7(6), snooze.card)

        clock = 50_000
        // The work that 6.3.0 left to run then names the card as it did.
        snoozeUp(HOST, "t1:7:w5:turn", inbox, notifications)
        assertEquals(card7(6).id, shown("7-900").card.id)
        assertTrue(sounds(showing().getValue("7-900")))
        assertEquals(emptyList<Snooze>(), inbox.machines.value.single().snoozes)
    }

    @Test
    fun `a new request ends a snooze of 6_3_0, and an earlier process's ends with the first card`() {
        upgraded(snoozed6(50_000)) { inbox ->
            receive(event(Event.CARD, card7(5)), inbox, notifications, CoroutineScope(coroutineContext()))
            receive(event(Event.CARD, card7(8, request = 8)), inbox, notifications, CoroutineScope(coroutineContext()))
            assertEquals(emptyList<Snooze>(), inbox.machines.value.single().snoozes)
        }
        upgraded(snoozed6(50_000)) { inbox ->
            val other = card7(5).let { it.copy(id = "8-900:w5:turn", request = "8-900:w5", agent = it.agent.copy(name = "8-900", pid = 8), former = Former("t1:8:w5:turn", "t1", "t1:8:w5")) }
            receive(event(Event.CARD, other), inbox, notifications, CoroutineScope(coroutineContext()))
            assertEquals(emptyList<Snooze>(), inbox.machines.value.single().snoozes)
            assertTrue(sounds(showing().getValue("8-900")))
        }
    }

    private suspend fun coroutineContext() = kotlin.coroutines.coroutineContext
}
