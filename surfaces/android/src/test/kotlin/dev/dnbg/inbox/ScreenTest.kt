package dev.dnbg.inbox

import android.content.ComponentName
import android.content.Intent
import android.content.IntentFilter
import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.click
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipeUp
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.shadows.ShadowToast

@RunWith(RobolectricTestRunner::class)
@Config(qualifiers = "w411dp-h4000dp")
class ScreenTest {
    @get:Rule
    val screen = createAndroidComposeRule<ComponentActivity>()

    private var machines by mutableStateOf(emptyList<Machine>())
    private val presses = mutableListOf<List<String?>>()
    private val drafts = mutableListOf<Pair<String, String>>()

    /** Shows one card of an example, alone on its machine. */
    private fun show(example: String, card: String, change: (Machine) -> Machine = { it }): Item {
        val item = Examples.list(example).item(card)
        machines = listOf(change(Machine("enoki.ts.net", ItemList(items = listOf(item)), readAt = 1, link = Link.Reachable)))
        screen.setContent {
            InboxTheme {
                InboxScreen(
                    machines,
                    onAdd = { machines = machines + Machine(it) },
                    onRemove = { host -> machines = machines.filter { it.host != host } },
                    onPress = { host, item, action, input -> presses += listOf(host, item.id, action.id, input) },
                    onDraft = { _, _, action, text -> drafts += action.id to text },
                    onDismiss = { _, unsent -> machines = machines.map { it.copy(unsent = it.unsent - unsent) } },
                )
            }
        }
        settle()
        return item
    }

    /** Waits until no card ignores presses for having just moved. */
    private fun settle() = screen.mainClock.advanceTimeBy(600)

    /** Shows two cards of one agent, the second below the first, and returns them. */
    private fun showTwo(): Pair<Item, Item> {
        val first = show("item-list.json", "old-flag")
        val second = first.copy(
            id = first.id + "-2",
            ask = first.ask.copy(text = "The second question", options = emptyList()),
            actions = first.actions.map { if (it.id == "dismiss") it.copy(label = "Dismiss 2") else it },
        )
        list(first, second)
        settle()
        return first to second
    }

    /** Shows more agents than a phone's screen holds, each with one card whose Dismiss is named after it, and returns their cards. */
    private fun showMany(): List<Item> {
        val first = show("item-list.json", "old-flag")
        val items = (1..8).map { n ->
            first.copy(
                id = "many-$n",
                agent = first.agent.copy(address = "many-$n"),
                actions = first.actions.map { if (it.id == "dismiss") it.copy(label = "Dismiss $n") else it },
            )
        }
        list(*items.toTypedArray())
        settle()
        return items
    }

    private fun list(vararg items: Item) {
        machines = listOf(machines.first().copy(list = ItemList(items = items.toList()))) + machines.drop(1)
        screen.waitForIdle()
    }

    /** Presses Dismiss on the second card at once, then after it settled, and returns which presses got through. */
    private fun pressesOfSecond(): List<Boolean> {
        val before = presses.size
        screen.onNodeWithContentDescription("Dismiss 2").performClick()
        val atOnce = presses.size > before
        settle()
        val between = presses.size
        screen.onNodeWithContentDescription("Dismiss 2").performClick()
        return listOf(atOnce, presses.size > between)
    }

    private fun click(label: String) = screen.onNodeWithText(label).performClick()

    @Test
    fun `a card shows its text, options, command, subject and facts`() {
        show("item-list.merge.json", "92cb8ccc")
        for (text in listOf(
            "plugins", "tab 2 · enoki", "Cache the session lookup", "acme/api #572 · closes #569",
            "gh pr merge 572 --repo acme/api --squash --delete-branch --auto", "approved", "+48 -12",
        )) screen.onNodeWithText(text).assertIsDisplayed()
        screen.onNodeWithText("merge https://github.com/acme/api/pull/572", substring = true).assertIsDisplayed()
    }

    @Test
    fun `a question shows its options`() {
        show("item-list.json", "old-flag")
        screen.onNodeWithText("Keep it").assertIsDisplayed()
        screen.onNodeWithText("Drop it").assertIsDisplayed()
    }

    @Test
    fun `every button of a card is drawn whole, however many rows they take`() {
        val item = show("item-list.json", "old-flag")
        val labels = listOf("Red, because it stands out", "Blue, because it is calm", "Green, because it is natural", "Yellow, because it is bright")
        val options = labels.mapIndexed { i, label -> Action("option-${i + 1}-d1", label, "effect", "item") }
        machines = machines.map { it.copy(list = ItemList(items = listOf(item.copy(actions = options + item.actions)))) }
        for (label in labels + "Reply") {
            val button = screen.onNodeWithText(label).assertIsDisplayed().fetchSemanticsNode()
            assertEquals(label, button.size.height.toFloat(), button.boundsInRoot.height, 1f)
        }
    }

    @Test
    fun `Snooze and Dismiss are in the card's top-right corner`() {
        show("item-list.merge.json", "92cb8ccc")
        fun bounds(of: SemanticsNodeInteraction) = of.fetchSemanticsNode().boundsInRoot
        val title = bounds(screen.onNodeWithText("Cache the session lookup"))
        val snooze = bounds(screen.onNodeWithContentDescription("Snooze"))
        val dismiss = bounds(screen.onNodeWithContentDescription("Dismiss"))
        assertTrue(title.right <= snooze.left && snooze.right <= dismiss.left)
        assertTrue(snooze.top <= title.top && dismiss.top <= title.top)
    }

    @Test
    fun `an effect with no input is pressed at once`() {
        val item = show("item-list.merge.json", "92cb8ccc")
        click("Merge")
        screen.onNodeWithContentDescription("Dismiss").performClick()
        assertEquals(listOf(listOf("enoki.ts.net", item.id, "merge", null), listOf("enoki.ts.net", item.id, "dismiss", null)), presses)
    }

    @Test
    fun `Reply asks for text first`() {
        val item = show("item-list.json", "old-flag")
        click("Reply")
        assertTrue(presses.isEmpty())
        screen.onNodeWithText("Send").assertIsNotEnabled()
        screen.onNode(hasText("Reply") and hasSetTextAction()).performTextInput("Drop it")
        click("Send")
        assertEquals(listOf(listOf("enoki.ts.net", item.id, "reply", "Drop it")), presses)
        screen.onNodeWithText("Send").assertDoesNotExist()
    }

    @Test
    fun `a snooze offers its lengths`() {
        val item = show("item-list.json", "old-flag")
        screen.onNodeWithContentDescription("Snooze").performClick()
        assertTrue(presses.isEmpty())
        screen.onNodeWithText("15m").assertIsDisplayed()
        screen.onNodeWithText("1h").assertIsDisplayed()
        click("4h")
        click("Snooze agent")
        click("15m")
        assertEquals(
            listOf(listOf("enoki.ts.net", item.id, "snooze", "4h"), listOf("enoki.ts.net", item.id, "snooze-agent", "15m")),
            presses,
        )
    }

    @Test
    fun `the subject's reference opens it`() {
        show("item-list.json", "90aecfa2")
        click("acme/api #570")
        val sent = shadowOf(screen.activity).nextStartedActivity
        assertEquals(Intent.ACTION_VIEW, sent.action)
        assertEquals("https://github.com/acme/api/pull/570", sent.dataString)
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `Jump opens the Herdr app and says which agent to look for`() {
        val packages = shadowOf(screen.activity.packageManager)
        val launcher = ComponentName("dev.herdr.app", "dev.herdr.app.Main")
        packages.addActivityIfNotPresent(launcher)
        packages.addIntentFilterForActivity(launcher, IntentFilter(Intent.ACTION_MAIN).apply { addCategory(Intent.CATEGORY_LAUNCHER) })
        show("item-list.json", "old-flag")
        click("Jump")
        assertEquals(launcher, shadowOf(screen.activity).nextStartedActivity.component)
        assertEquals("Look for dnbg-plugins issue 214\nherdr & dnbg-plugins / 1 · enoki", ShadowToast.getTextOfLatestToast())
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `Jump says when the Herdr app is not installed`() {
        show("item-list.json", "old-flag")
        click("Jump")
        assertNull(shadowOf(screen.activity).nextStartedActivity)
        assertEquals("The Herdr app is not installed on this phone", ShadowToast.getTextOfLatestToast())
    }

    @Test
    fun `each result shows on its card`() {
        val item = show("item-list.json", "old-flag")
        fun shows(outcome: Outcome?, settled: Boolean, text: String) {
            val press = Press(1, item, item.action("reply"), "Drop it", outcome, settled)
            machines = machines.map { it.copy(presses = mapOf(press.shownOn to press)) }
            screen.onNodeWithText(text, substring = true).assertIsDisplayed()
        }
        shows(null, false, "Reply: running…")
        screen.onNodeWithText("Reply").assertIsNotEnabled()
        shows(Outcome.Done(null), true, "Reply: done")
        screen.onNodeWithText("Reply").assertIsEnabled()
        shows(Outcome.Done("Merged."), true, "Merged.")
        shows(Outcome.Stale, true, "nothing was done")
        shows(Outcome.Failed("reply needs --text"), true, "reply needs --text")
        shows(Outcome.Lost("timeout"), false, "no answer (timeout). Checking")
        shows(Outcome.Lost("timeout"), true, "The card is still here")
    }

    @Test
    fun `a reply whose answer was lost can be sent again without typing it again`() {
        val item = show("item-list.json", "old-flag")
        val press = Press(1, item, item.action("reply"), "Drop it", Outcome.Lost("timeout"), settled = true)
        machines = machines.map { it.copy(presses = mapOf(press.shownOn to press)) }
        click("Reply")
        screen.onNode(hasText("Drop it") and hasSetTextAction()).assertIsDisplayed()
    }

    @Test
    fun `what is typed is a draft, until Cancel drops it`() {
        show("item-list.json", "old-flag")
        click("Reply")
        screen.onNode(hasSetTextAction()).performTextInput("Drop it")
        click("Cancel")
        assertEquals(listOf("reply" to "Drop it", "reply" to ""), drafts)
    }

    @Test
    fun `a draft's input is open with its text after a restart`() {
        show("item-list.json", "old-flag") { it.copy(unsent = listOf(Unsent(1, "agent", "reply", "Reply", "Drop it, bec", on = it.items.single().id))) }
        screen.onNode(hasText("Drop it, bec") and hasSetTextAction()).assertIsDisplayed()
    }

    @Test
    fun `what was not sent shows at the top with its text until dismissed`() {
        show("item-list.json", "old-flag") { it.copy(unsent = listOf(Unsent(1, "plugins", "reply", "Reply", "Drop the flag, please", "nothing was done"))) }
        fun top(text: String) = screen.onNodeWithText(text).assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top
        assertTrue(top("plugins · enoki") < top("Reply: nothing was done"))
        assertTrue(top("Drop the flag, please") < top("Snooze agent"))
        screen.onAllNodesWithContentDescription("Dismiss")[0].performClick()
        screen.onNodeWithText("Drop the flag, please").assertDoesNotExist()
        assertTrue(presses.isEmpty())
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a list at its top stays there when something is added above, and the buttons that moves ignore a press at first`() {
        val items = showMany()
        fun dismissAgain(number: Int): List<Boolean> = List(2) {
            val before = presses.size
            screen.onNodeWithContentDescription("Dismiss $number").performClick()
            val taken = presses.size > before
            settle()
            taken
        }
        fun added(text: String) {
            screen.onNodeWithText(text, substring = true).assertIsDisplayed()
            assertEquals(text, listOf(false, true), dismissAgain(1))
        }
        machines = machines.map { it.copy(unsent = listOf(Unsent(1, "plugins", "reply", "Reply", "Drop the flag, please"))) }
        added("Drop the flag, please")
        machines = machines.map { it.copy(unsent = emptyList()) } + Machine("cremini.ts.net", link = Link.Failed("timeout"))
        added("cremini: timeout")
        machines = machines.take(1)
        screen.waitForIdle()
        settle()
        list(items.first().copy(id = "new", agent = items.first().agent.copy(address = "new", title = "a new agent")), *items.toTypedArray())
        screen.onNodeWithText("a new agent").assertIsDisplayed()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a list that is scrolled stays where it is when something is added above`() {
        showMany()
        screen.onRoot().performTouchInput { swipeUp() }
        settle()
        fun places() = (1..8).map { n ->
            screen.onAllNodesWithContentDescription("Dismiss $n").fetchSemanticsNodes().map { it.boundsInRoot.top }
        }
        val before = places()
        machines = machines + Machine("cremini.ts.net", link = Link.Failed("timeout"))
        screen.waitForIdle()
        assertEquals(before, places())
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `the operator's own scrolling turns no press away`() {
        showMany()
        screen.onRoot().performTouchInput { swipeUp() }
        val height = screen.onRoot().fetchSemanticsNode().size.height
        val (shown, button) = (1..8).firstNotNullOf { n ->
            screen.onAllNodesWithContentDescription("Dismiss $n").fetchSemanticsNodes()
                .find { it.boundsInRoot.center.y in height * 0.2f..height * 0.9f }?.let { n to it.boundsInRoot.center }
        }
        assertTrue("scrolled", shown > 1)
        screen.onRoot().performTouchInput { click(button) }
        assertEquals(listOf("many-$shown"), presses.map { it[1] })
    }

    @Test
    fun `a machine that can't be reached shows why and when, with its buttons off`() {
        show("item-list.json", "old-flag") { it.copy(link = Link.Failed("Unable to resolve host")) }
        screen.onNodeWithText("enoki: Unable to resolve host · last read", substring = true).assertIsDisplayed()
        screen.onNodeWithText("As of", substring = true).assertIsDisplayed()
        for (label in listOf("Reply", "Jump", "Snooze agent")) screen.onNodeWithText(label).assertIsNotEnabled()
        screen.onNodeWithContentDescription("Dismiss").assertIsNotEnabled()
    }

    @Test
    fun `the subject's reference opens it when the machine can't be reached`() {
        show("item-list.json", "90aecfa2") { it.copy(link = Link.Failed("Unable to resolve host")) }
        click("acme/api #570")
        assertEquals("https://github.com/acme/api/pull/570", shadowOf(screen.activity).nextStartedActivity.dataString)
    }

    @Test
    fun `a card ignores a press just after a card above left, arrived or changed height`() {
        val (first, second) = showTwo()
        assertEquals("not moved", listOf(true, true), pressesOfSecond())
        list(second)
        assertEquals("left", listOf(false, true), pressesOfSecond())
        list(first, second)
        assertEquals("arrived", listOf(false, true), pressesOfSecond())
        list(first.copy(ask = first.ask.copy(options = first.ask.options + "Ask again later")), second)
        assertEquals("changed height", listOf(false, true), pressesOfSecond())
    }

    @Test
    fun `cards and an agent's buttons ignore a press just after a status line appeared or went`() {
        showTwo()
        fun pressesOfAgent(): List<Boolean> = List(2) {
            screen.onNodeWithText("Snooze agent").performClick()
            val taken = screen.onAllNodesWithText("Snooze agent for").fetchSemanticsNodes().isNotEmpty()
            if (taken) click("Cancel")
            settle()
            taken
        }
        machines = machines + Machine("cremini.ts.net", link = Link.Failed("timeout"))
        screen.waitForIdle()
        assertEquals(listOf(false, true), pressesOfAgent())
        machines = machines.take(1)
        screen.waitForIdle()
        assertEquals(listOf(false, true), pressesOfSecond())
    }

    @Test
    fun `a card that gains Merge where Reply was ignores a press there at first`() {
        val item = show("item-list.merge.json", "92cb8ccc")
        val notReady = item.copy(ask = item.ask.copy(command = null), actions = item.actions.filter { it.id != "merge" })
        // The same height, so that only the buttons change.
        val ready = notReady.copy(actions = item.actions)
        list(notReady)
        settle()
        val reply = screen.onNodeWithText("Reply").fetchSemanticsNode().boundsInRoot.center
        fun pressThere() = screen.onRoot().performTouchInput { click(reply) }
        list(ready)
        pressThere()
        click("Reply")
        assertEquals(emptyList<Any>(), presses)
        screen.onNodeWithText("Send").assertDoesNotExist()
        screen.onNodeWithContentDescription("Dismiss").performClick()
        assertEquals("a button that did not move", listOf("dismiss"), presses.map { it[2] })
        settle()
        pressThere()
        assertEquals(listOf("dismiss", "merge"), presses.map { it[2] })
    }

    @Test
    fun `the buttons a press opens work at once`() {
        show("item-list.json", "old-flag")
        screen.onNodeWithContentDescription("Snooze").performClick()
        click("1h")
        assertEquals(listOf("1h"), presses.map { it[3] })
    }

    @Test
    fun `a change below a card turns no press on it away`() {
        val (first, second) = showTwo()
        list(first, second, first.copy(id = first.id + "-3", ask = first.ask.copy(text = "A third question")))
        assertEquals(listOf(true, true), pressesOfSecond())
    }

    @Test
    fun `machines are added and removed`() {
        show("item-list.json", "old-flag")
        click("Machines")
        click("Remove")
        screen.onNodeWithText("Add").assertIsNotEnabled()
        screen.onNode(hasSetTextAction()).performTextInput("https://Cremini.ts.net:8738/")
        click("Add")
        assertEquals(listOf("cremini.ts.net"), machines.map { it.host })
    }
}
