package app.dnbg.crook

import android.content.ClipboardManager
import android.content.ComponentName
import android.content.Intent
import android.content.IntentFilter
import android.view.ViewGroup
import androidx.activity.ComponentActivity
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.semantics.SemanticsProperties
import androidx.compose.ui.test.SemanticsMatcher
import androidx.compose.ui.test.SemanticsNodeInteraction
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsNotSelected
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.assertIsSelected
import androidx.compose.ui.test.click
import androidx.compose.ui.test.hasAnyAncestor
import androidx.compose.ui.test.hasAnySibling
import androidx.compose.ui.test.hasScrollToIndexAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isDialog
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithTag
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.onRoot
import androidx.compose.ui.test.percentOffset
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.compose.ui.test.performScrollToIndex
import androidx.compose.ui.test.performSemanticsAction
import androidx.compose.ui.test.performTextInput
import androidx.compose.ui.test.performTextReplacement
import androidx.compose.ui.test.performTouchInput
import androidx.compose.ui.test.swipe
import androidx.compose.ui.test.swipeDown
import androidx.compose.ui.test.swipeUp
import androidx.core.graphics.Insets
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import kotlinx.coroutines.flow.receiveAsFlow
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.Shadows.shadowOf
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import org.robolectric.shadows.ShadowToast

@RunWith(RobolectricTestRunner::class)
@Config(qualifiers = "w411dp-h4000dp")
class ScreenTest {
    @get:Rule
    val screen = createAndroidComposeRule<ComponentActivity>()

    private var machines by mutableStateOf(emptyList<Machine>())
    private var settings by mutableStateOf(Settings())

    /** Each press: its card's id, its ask's key or null, its action, and its text or answers. */
    private val presses = mutableListOf<List<Any?>>()
    private val drafts = mutableListOf<Pair<String, String>>()
    private val fills = mutableListOf<List<Answer>>()
    private val snoozes = mutableListOf<Long>()
    private val retries = mutableListOf<String>()
    private val wakes = mutableListOf<String>()
    private val reactions = mutableListOf<String>()
    private val replaced = mutableListOf<Pair<String, String>>()

    /** Whether a snooze takes its card off, as the app's does, and a wake brings it back. */
    private var snoozing = false

    /** What a pull to refresh does, and the machines it returns once its reads have ended. */
    private var refreshing: () -> List<Machine> = { machines }

    private val handlers = Handlers(
        press = { _, item, ask, action, input -> presses += listOf(item.id, ask?.key, action.id, input.text ?: input.answers.ifEmpty { null }) },
        draft = { _, _, _, action, text -> drafts += action.id to text },
        fill = { _, _, _, answers -> fills += answers },
        snooze = { _, item, millis ->
            snoozes += millis
            if (snoozing) machines = machines.map { it.snooze(item, millis) }
        },
        dismiss = { _, unsent -> machines = machines.map { it.copy(unsent = it.unsent - unsent) } },
        dismissSaid = { _, said -> machines = machines.map { it.copy(said = it.said - said) } },
        react = { _, item, reaction ->
            reactions += reaction.id
            machines = machines.map { it.react(Reacting(reactions.size.toLong(), item, reaction, on = reaction.id !in it.reactions(item))) }
        },
        refresh = { refreshing() },
        retry = { retries += it },
        wake = { _, id ->
            wakes += id
            if (snoozing) machines = machines.map { m -> m.copy(snoozes = m.snoozes.filterNot { it.id == id }) }
        },
    )

    /** Shows the card of an example whose id ends in [key], alone on its machine. */
    private fun show(example: String, key: String, change: (Machine) -> Machine = { it }): Item {
        val item = Examples.list(example).item(key)
        machines = listOf(change(Machine("enoki.ts.net", ItemList(PROTOCOL_VERSION, "dev", items = listOf(item)), readAt = 1, link = Link.Reachable)))
        screen.setContent {
            InboxTheme {
                InboxScreen(
                    machines,
                    onAdd = { machines = machines + Machine(it) },
                    onRemove = { host -> machines = machines.filter { it.host != host } },
                    on = handlers,
                    assistants = noAssistants(),
                    onReplace = { host, to -> replaced += host to to },
                    now = { 0 },
                    settings = SettingsHandlers(settings, change = { settings = it(settings) }),
                    frontSince = frontSince,
                )
            }
        }
        settle()
        return item
    }

    /** Waits until no card ignores presses for having just moved. */
    private fun settle() = screen.mainClock.advanceTimeBy(600)

    /** [item] as another agent's, [n], with its Dismiss named after it. */
    private fun another(item: Item, n: Int, text: String = item.asks.last().text) = item.copy(
        id = "many-$n:1:1:turn",
        agent = item.agent.copy(name = "many-$n"),
        request = item.request?.let { "many-$n:1:w1" },
        asks = item.asks.dropLast(1) + item.asks.last().copy(text = text),
        actions = item.actions.map { if (it.id == "dismiss") it.copy(label = "Dismiss $n") else it },
    )

    /** Shows two agents' cards, the second below the first, and returns them. */
    private fun showTwo(): Pair<Item, Item> {
        val first = another(show("item-list.json", "turn"), 1)
        val second = another(first, 2, "The second question")
        list(first, second)
        closeSpaces()
        settle()
        return first to second
    }

    /** Shows more agents than a phone's screen holds, each with a card whose Dismiss is named after it, and returns them. */
    private fun showMany(): List<Item> {
        val first = show("item-list.json", "turn")
        val items = (1..8).map { another(first, it) }
        list(*items.toTypedArray())
        closeSpaces()
        settle()
        return items
    }

    /** Closes the spaces that cards which left have left, as coming back to the app does once each machine has been read. */
    private fun closeSpaces() {
        frontSince++
        machines = machines.map { it.copy(readAt = frontSince) }
        screen.waitForIdle()
    }

    private fun list(vararg items: Item) {
        machines = listOf(machines.first().copy(list = ItemList(PROTOCOL_VERSION, "dev", items = items.toList()))) + machines.drop(1)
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

    /** Opens the tab, or presses the icon, named [name]. */
    private fun icon(name: String) = screen.onNodeWithContentDescription(name).performClick()

    /** The answer boxes, in order. */
    private fun box(n: Int) = screen.onAllNodes(hasSetTextAction())[n]

    @Test
    fun `a card shows its agent, and its ask's text, command, subject and facts`() {
        show("item-list.merge.json", "w12:turn")
        for (text in listOf(
            "plugins", "tab 2 · ● enoki", "Cache the session lookup", "acme/api #572 · closes #569",
            "gh pr merge 572 --repo acme/api --squash --match-head-commit 3f1c2a9e8b7d6c5f4e3d2c1b0a9f8e7d6c5b4a39 --auto", "approved", "+48 -12",
        )) screen.onNodeWithText(text).assertIsDisplayed()
        screen.onNodeWithText("merge https://github.com/acme/api/pull/572", substring = true).assertIsDisplayed()
    }

    @Test
    fun `an ask's command copies whole, and its button says so`() {
        val item = show("item-list.merge.json", "w12:turn")
        icon("Copy the command")
        screen.onNodeWithContentDescription("Copied").assertIsDisplayed()
        val clip = screen.activity.getSystemService(ClipboardManager::class.java).primaryClip!!
        assertEquals(item.asks.single().command, clip.getItemAt(0).text.toString())
    }

    // With real fonts, since the stand-in's give the icon no steady width.
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test
    fun `a tap copies what an ask's text has in backticks, and opens its link`() {
        val item = show("item-list.merge.json", "w12:turn")
        fun tap(text: String, at: Float = 0.5f) {
            list(item.copy(asks = item.asks.map { it.copy(text = text) }))
            settle()
            screen.onNodeWithText(text).performTouchInput { click(percentOffset(at, 0.5f)) }
            screen.waitForIdle()
        }
        val clipboard = screen.activity.getSystemService(ClipboardManager::class.java)
        tap("plain, with no link")
        assertNull(clipboard.primaryClip)
        tap("`gh auth login --web`")
        assertEquals("gh auth login --web", clipboard.primaryClip!!.getItemAt(0).text.toString())
        // Its icon copies too.
        tap("`make test`", at = 0.8f)
        assertEquals("make test", clipboard.primaryClip!!.getItemAt(0).text.toString())
        // What a selection copies is the text as it was.
        tap("run ``a `b` c``, then `d` or `e``f`")
        tap("https://example.com/a.")
        val sent = shadowOf(screen.activity).nextStartedActivity
        assertEquals(Intent.ACTION_VIEW, sent.action)
        assertEquals("https://example.com/a", sent.dataString)
    }

    @Test
    fun `an ask that gains a command ignores a press on its copy button at first`() {
        val item = show("item-list.merge.json", "w12:turn")
        val clipboard = screen.activity.getSystemService(ClipboardManager::class.java)
        list(item.copy(asks = item.asks.map { it.copy(command = null) }))
        settle()
        screen.mainClock.autoAdvance = false
        list(item)
        screen.mainClock.advanceTimeBy(50)
        icon("Copy the command")
        assertNull(clipboard.primaryClip)
        screen.mainClock.autoAdvance = true
        settle()
        icon("Copy the command")
        assertEquals(item.asks.single().command, clipboard.primaryClip!!.getItemAt(0).text.toString())
    }

    @Test
    fun `an agent's card has every ask, numbered, each with its own buttons and answer box, and one Send`() {
        val item = show("item-list.json", "turn")
        for (text in listOf("1", "2", "Merge the PR", "Keep the old flag?", "Keep it", "Drop it", "Merge")) screen.onNodeWithText(text).assertIsDisplayed()
        assertEquals(2, screen.onAllNodes(hasSetTextAction()).fetchSemanticsNodes().size)
        assertEquals(1, screen.onAllNodesWithText("Send").fetchSemanticsNodes().size)
        screen.onNodeWithText("Snooze agent").assertDoesNotExist()
        click("Merge")
        assertEquals(listOf(listOf(item.id, "90aecfa2", "merge", null)), presses)
    }

    @Test
    fun `Send delivers every answer given, as one press, and none while none is given`() {
        val item = show("item-list.json", "turn")
        screen.onNodeWithText("Send").assertIsNotEnabled()
        box(1).performTextInput("Drop it")
        screen.onNodeWithText("Send").assertIsEnabled()
        box(0).performTextInput("Not yet")
        click("Send")
        assertEquals(listOf(listOf(item.id, null, "reply", listOf(Answer("90aecfa2", "Not yet"), Answer("old-flag", "Drop it")))), presses)
        assertEquals(listOf(Answer("old-flag", "Drop it")), fills.first())
    }

    @Test
    fun `a turn's question takes a choice or a text, and Send needs no other answer`() {
        val item = show("item-list.json", "turn")
        click("Keep it")
        screen.onNodeWithText("Keep it").assertIsSelected()
        box(1).performTextInput("Hide it")
        screen.onNodeWithText("Keep it").assertIsNotSelected()
        click("Drop it")
        click("Send")
        assertEquals(listOf(listOf(item.id, null, "reply", listOf(Answer("old-flag", options = listOf("Drop it"))))), presses)
    }

    @Test
    fun `a suggestion fills the box in place of a choice, and is sent as typed`() {
        show("item-list.suggestions.json", "decision")
        val item = Examples.list("item-list.suggestions.json").items.last().also { list(it) }
        closeSpaces()
        settle()
        val reply = "Neither, keep it in memory"
        fun suggestion() = screen.onNode(hasText(reply) and !hasSetTextAction())
        screen.onNodeWithText("Your assistant suggests").assertExists()
        click("Files")
        suggestion().performScrollTo().performClick()
        suggestion().assertIsSelected()
        screen.onNodeWithText("Files").assertIsNotSelected()
        assertEquals(emptyList<Any>(), presses)
        suggestion().performClick()
        suggestion().assertIsNotSelected()
        suggestion().performClick()
        click("Send")
        assertEquals(listOf(listOf(item.id, null, "reply", listOf(Answer("decision", reply)))), presses)
    }

    @Test
    fun `what is typed stays while the list changes`() {
        val item = show("item-list.json", "turn")
        box(1).performTextInput("Drop it")
        list(another(item, 3), item)
        screen.onNode(hasText("Drop it") and hasSetTextAction()).assertIsDisplayed()
    }

    @Test
    fun `a prompt's questions each take an option or a text, and Send waits for all of them`() {
        val item = show("item-list.prompt.json", "blocked-toolu_01Ji5ffsJxUe6PiJp8jKwGQg")
        val (colour, size) = item.asks.map { it.key }
        click("Large")
        screen.onNodeWithText("Large").assertIsSelected()
        screen.onNodeWithText("Send").assertIsNotEnabled()
        click("Red")
        box(0).performTextInput("Teal")
        screen.onNodeWithText("Red").assertIsNotSelected()
        click("Send")
        assertEquals(listOf(listOf(item.id, null, "answer", listOf(Answer(colour, "Teal"), Answer(size, options = listOf("Large"))))), presses)
        click("Small")
        box(1).performTextInput("Huge")
        screen.onNodeWithText("Small").assertIsNotSelected()
    }

    @Test
    fun `a question that takes several answers keeps each option chosen, and the text beside them`() {
        val item = show("item-list.several-answers.json", "blocked-toolu_01Vb7hYw2cQm9sKx4LrTnE5d")
        val (toppings, layout) = item.asks.map { it.key }
        for (text in listOf("Melted", "Two columns")) screen.onNodeWithText(text, substring = true).assertExists()
        click("Basil")
        click("Cheese")
        click("Olives")
        click("Olives")
        box(0).performTextInput("Capers")
        for (on in listOf("Cheese", "Basil")) screen.onNodeWithText(on).assertIsOn()
        screen.onNodeWithText("Olives").assertIsOff()
        click("Side by side")
        click("Stacked")
        screen.onNodeWithText("Side by side").assertIsNotSelected()
        click("Send")
        assertEquals(listOf(listOf(item.id, null, "answer", listOf(Answer(toppings, "Capers", listOf("Cheese", "Basil")), Answer(layout, options = listOf("Stacked"))))), presses)
    }

    @Test
    fun `a picker option's button shows what its author says of it`() {
        val picker = show("item-list.picker.json", "blocked-82893dd6")
        list(picker.copy(asks = picker.asks.map { a -> a.copy(actions = a.actions.map { if (it.label == "Apple") it.copy(description = "Crisp") else it }) }))
        settle()
        screen.onNodeWithText("Crisp", substring = true).assertExists()
    }

    @Test
    fun `Snooze and Dismiss are in the card's top-right corner, beside the agent`() {
        show("item-list.merge.json", "w12:turn")
        fun bounds(of: SemanticsNodeInteraction) = of.fetchSemanticsNode().boundsInRoot
        val agent = bounds(screen.onNodeWithText("plugins"))
        val title = bounds(screen.onNodeWithText("Cache the session lookup"))
        val snooze = bounds(screen.onNodeWithContentDescription("Snooze"))
        val dismiss = bounds(screen.onNodeWithContentDescription("Dismiss"))
        assertTrue(agent.right <= snooze.left && snooze.right <= dismiss.left)
        assertTrue(snooze.bottom <= title.top && dismiss.bottom <= title.top)
    }

    @Test
    fun `an effect with no input is pressed at once`() {
        val item = show("item-list.merge.json", "w12:turn")
        click("Merge")
        screen.onNodeWithContentDescription("Dismiss").performClick()
        assertEquals(listOf(listOf(item.id, "92cb8ccc", "merge", null), listOf(item.id, null, "dismiss", null)), presses)
    }

    @Test
    fun `Exit agent is pressed at once`() {
        val item = show("item-list.done.json", "w12:turn")
        click("Exit agent")
        assertEquals(listOf(listOf(item.id, null, "exit", null)), presses)
    }

    @Test
    fun `Close terminal is pressed once held down, before it is let go`() {
        val item = show("item-list.done.json", "w12:turn")
        val button = screen.onNodeWithText("Close terminal")
        button.performTouchInput { down(center); advanceEventTime(500); move() }
        assertEquals(emptyList<Any>(), presses)
        button.performTouchInput { advanceEventTime(200); move() }
        assertEquals(listOf(listOf(item.id, null, "close", null)), presses)
        button.performTouchInput { up() }
        assertEquals(1, presses.size)
        screen.onNode(isDialog()).assertDoesNotExist()
    }

    @Test
    fun `Close terminal let go too soon says to hold it, and presses nothing`() {
        show("item-list.done.json", "w12:turn")
        screen.mainClock.autoAdvance = false
        screen.onNodeWithText("Close terminal").performTouchInput { down(center); advanceEventTime(300); up() }
        screen.mainClock.advanceTimeBy(100)
        screen.onNodeWithText("Hold to close").assertExists()
        assertTrue(presses.isEmpty())
        screen.onNode(isDialog()).assertDoesNotExist()
        screen.mainClock.advanceTimeBy(2_000)
        screen.onNodeWithText("Hold to close").assertDoesNotExist()
        screen.mainClock.autoAdvance = true
    }

    @Test
    fun `sliding off Close terminal lets go of it`() {
        show("item-list.done.json", "w12:turn")
        screen.onNodeWithText("Close terminal").performTouchInput {
            down(center)
            advanceEventTime(200)
            moveTo(Offset(centerX, -300f))
            advanceEventTime(800)
            move()
            up()
        }
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `a press of Close terminal that can't be held asks first`() {
        val item = show("item-list.done.json", "w12:turn")
        fun activate() = screen.onNodeWithText("Close terminal").performSemanticsAction(SemanticsActions.OnClick)
        activate()
        screen.onNodeWithText("Close this agent's terminal?").assertIsDisplayed()
        click("Cancel")
        assertEquals(emptyList<Any>(), presses)
        activate()
        screen.onNode(hasText("Close terminal") and hasAnyAncestor(isDialog())).performClick()
        assertEquals(listOf(listOf(item.id, null, "close", null)), presses)
    }

    @Test
    fun `a picker's typed option asks for its text first`() {
        val item = show("item-list.picker.json", "blocked-82893dd6")
        screen.onNodeWithText("Send").assertDoesNotExist()
        click("Type something else")
        assertTrue(presses.isEmpty())
        screen.onNode(hasText("Type something else") and hasSetTextAction()).performTextInput("A pear")
        click("Send")
        assertEquals(listOf(listOf(item.id, "blocked-82893dd6", "option-4-bcf13969", "A pear")), presses)
        screen.onNodeWithText("Send").assertDoesNotExist()
    }

    @Test
    fun `Snooze offers its lengths, and is the app's own`() {
        show("item-list.json", "turn")
        screen.onNodeWithContentDescription("Snooze").performClick()
        screen.onNodeWithText("15 minutes").assertIsDisplayed()
        click("4 hours")
        assertEquals(listOf(240 * 60_000L), snoozes)
        assertTrue(presses.isEmpty())
    }

    private val offered = Examples.list("item-list.json").reactions

    @Test
    fun `reactions are set beside each other from a menu that stays open, and press nothing`() {
        show("item-list.json", "turn") { it.copy(list = it.list!!.copy(reactions = offered)) }
        fun dismiss() = screen.onNodeWithContentDescription("Dismiss").fetchSemanticsNode().boundsInRoot
        val before = dismiss()
        screen.onNodeWithContentDescription("More").performClick()
        click("Didn't need me")
        click("Needed more context")
        screen.onNodeWithText("Didn't need me").assertIsOn()
        screen.onNodeWithText("Needed more context").assertIsOn()
        click("Didn't need me")
        screen.onNodeWithText("Didn't need me").assertIsOff()
        assertEquals(listOf("unneeded", "context", "unneeded"), reactions)
        assertTrue(presses.isEmpty())
        assertEquals(before, dismiss())
    }

    @Test
    fun `Context shows the agent's whole message between the header and the asks, and is open again when it repeats its asks`() {
        val said = "Red is louder."
        val item = show("item-list.json", "turn") { m -> m.copy(list = m.list!!.copy(items = m.items.map { it.copy(context = said) })) }.copy(context = said)
        screen.onNodeWithText(said).assertDoesNotExist()
        icon("Context")
        screen.onNodeWithText(said).assertIsDisplayed()
        fun bounds(text: String) = screen.onNodeWithText(text).fetchSemanticsNode().boundsInRoot
        assertTrue(bounds(agentTitle(item.agent)).bottom <= bounds(said).top)
        assertTrue(bounds(said).bottom <= bounds(item.asks.first().text).top)
        list()
        list(item.copy(id = item.id.replace(":turn", "9:turn"), context = "Still louder."))
        settle()
        screen.onNodeWithText("Still louder.").assertIsDisplayed()
        icon("Hide the context")
        screen.onNodeWithText("Still louder.").assertDoesNotExist()
        assertTrue(presses.isEmpty())
        list(item.copy(context = null))
        settle()
        icon("Context: nothing to read")
        screen.onNodeWithText("can't tell", substring = true).assertIsDisplayed()
        list(item.copy(context = null, contextRead = true))
        screen.onNodeWithText("nothing more", substring = true).assertIsDisplayed()
    }

    // With real fonts, as for an ask's text.
    @GraphicsMode(GraphicsMode.Mode.NATIVE)
    @Test
    fun `Context is formatted, and a tap copies its code and opens its links`() {
        val said = "## Found\n**Two** ways:\n- `make a`\n\n```sh\nmake `b`\n  c\n```\n[the docs](https://example.com/docs)\n\n| A | B |\n|--|--|\n| 1 | 2 |"
        show("item-list.json", "turn") { m -> m.copy(list = m.list!!.copy(items = m.items.map { it.copy(context = said) })) }
        icon("Context")
        settle()
        for (text in listOf("Found", "Two ways:", "• ", "A   | B\n--- | ---\n1   | 2")) screen.onNodeWithText(text).performScrollTo().assertIsDisplayed()
        val clipboard = screen.activity.getSystemService(ClipboardManager::class.java)
        screen.onNodeWithContentDescription("Copy the code").performScrollTo()
        settle()
        icon("Copy the code")
        assertEquals("make `b`\n  c", clipboard.primaryClip!!.getItemAt(0).text.toString())
        screen.onNodeWithText("`make a`").performScrollTo()
        settle()
        screen.onNodeWithText("`make a`").performTouchInput { click(Offset(30f, height / 2f)) }
        screen.waitForIdle()
        assertEquals("make a", clipboard.primaryClip!!.getItemAt(0).text.toString())
        screen.onNodeWithText("the docs").performTouchInput { click(Offset(20f, height / 2f)) }
        screen.waitForIdle()
        assertEquals("https://example.com/docs", shadowOf(screen.activity).nextStartedActivity.dataString)
    }

    @Test
    fun `the menu has what crook read, also for a machine that takes no reactions`() {
        show("item-list.json", "turn") { m -> m.copy(list = m.list!!.copy(items = m.items.map { it.copy(report = Report("{}", state = "ended")) })) }
        icon("More")
        click("What crook read")
        screen.onNodeWithText("Agent's report").assertExists()
        icon("More")
        click("Hide what crook read")
        screen.onNodeWithText("Agent's report").assertDoesNotExist()
    }

    @Test
    fun `a card with no reactions to give and nothing that crook read has no menu`() {
        show("item-list.json", "turn") { m -> m.copy(list = m.list!!.copy(items = m.items.map { it.copy(report = null) })) }
        screen.onNodeWithContentDescription("More").assertDoesNotExist()
    }

    @Test
    fun `a reaction that was not kept is off again, and its card says why`() {
        show("item-list.json", "turn") {
            val reaction = Reacting(1, it.items.first(), offered[1], on = true)
            it.react(reaction).reacted(reaction, Outcome.Failed("no answer"))
        }
        assertTrue(machines.single().reactions(machines.single().items.first()).isEmpty())
        screen.onNodeWithText("Your reaction \"Needed more context\" was not kept: no answer").assertIsDisplayed()
    }

    @Test
    fun `a snoozed card waits folded at the bottom, and Wake brings it back`() {
        val item = Examples.list("item-list.json").item("turn")
        show("item-list.json", "turn") { it.copy(snoozes = listOf(Snooze(item.id, item.agent.key, blocked = false, until = 60_000, card = item))) }
        screen.onNodeWithText("Keep the old flag?", substring = true).assertDoesNotExist()
        screen.onNodeWithText(agentTitle(item.agent)).assertDoesNotExist()
        click("Snoozed")
        screen.onNodeWithText(agentTitle(item.agent)).assertIsDisplayed()
        screen.onNodeWithContentDescription("Jump").assertIsDisplayed()
        settle()
        screen.onNodeWithContentDescription("Wake").performClick()
        assertEquals(listOf(item.id), wakes)
    }

    /** Swipes the card whose agent is titled [title] across the screen, to the right, or else to the left. */
    private fun swipeCard(title: String, toRight: Boolean) {
        val y = screen.onNodeWithText(title).fetchSemanticsNode().boundsInRoot.center.y
        screen.onRoot().performTouchInput {
            val (from, to) = Offset(left + 40f, y) to Offset(right - 40f, y)
            if (toRight) swipe(from, to) else swipe(to, from)
        }
        screen.waitForIdle()
    }

    /** Lets the offer to undo a swipe end. */
    private fun offerEnds() {
        screen.mainClock.advanceTimeBy(10_000)
        screen.waitForIdle()
    }

    @Test
    fun `a right swipe snoozes for the set length, and a left one dismisses once the offer to undo ends`() {
        val item = show("item-list.json", "turn")
        val title = agentTitle(item.agent)
        swipeCard(title, toRight = true)
        assertEquals(listOf(20 * 60_000L), snoozes)
        screen.onNodeWithText("Snoozed for 20 minutes").assertIsDisplayed()
        offerEnds()
        settle()
        swipeCard(title, toRight = false)
        screen.onNodeWithText("Dismissed").assertIsDisplayed()
        screen.onNodeWithText(title).assertDoesNotExist()
        assertTrue(presses.isEmpty())
        offerEnds()
        assertEquals(listOf(listOf(item.id, null, "dismiss", null)), presses)
    }

    @Test
    fun `Undo brings a swiped card back, and an undone dismiss presses nothing`() {
        val item = show("item-list.json", "turn")
        val title = agentTitle(item.agent)
        swipeCard(title, toRight = false)
        click("Undo")
        screen.onNodeWithText(title).assertIsDisplayed()
        offerEnds()
        assertTrue(presses.isEmpty())
        settle()
        swipeCard(title, toRight = true)
        click("Undo")
        assertEquals(listOf(item.id), wakes)
    }

    @Test
    fun `a held dismiss on a card whose Dismiss went off meanwhile snoozes it until it changes and presses nothing`() {
        val item = show("item-list.json", "turn")
        swipeCard(agentTitle(item.agent), toRight = false)
        machines = machines.map { it.copy(link = Link.Failed("Unable to resolve host")) }
        offerEnds()
        assertEquals(listOf(UNTIL_CHANGED), snoozes)
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `a dismiss swipe on a card with no Dismiss snoozes it until it changes and presses nothing`() {
        val item = show("item-list.json", "blocked-b8140e27")
        swipeCard(agentTitle(item.agent), toRight = false)
        screen.onNodeWithText("Can't be dismissed now, so snoozed until it changes").assertIsDisplayed()
        offerEnds()
        assertEquals(listOf(UNTIL_CHANGED), snoozes)
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `a dismiss swipe on a card whose buttons are off snoozes it until it changes and presses nothing`() {
        val item = show("item-list.json", "turn") { it.copy(link = Link.Failed("Unable to resolve host")) }
        swipeCard(agentTitle(item.agent), toRight = false)
        offerEnds()
        assertEquals(listOf(UNTIL_CHANGED), snoozes)
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `the settings say what each swipe does and how long a snooze lasts`() {
        settings = Settings(swipeRight = Swipe.NONE, swipeLeft = Swipe.SNOOZE)
        val item = show("item-list.json", "turn")
        val title = agentTitle(item.agent)
        swipeCard(title, toRight = true)
        offerEnds()
        assertTrue(snoozes.isEmpty())
        icon("Settings")
        screen.onNode(hasSetTextAction() and hasText("20")).assertIsDisplayed()
        val minutes = screen.onNode(hasSetTextAction())
        minutes.performTextReplacement("0")
        click("Swipe left")
        assertEquals(20 * 60_000L, settings.snooze)
        screen.onNode(hasSetTextAction() and hasText("20")).assertIsDisplayed()
        minutes.performTextReplacement("9")
        minutes.performTextReplacement("90")
        assertEquals(20 * 60_000L, settings.snooze)
        click("Swipe left")
        assertEquals(90 * 60_000L, settings.snooze)
        icon("Inbox")
        settle()
        swipeCard(title, toRight = false)
        assertEquals(listOf(90 * 60_000L), snoozes)
    }

    @Test
    fun `Away after offers its choices, and sets how long without input counts as away`() {
        show("item-list.json", "turn")
        icon("Settings")
        click("5 min")
        click("10 min")
        assertEquals(10 * 60_000L, settings.awayAfter)
        screen.onNodeWithText("10 min").assertIsDisplayed()
    }

    @Test
    fun `the settings show the app's version, dev for a build that is not a release`() {
        show("item-list.json", "turn")
        icon("Settings")
        screen.onNodeWithText("Version").assertIsDisplayed()
        screen.onNodeWithText("dev").assertIsDisplayed()
        screen.onNodeWithText("Update to", substring = true).assertDoesNotExist()
    }

    @Test
    fun `the settings offer the update, and say how far it is and why it failed`() {
        val updates = mutableListOf<Release>()
        var updating by mutableStateOf<Updating>(Updating.No)
        screen.setContent {
            InboxTheme { VersionRow(SettingsHandlers(version = "7.21.0", update = Release(7, 22, 0), updating = updating, onUpdate = { updates += it })) }
        }
        click("Update to 7.22.0")
        assertEquals(listOf(Release(7, 22, 0)), updates)
        updating = Updating.Downloading(0.5f)
        screen.onNodeWithText("Downloading 7.22.0…").assertIsDisplayed()
        screen.onNodeWithText("Update to 7.22.0").assertDoesNotExist()
        updating = Updating.Failed("no network")
        screen.onNodeWithText("Could not update: no network").assertIsDisplayed()
        screen.onNodeWithText("Update to 7.22.0").assertIsDisplayed()
    }

    @Test
    fun `the Machines tab shows each machine's version of crook, also of one that can't be reached`() {
        show("item-list.json", "turn") { it.copy(crookVersion = "7.21.0") }
        icon("Machines")
        screen.onNodeWithText("· crook 7.21.0", substring = true).assertIsDisplayed()
        machines = machines.map { it.copy(link = Link.Failed("timeout")) }
        screen.onNodeWithText("Unreachable · crook 7.21.0").assertIsDisplayed()
    }

    @Test
    fun `a swipe that starts just after the card moved is not taken`() {
        val (_, second) = showTwo()
        list(second)
        closeSpaces()
        swipeCard(agentTitle(second.agent), toRight = true)
        offerEnds()
        assertTrue(snoozes.isEmpty())
        settle()
        swipeCard(agentTitle(second.agent), toRight = true)
        assertEquals(1, snoozes.size)
    }

    @Test
    fun `a card snoozed until it changes says so in Snoozed`() {
        val item = Examples.list("item-list.json").item("turn")
        show("item-list.json", "turn") { it.copy(snoozes = listOf(Snooze(item.id, item.agent.key, blocked = false, until = UNTIL_CHANGED, card = item))) }
        click("Snoozed")
        screen.onNodeWithText("Until it changes").assertIsDisplayed()
    }

    @Test
    fun `Pick a time asks for the time, and snoozes until it`() {
        show("item-list.json", "turn")
        screen.onNodeWithContentDescription("Snooze").performClick()
        click("Pick a time…")
        assertTrue(snoozes.isEmpty())
        click("Snooze")
        assertEquals(1, snoozes.size)
        assertTrue(snoozes.single() in 1..24 * 60 * 60_000L)
    }

    @Test
    fun `the subject's reference opens it`() {
        show("item-list.json", "turn")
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
        show("item-list.json", "turn")
        screen.onNodeWithContentDescription("Jump").performClick()
        assertEquals(launcher, shadowOf(screen.activity).nextStartedActivity.component)
        assertEquals("Look for dnbg-plugins issue 214\nherdr & dnbg-plugins / 1 · enoki", ShadowToast.getTextOfLatestToast())
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `Jump says when the Herdr app is not installed`() {
        show("item-list.json", "turn")
        screen.onNodeWithContentDescription("Jump").performClick()
        assertNull(shadowOf(screen.activity).nextStartedActivity)
        assertEquals("The Herdr app is not installed on this phone", ShadowToast.getTextOfLatestToast())
    }

    private fun Item.reply(outcome: Outcome?, settled: Boolean = false) =
        Press(1, this, null, action("reply"), Input(answers = listOf(Answer("old-flag", "Drop it"))), outcome, settled)

    @Test
    fun `each result shows on its card`() {
        val item = show("item-list.json", "turn")
        fun shows(outcome: Outcome?, settled: Boolean, text: String) {
            machines = machines.map { it.copy(presses = mapOf(item.id to item.reply(outcome, settled))) }
            screen.onNodeWithText(text, substring = true).assertIsDisplayed()
        }
        machines = machines.map { it.copy(presses = mapOf(item.id to item.reply(null))) }
        screen.onNodeWithText(agentTitle(item.agent)).assertDoesNotExist()
        val merge = item.asks.first { ask -> ask.actions.any { it.id == "merge" } }
        machines = machines.map { it.copy(presses = mapOf(item.id to Press(1, item, merge, merge.actions.first { it.id == "merge" }))) }
        screen.onNodeWithText(agentTitle(item.agent)).assertDoesNotExist()
        shows(Outcome.Done(null), true, "Reply: done")
        screen.onNodeWithText("Merge").assertIsEnabled()
        shows(Outcome.Done("Merged."), true, "Merged.")
        shows(Outcome.Stale, true, "nothing was done")
        shows(Outcome.Failed("Reply needs an answer"), true, "Reply needs an answer")
        shows(Outcome.Lost("timeout"), false, "no answer (timeout). Checking")
        shows(Outcome.Lost("timeout"), true, "The card is still here")
    }

    @Test
    fun `a press's result is led by its ask's number on a card with several asks, and a card's own press by none`() {
        val item = show("item-list.json", "turn")
        val first = item.asks[0]
        val merge = first.actions.first { it.id == "merge" }
        machines = machines.map { it.copy(presses = mapOf(item.id to Press(1, item, first, merge, outcome = Outcome.Done(null), settled = true))) }
        screen.onNodeWithText("1 · Merge: done").assertIsDisplayed()
        machines = machines.map { it.copy(presses = mapOf(item.id to item.reply(Outcome.Done(null), settled = true))) }
        screen.onNodeWithText("Reply: done").assertIsDisplayed()
    }

    @Test
    fun `answers whose press was lost can be sent again without giving them again`() {
        show("item-list.json", "turn") { m -> m.copy(presses = m.items.associate { it.id to it.reply(Outcome.Lost("timeout"), settled = true) }) }
        screen.onNode(hasText("Drop it") and hasSetTextAction()).assertIsDisplayed()
        screen.onNodeWithText("Send").assertIsEnabled()
    }

    @Test
    fun `answers given are kept as a draft, and one that is restored shows`() {
        show("item-list.json", "turn") {
            it.copy(unsent = listOf(Unsent(1, "agent", null, "reply", "Reply", answers = listOf(Given("old-flag", "Keep the old flag?", "Drop it, bec")), on = it.items.single().id)))
        }
        screen.onNode(hasText("Drop it, bec") and hasSetTextAction()).assertIsDisplayed()
        box(0).performTextInput("No")
        assertEquals(listOf(Answer("90aecfa2", "No"), Answer("old-flag", "Drop it, bec")), fills.last())
    }

    /** What was not sent, of an agent whose card has left. */
    private val unsent = Unsent(1, "plugins", null, "reply", "Reply", text = "Drop the flag, please", reason = "nothing was done")

    /** What a press on a card that has left said. */
    private val said = Said(1, "gone:1:1:turn", "plugins", "Merged into main.")

    /** Where each card of [showMany] is, by its Dismiss: unclipped, of those composed. */
    private fun places() = (1..8).associateWith { n ->
        screen.onAllNodesWithContentDescription("Dismiss $n").fetchSemanticsNodes().singleOrNull()?.positionInRoot?.y
    }

    /** Checks that [change] moves no card of [showMany], among those composed both before and after it. */
    private fun movesNoCard(change: () -> Unit) {
        val before = places()
        change()
        screen.waitForIdle()
        val after = places()
        val both = (1..8).filter { before[it] != null && after[it] != null }
        assertTrue(both.isNotEmpty())
        assertEquals(both.map { before[it] }, both.map { after[it] })
    }

    @Test
    fun `what was not sent shows beneath the cards with its answers until dismissed`() {
        show("item-list.json", "turn") {
            it.copy(unsent = listOf(Unsent(1, "plugins", null, "reply", "Reply", answers = listOf(Given("old-flag", "Keep the old flag?", "Drop the flag, please")), reason = "nothing was done")))
        }
        fun top(text: String) = screen.onNodeWithText(text).assertIsDisplayed().fetchSemanticsNode().boundsInRoot.top
        assertTrue(top("plugins · enoki") < top("Reply: nothing was done"))
        assertTrue(top("plugins · enoki") > screen.onNodeWithContentDescription("Jump").fetchSemanticsNode().boundsInRoot.bottom)
        screen.onNodeWithText("Needs another look", substring = true).assertDoesNotExist()
        screen.onAllNodesWithContentDescription("Dismiss")[1].performClick()
        screen.onNodeWithText("Drop the flag, please").assertDoesNotExist()
        assertTrue(presses.isEmpty())
    }

    @Test
    fun `what was not sent and is in view at once is never announced`() {
        showTwo()
        screen.mainClock.autoAdvance = false
        machines = machines.map { it.copy(unsent = listOf(unsent)) }
        repeat(10) {
            screen.mainClock.advanceTimeByFrame()
            screen.onNodeWithText("Needs another look", substring = true).assertDoesNotExist()
        }
        screen.onNodeWithText("Drop the flag, please").assertIsDisplayed()
    }

    @Test
    fun `what a press said shows once its card has left, until it was in view for 10 seconds or is dismissed`() {
        val item = show("item-list.json", "turn")
        val said = said.copy(on = item.id)
        machines = machines.map { it.copy(said = listOf(said)) }
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        list(another(item, 2))
        screen.onNodeWithText("plugins · enoki").assertIsDisplayed()
        screen.mainClock.advanceTimeBy(9_000)
        screen.onNodeWithText("Merged into main.").assertIsDisplayed()
        // Out of view on another tab, its time starts again.
        icon("Machines")
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        screen.mainClock.advanceTimeBy(20_000)
        icon("Inbox")
        screen.mainClock.advanceTimeBy(9_000)
        screen.onNodeWithText("Merged into main.").assertIsDisplayed()
        screen.mainClock.advanceTimeBy(2_000)
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()

        // One at a time, the next once the first is dismissed.
        machines = machines.map { it.copy(said = listOf(said.copy(number = 2), said.copy(number = 3, text = "Queued."))) }
        screen.waitForIdle()
        settle()
        screen.onNodeWithText("Queued.").assertDoesNotExist()
        screen.onNodeWithContentDescription("Dismiss").performClick()
        settle()
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        screen.onNodeWithText("Queued.").assertIsDisplayed()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `what a press said moves no card when it comes or goes, wherever the list is`() {
        showMany()
        fun comesAndGoes(number: Int) {
            movesNoCard { machines = machines.map { it.copy(said = listOf(said.copy(number = number))) } }
            screen.onNodeWithText("Merged into main.").assertIsDisplayed()
            movesNoCard { screen.mainClock.advanceTimeBy(11_000) }
            screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        }
        comesAndGoes(1)
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        settle()
        comesAndGoes(2)
        repeat(8) { screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() } }
        settle()
        comesAndGoes(3)
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a press on what a press said reaches no card beneath it, not even as it goes`() {
        showMany()
        machines = machines.map { it.copy(said = listOf(said)) }
        screen.waitForIdle()
        val dismiss = screen.onNodeWithContentDescription("Dismiss").fetchSemanticsNode().boundsInRoot.center
        // Scrolls the third card down until its Dismiss is beneath the line's.
        screen.onNode(hasScrollToIndexAction()).performScrollToIndex(2)
        val card = screen.onNodeWithContentDescription("Dismiss 3").fetchSemanticsNode().boundsInRoot.center
        screen.onNode(hasScrollToIndexAction()).performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, card.y - dismiss.y) }
        settle()
        val at = screen.onNodeWithContentDescription("Dismiss 3").fetchSemanticsNode().boundsInRoot
        assertTrue("$at is beneath $dismiss", dismiss in at)
        fun press() = screen.onRoot().performTouchInput { click(dismiss) }
        screen.mainClock.autoAdvance = false
        press()
        screen.mainClock.advanceTimeBy(200)
        assertTrue("dismissed", machines.single().said.isEmpty())
        press()
        screen.mainClock.advanceTimeBy(200)
        assertTrue(presses.isEmpty())
        screen.mainClock.autoAdvance = true
        settle()
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        press()
        assertEquals(listOf("many-3:1:1:turn"), presses.map { it[0] })
    }

    /** Raises the keyboard to [height] pixels, or puts it away at 0. */
    private fun keyboard(height: Int) {
        screen.runOnUiThread {
            val view = screen.activity.findViewById<ViewGroup>(android.R.id.content).getChildAt(0)
            ViewCompat.dispatchApplyWindowInsets(view, WindowInsetsCompat.Builder().setInsets(WindowInsetsCompat.Type.ime(), Insets.of(0, 0, 0, height)).build())
        }
        screen.waitForIdle()
    }

    @Test
    fun `an inbox with nothing in it shows that in the middle of the list`() {
        show("item-list.json", "turn")
        list()
        val view = screen.onNode(hasScrollToIndexAction()).fetchSemanticsNode().boundsInRoot
        val text = screen.onNodeWithText("no messages", substring = true).fetchSemanticsNode().boundsInRoot
        // The text is beneath an icon of 112 and a space of 16, which it is centered with.
        assertEquals(view.center.y, (text.top - 128 + text.bottom) / 2, 2f)
    }

    @Test
    fun `what a press said waits while the keyboard is up`() {
        showTwo()
        keyboard(800)
        machines = machines.map { it.copy(said = listOf(said)) }
        screen.mainClock.advanceTimeBy(20_000)
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        keyboard(0)
        screen.onNodeWithText("Merged into main.").assertIsDisplayed()
    }

    @Test
    fun `what a press said has its time to itself, whichever comes meanwhile and whatever its number`() {
        showTwo()
        val other = Machine("aaa.ts.net", readAt = 1, link = Link.Reachable)
        machines = listOf(other) + machines.map { it.copy(said = listOf(said)) }
        screen.waitForIdle()
        screen.mainClock.advanceTimeBy(8_000)
        machines = machines.map { if (it.host == other.host) it.copy(said = listOf(said.copy(text = "Queued."))) else it }
        screen.waitForIdle()
        screen.mainClock.advanceTimeBy(1_000)
        screen.onNodeWithText("Merged into main.").assertIsDisplayed()
        screen.mainClock.advanceTimeBy(2_000)
        screen.onNodeWithText("Merged into main.").assertDoesNotExist()
        screen.onNodeWithText("Queued.").assertIsDisplayed()

        // The next line of the machine takes the number of the one that is fading.
        screen.mainClock.autoAdvance = false
        screen.onNodeWithContentDescription("Dismiss").performClick()
        screen.mainClock.advanceTimeBy(100)
        machines = machines.map { if (it.host == other.host) it.copy(said = listOf(said.copy(text = "Merged too."))) else it }
        screen.mainClock.advanceTimeBy(9_500)
        screen.onNodeWithText("Merged too.").assertIsDisplayed()
        screen.mainClock.advanceTimeBy(2_000)
        screen.onNodeWithText("Merged too.").assertDoesNotExist()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `the end of the list scrolls clear of what a press said, however long that is`() {
        showMany()
        machines = machines.map { it.copy(unsent = listOf(unsent), said = listOf(said)) }
        screen.waitForIdle()
        repeat(10) { screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp(startY = centerY) } }
        val last = screen.onNodeWithText("Drop the flag, please").fetchSemanticsNode().boundsInRoot
        val over = screen.onNode(hasText("plugins · enoki") and hasAnySibling(hasText("Merged into main."))).fetchSemanticsNode().boundsInRoot
        assertTrue("$last is above $over", last.bottom < over.top)
        machines = machines.map { it.copy(said = listOf(said.copy(number = 2, text = "Why. ".repeat(2_000)))) }
        screen.waitForIdle()
        settle()
        val long = screen.onNodeWithText("Why.", substring = true).fetchSemanticsNode().boundsInRoot
        assertTrue("$long", long.height <= 160)
    }

    @Test
    fun `what a press said and the offer to undo a swipe cover neither the other`() {
        showTwo()
        machines = machines.map { it.copy(said = listOf(said)) }
        val y = screen.onNodeWithContentDescription("Dismiss 2").fetchSemanticsNode().boundsInRoot.center.y
        screen.onRoot().performTouchInput { swipe(Offset(left + 40f, y), Offset(right - 40f, y)) }
        screen.waitForIdle()
        val line = screen.onNodeWithText("Merged into main.").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        val undo = screen.onNodeWithText("Undo").assertIsDisplayed().fetchSemanticsNode().boundsInRoot
        assertTrue(line.bottom <= undo.top)
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a list at its top announces what was not sent without moving a card or turning a press away`() {
        showMany()
        movesNoCard { machines = machines.map { it.copy(unsent = listOf(unsent)) } }
        screen.onNodeWithText("Needs another look: 1").assertIsDisplayed()
        screen.onNodeWithContentDescription("Dismiss 1").performClick()
        assertEquals(1, presses.size)
        movesNoCard { machines = machines.map { it.copy(unsent = emptyList()) } }
        screen.onNodeWithText("Needs another look: 1").assertDoesNotExist()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `what was not sent is still announced while what a press said covers it`() {
        showMany()
        repeat(8) { screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() } }
        settle()
        machines = machines.map { it.copy(said = listOf(said)) }
        screen.waitForIdle()
        machines = machines.map { it.copy(unsent = listOf(unsent)) }
        screen.waitForIdle()
        settle()
        // The whole line is within the list's bounds, and beneath the other.
        screen.onNode(hasScrollToIndexAction()).performSemanticsAction(SemanticsActions.ScrollBy) { it(0f, 60f) }
        screen.onNodeWithText("Drop the flag, please").assertIsDisplayed()
        screen.onNodeWithText("Needs another look: 1").assertIsDisplayed()
        screen.mainClock.advanceTimeBy(11_000)
        screen.onNodeWithText("Drop the flag, please").assertIsDisplayed()
        screen.onNodeWithText("Needs another look: 1").assertDoesNotExist()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a list at its top stays there when the first card comes above what was not sent`() {
        val item = show("item-list.json", "turn")
        machines = machines.map { it.copy(list = it.list!!.copy(items = emptyList()), unsent = List(6) { n -> unsent.copy(number = n) }) }
        screen.waitForIdle()
        settle()
        list(another(item, 1))
        screen.onNodeWithContentDescription("Dismiss 1").assertIsDisplayed()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a scrolled list announces what was not sent beneath it without moving a card, and the notice brings it into view`() {
        showMany()
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        settle()
        fun lineShown() = screen.onAllNodesWithText("Drop the flag, please").fetchSemanticsNodes().isNotEmpty()
        movesNoCard { machines = machines.map { it.copy(unsent = listOf(unsent)) } }
        assertTrue("line out of view", !lineShown())
        click("Needs another look: 1")
        screen.waitForIdle()
        assertTrue("an early tap does nothing", !lineShown())
        settle()
        click("Needs another look: 1")
        screen.waitForIdle()
        screen.onNodeWithText("Drop the flag, please").assertIsDisplayed()
        screen.onNodeWithText("Needs another look: 1").assertDoesNotExist()
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `the operator's own scrolling turns no press away`() {
        showMany()
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        val height = screen.onRoot().fetchSemanticsNode().size.height
        val (shown, button) = (1..8).firstNotNullOf { n ->
            screen.onAllNodesWithContentDescription("Dismiss $n").fetchSemanticsNodes()
                .find { it.boundsInRoot.center.y in height * 0.2f..height * 0.9f }?.let { n to it.boundsInRoot.center }
        }
        assertTrue("scrolled", shown > 1)
        screen.onRoot().performTouchInput { click(button) }
        assertEquals(listOf("many-$shown:1:1:turn"), presses.map { it[0] })
    }

    @Test
    fun `a card in no integration names its folder and has no Jump, and options that nothing can answer are text`() {
        show("item-list.no-integration.json", "turn")
        screen.onNodeWithText("/Users/me/src/acme-api · ", substring = true).assertIsDisplayed()
        screen.onNodeWithText("Which database should the tests use?", substring = true).assertIsDisplayed()
        screen.onNodeWithText("One for each run").assertIsDisplayed()
        screen.onAllNodes(SemanticsMatcher.expectValue(SemanticsProperties.Role, Role.RadioButton)).assertCountEquals(0)
        screen.onNodeWithContentDescription("Jump").assertDoesNotExist()
    }

    @Test
    fun `a machine whose core can't read Herdr keeps its cards, and the card and the Machines tab say so`() {
        val unreadable = Examples.list("item-list.upgraded.json").unreadable
        val item = show("item-list.upgraded.json", "turn") { it.copy(list = it.list!!.copy(unreadable = unreadable)) }
        screen.onNodeWithText("Keep the old flag?").assertIsDisplayed()
        screen.onNodeWithText("partly up", substring = true).assertIsDisplayed()
        assertEquals(listOf("dismiss"), item.actions.map { it.id })
        icon("Machines")
        screen.onNodeWithText("Could not read Herdr: hc ls --json: exit status 1: no Herdr is running").assertIsDisplayed()
    }

    @Test
    fun `a card of a machine that can't be reached says so and when, with its buttons off, and the Machines tab says why`() {
        show("item-list.json", "turn") { it.copy(link = Link.Failed("Unable to resolve host"), retryAt = 40_000) }
        screen.onNodeWithText("enoki unreachable · as of", substring = true).assertIsDisplayed()
        screen.onNodeWithText("Unable to resolve host", substring = true).assertDoesNotExist()
        screen.onNodeWithText("Merge").assertIsNotEnabled()
        screen.onNodeWithContentDescription("Jump").assertIsNotEnabled()
        screen.onNodeWithContentDescription("Dismiss").assertIsNotEnabled()
        icon("Machines")
        screen.onNodeWithText("Unreachable · retrying in 40s · crook dev").assertIsDisplayed()
        screen.onNodeWithText("Unable to resolve host").assertDoesNotExist()
        icon("Help")
        screen.onNodeWithText("Unable to resolve host").assertIsDisplayed()
    }

    @Test
    fun `a failing machine's help marks what is up, what is down, and what can't be told, and says where to look`() {
        show("item-list.json", "turn") { it.copy(link = Link.Failed("HTTP 502", Fault.SERVER)) }
        icon("Machines")
        screen.onNodeWithContentDescription("Help").assertIsDisplayed()
        screen.onNodeWithText("crook's server running on the machine").assertDoesNotExist()
        icon("Help")
        screen.onNodeWithContentDescription("Tailscale configured to publish crook's server: up").assertIsDisplayed()
        screen.onNodeWithContentDescription("crook's server running on the machine: down").assertIsDisplayed()
        screen.onNodeWithText("crook setup --serve", substring = true).assertIsDisplayed()
        icon("Hide help")
        screen.onNodeWithText("HTTP 502").assertDoesNotExist()
    }

    @Test
    fun `a machine that is up has no help`() {
        show("item-list.json", "turn")
        icon("Machines")
        screen.onNodeWithContentDescription("Help").assertDoesNotExist()
    }

    @Test
    fun `the subject's reference opens it when the machine can't be reached`() {
        show("item-list.json", "turn") { it.copy(link = Link.Failed("Unable to resolve host")) }
        click("acme/api #570")
        assertEquals("https://github.com/acme/api/pull/570", shadowOf(screen.activity).nextStartedActivity.dataString)
    }

    @Test
    fun `a card ignores a press just after the card above changed height or its space closed, and not after a card left or arrived below`() {
        val (first, second) = showTwo()
        assertEquals("not moved", listOf(true, true), pressesOfSecond())
        list(first.copy(asks = first.asks.map { it.copy(options = it.options + Option("Ask again later")) }), second)
        assertEquals("changed height", listOf(false, true), pressesOfSecond())
        list(second)
        assertEquals("left, leaving a space", listOf(true, true), pressesOfSecond())
        closeSpaces()
        assertEquals("the space closed", listOf(false, true), pressesOfSecond())
        list(first, second)
        assertEquals("arrived below", listOf(true, true), pressesOfSecond())
    }

    @Test
    fun `an ask that gains Merge where another button was ignores a press there at first`() {
        val item = show("item-list.json", "turn")
        val merge = item.asks.first()
        val rename = { a: Action -> if (a.id == "merge") a.copy(id = "later", label = "Merge") else a }
        val notReady = item.copy(asks = listOf(merge.copy(actions = merge.actions.map(rename))) + item.asks.drop(1))
        list(notReady)
        settle()
        val there = screen.onNodeWithText("Merge").fetchSemanticsNode().boundsInRoot.center
        fun pressThere() = screen.onRoot().performTouchInput { click(there) }
        list(item)
        pressThere()
        assertEquals(emptyList<Any>(), presses)
        screen.onNodeWithContentDescription("Dismiss").performClick()
        assertEquals("a button that did not move", listOf("dismiss"), presses.map { it[2] })
        settle()
        pressThere()
        assertEquals(listOf("dismiss", "merge"), presses.map { it[2] })
    }

    @Test
    fun `the buttons a press opens work at once`() {
        show("item-list.json", "turn")
        screen.onNodeWithContentDescription("Snooze").performClick()
        click("1 hour")
        assertEquals(listOf(60 * 60_000L), snoozes)
    }

    @Test
    fun `a change below a card turns no press on it away`() {
        val (first, second) = showTwo()
        list(first, second, another(first, 3, "A third question"))
        assertEquals(listOf(true, true), pressesOfSecond())
    }

    @Test
    fun `a quiet held for a peer the phone has no machine for shows on the row of the machine whose card carried it, by the peer's address`() {
        val quiet = Relayed("shiitake", "shiitake.tail1234.ts.net", Presence(true, until = 3_600_000, time = 5))
        val ended = Relayed("morel", "morel.tail1234.ts.net", Presence(false, 0, time = 5, input = -HOUR))
        show("item-list.json", "turn") { it.copy(relayed = listOf(quiet, ended)) }
        machines = machines + Machine("cremini.ts.net", link = Link.Reachable)
        icon("Machines")
        screen.onAllNodesWithText("You're at shiitake · until", substring = true).assertCountEquals(1)
        screen.onNodeWithText("You're at morel", substring = true).assertDoesNotExist()
    }

    @Test
    fun `a read shows on its machine in the Machines tab, and not in the inbox`() {
        show("item-list.json", "turn")
        machines = machines.map { it.copy(reading = true) }
        screen.waitForIdle()
        screen.onAllNodesWithTag(SYNCING).assertCountEquals(0)
        icon("Machines")
        screen.onNodeWithTag(SYNCING).assertExists()
    }

    @Test
    fun `the inbox names each machine and how it is doing above the cards, and opens the Machines tab`() {
        show("item-list.json", "turn")
        machines = machines + Machine("cremini.ts.net", reading = true)
        screen.waitForIdle()
        fun tab(says: String) = screen.onNode(SemanticsMatcher.expectValue(SemanticsProperties.StateDescription, says)).assertExists()
        fun line(says: String) = screen.onNodeWithContentDescription(says, useUnmergedTree = true).assertIsDisplayed()
        line("enoki up")
        line("cremini connecting")
        tab("1 up, 1 connecting")
        machines = machines.map { if (it.host == "cremini.ts.net") it.copy(link = Link.Failed("timeout"), reading = false) else it }
        screen.waitForIdle()
        line("cremini unreachable")
        tab("1 up, 1 unreachable")
        machines = machines.map { if (it.host == "cremini.ts.net") it.copy(link = Link.Failed("HTTP 502", Fault.SERVER)) else it }
        screen.waitForIdle()
        line("cremini not serving")
        tab("1 up, 1 not serving")
        screen.onNodeWithContentDescription("cremini not serving", useUnmergedTree = true).performTouchInput { click() }
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Machines").assertIsSelected()
    }

    @Test
    fun `a machine that answers but not with its cards is listed online, and says why`() {
        show("item-list.json", "turn") { it.copy(link = Link.Failed("HTTP 502", Fault.SERVER)) }
        screen.onNodeWithText("enoki not serving · as of", substring = true).assertIsDisplayed()
        icon("Machines")
        screen.onNodeWithText("Online").assertIsDisplayed()
        screen.onNodeWithText("Offline").assertDoesNotExist()
        screen.onNodeWithText("Not serving · crook dev").assertIsDisplayed()
    }

    @Test
    fun `an empty inbox says nothing waits only once every machine has answered with all it has`() {
        val none = ItemList(PROTOCOL_VERSION, "dev", items = emptyList())
        val enoki = Machine("enoki.ts.net", none, link = Link.Reachable)
        val cremini = Machine("cremini.ts.net", none)
        val nothing = "There are no messages for you"
        assertTrue(emptyText(listOf(enoki, cremini.copy(link = Link.Reachable))).endsWith(nothing))
        assertEquals("Checking your machines…", emptyText(listOf(enoki, cremini)))
        val missing = "Some cards may be missing"
        assertEquals(missing, emptyText(listOf(enoki, cremini.copy(link = Link.Failed("timeout")))))
        assertEquals(missing, emptyText(listOf(enoki, cremini.copy(link = Link.Failed("HTTP 502", Fault.SERVER)))))
        val partly = cremini.copy(list = none.copy(unreadable = listOf(Unreadable("herdr", "Herdr", "no answer"))), link = Link.Reachable)
        assertEquals(missing, emptyText(listOf(enoki, partly)))
    }

    @Test
    fun `an empty inbox does not say nothing waits while an announced card is read`() {
        val enoki = Machine("enoki.ts.net", ItemList(PROTOCOL_VERSION, "dev", items = emptyList()), link = Link.Reachable, heardCardAt = 200)
        assertEquals("Checking your machines…", emptyText(listOf(enoki.copy(reading = true))))
        // The time of an event about a card's facts can stay newer than the list.
        assertTrue(emptyText(listOf(enoki)).endsWith("There are no messages for you"))
    }

    @Test
    @Config(qualifiers = "w800dp-h360dp")
    fun `many machines in an empty inbox can be scrolled to on a short screen`() {
        show("item-list.json", "turn") { it.copy(list = null, link = Link.Failed("timeout")) }
        machines = machines + (1..8).map { Machine("m$it.ts.net", link = Link.Failed("timeout")) }
        screen.waitForIdle()
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        screen.onNodeWithText("Some cards may be missing").assertIsDisplayed()
    }

    @Test
    fun `an empty inbox whose machines were empty before still waits for them`() {
        show("item-list.json", "turn") { it.copy(list = ItemList(PROTOCOL_VERSION, "dev", items = emptyList()), link = Link.Waiting) }
        screen.onNodeWithText("Checking your machines…").assertIsDisplayed()
        screen.onNodeWithText("connecting").assertIsDisplayed()
        screen.onNodeWithText("There are no messages for you", substring = true).assertDoesNotExist()
        machines = machines.map { it.copy(link = Link.Reachable) }
        screen.waitForIdle()
        screen.onNodeWithText("There are no messages for you", substring = true).assertIsDisplayed()
    }

    @Test
    fun `an address already listed can't be added again`() {
        show("item-list.json", "turn")
        icon("Machines")
        click("+ Add machine")
        screen.onNode(hasSetTextAction()).performTextInput("enoki.ts.net")
        screen.onNodeWithText("Already added").assertIsDisplayed()
        screen.onNodeWithText("Add").assertIsNotEnabled()
    }

    @Test
    fun `the Machines tab lists those online first, each group by name, and folds many offline away`() {
        show("item-list.json", "turn")
        val offline = listOf("delta", "alpha", "charlie", "bravo").map { Machine("$it.ts.net", link = Link.Failed("timeout"), answeredLast = false) }
        machines = machines + Machine("aardvark.ts.net", link = Link.Reachable) + offline
        icon("Machines")
        fun top(text: String) = screen.onNodeWithText(text, substring = true).fetchSemanticsNode().boundsInRoot.top
        assertTrue(top("aardvark") < top("enoki"))
        screen.onNodeWithText("alpha", substring = true).assertDoesNotExist()
        click("Offline")
        assertTrue(top("enoki") < top("alpha"))
        assertEquals(listOf("alpha", "bravo", "charlie", "delta").sortedBy { top(it) }, listOf("alpha", "bravo", "charlie", "delta"))
    }

    @Test
    fun `a machine's card retries it, and its address is edited in place`() {
        show("item-list.json", "turn")
        icon("Machines")
        click("enoki.ts.net")
        assertEquals(listOf("enoki.ts.net"), retries)
        icon("Edit")
        screen.onNode(hasSetTextAction()).performTextReplacement("cremini.ts.net")
        click("Save")
        assertEquals(listOf("enoki.ts.net" to "cremini.ts.net"), replaced)
    }

    @Test
    fun `the Machines tab goes back to the inbox`() {
        show("item-list.json", "turn")
        icon("Machines")
        screen.onNodeWithContentDescription("Remove").assertIsDisplayed()
        screen.activity.onBackPressedDispatcher.onBackPressed()
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Remove").assertDoesNotExist()
        icon("Machines")
        icon("Inbox")
        screen.onNodeWithContentDescription("Remove").assertDoesNotExist()
    }

    /** The place of each of the cards [numbers] on screen, or null for one not composed. */
    private fun places(vararg numbers: Int) = numbers.associateWith { n ->
        screen.onAllNodesWithContentDescription("Dismiss $n").fetchSemanticsNodes().singleOrNull()?.positionInRoot?.y
    }

    private fun spaces() = screen.onAllNodesWithTag(SPACE).fetchSemanticsNodes().size

    /** Shows the cards of agents 1, 2 and 3, then takes the second off the list, as an event would, and returns the three. */
    private fun showOneLeft(): List<Item> {
        val (first, second) = showTwo()
        val third = another(first, 3)
        list(first, second, third)
        settle()
        list(first, third)
        return listOf(first, second, third)
    }

    @Test
    fun `the cards beneath one that left by itself do not move, and its agent's next card takes the space`() {
        val items = showMany()
        val second = items[1]
        val before = places(3, 4, 5, 6, 7, 8)
        list(*(items - second).toTypedArray())
        assertEquals(1, spaces())
        assertEquals(before, places(3, 4, 5, 6, 7, 8))
        list(*items.map { if (it == second) it.copy(id = "many-2:1:2:turn") else it }.toTypedArray())
        assertEquals(0, spaces())
        assertEquals(before, places(3, 4, 5, 6, 7, 8))
    }

    @Test
    fun `a card that appears in the place of its agent's last one ignores a press at first`() {
        val (first, second) = showTwo()
        list(first, second.copy(id = "many-2:1:2:turn"))
        assertEquals(listOf(false, true), pressesOfSecond())
    }

    @Test
    fun `a new agent's card appears at the bottom`() {
        val (first, second) = showTwo()
        val third = another(first, 3)
        list(third, first, second)
        val at = places(1, 2, 3)
        assertTrue(at.toString(), at[1]!! < at[2]!! && at[2]!! < at[3]!!)
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a drag closes the spaces, and the list's own scrolling does not`() {
        val items = showMany()
        list(*items.drop(1).toTypedArray())
        assertEquals(1, spaces())
        screen.onNode(hasScrollToIndexAction()).performScrollToIndex(5)
        screen.onNode(hasScrollToIndexAction()).performScrollToIndex(0)
        screen.waitForIdle()
        assertEquals("scrolled by itself", 1, spaces())
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        screen.onNode(hasScrollToIndexAction()).performScrollToIndex(0)
        screen.waitForIdle()
        assertEquals("dragged", 0, spaces())
    }

    @Test
    fun `a drag closes the spaces of a list too short to scroll`() {
        showOneLeft()
        assertEquals(1, spaces())
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeUp() }
        screen.waitForIdle()
        assertEquals(0, spaces())
    }

    @Test
    fun `a card whose press took nothing off leaves a space when it later leaves by itself`() {
        val (first, _, third) = showOneLeft()
        closeSpaces()
        val second = another(first, 2)
        list(first, second, third)
        settle()
        screen.onNodeWithContentDescription("Dismiss 2").performClick()
        assertEquals(1, presses.size)
        list(first, third)
        assertEquals(1, spaces())
    }

    @Test
    fun `Undo of a snooze swipe brings the card back in its place`() {
        snoozing = true
        val (first, second) = showTwo()
        val third = another(first, 3)
        list(first, second, third)
        settle()
        val y = screen.onNodeWithContentDescription("Dismiss 2").fetchSemanticsNode().boundsInRoot.center.y
        screen.onRoot().performTouchInput { swipe(Offset(left + 40f, y), Offset(right - 40f, y)) }
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Dismiss 2").assertDoesNotExist()
        click("Undo")
        screen.waitForIdle()
        val at = places(1, 2, 3)
        assertTrue(at.toString(), at[1]!! < at[2]!! && at[2]!! < at[3]!!)
    }

    @Test
    fun `a card a pull finds gone leaves no space`() {
        val (_, _, third) = showOneLeft()
        assertEquals(1, spaces())
        refreshing = {
            machines = machines.map { it.copy(list = it.list!!.copy(items = listOf(third))) }
            machines
        }
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeDown() }
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Dismiss 1").assertDoesNotExist()
        assertEquals(0, spaces())
        screen.onNodeWithContentDescription("Dismiss 3").assertIsDisplayed()
    }

    @Test
    fun `a card a pull finds gone leaves no space when the read reaches the screen after the pull ended`() {
        val (_, second) = showTwo()
        val read = machines.map { it.copy(list = it.list!!.copy(items = listOf(second)), reads = it.reads + 1) }
        refreshing = { read }
        screen.onNode(hasScrollToIndexAction()).performTouchInput { swipeDown() }
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Dismiss 1").assertIsDisplayed()
        machines = read
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Dismiss 1").assertDoesNotExist()
        assertEquals(0, spaces())
    }

    @Test
    fun `the empty screen shows once no card is left`() {
        showOneLeft()
        list()
        screen.onNodeWithText("There are no messages for you", substring = true).assertIsDisplayed()
        assertEquals(0, spaces())
    }

    @Test
    fun `choosing the Inbox tab closes the spaces, and another tab keeps the order`() {
        val (first, _, third) = showOneLeft()
        val fourth = another(first, 4)
        list(fourth, first, third)
        assertEquals(1, spaces())
        icon("Machines")
        icon("Inbox")
        screen.waitForIdle()
        assertEquals(0, spaces())
        val at = places(1, 3, 4)
        assertTrue(at.toString(), at[1]!! < at[3]!! && at[3]!! < at[4]!!)
    }

    @Test
    fun `coming back to the app closes the spaces only once each machine has been read since`() {
        showOneLeft()
        assertEquals(1, spaces())
        frontSince = 1_000
        screen.waitForIdle()
        assertEquals("read before the app came back", 1, spaces())
        machines = machines.map { it.copy(readAt = 1_000) }
        screen.waitForIdle()
        assertEquals(0, spaces())
    }

    @Test
    fun `the spaces close once after coming back, and not again when a card is announced later`() {
        val (_, _, third) = showOneLeft()
        closeSpaces()
        assertEquals(0, spaces())
        machines = machines + Machine("cremini.ts.net", ItemList(PROTOCOL_VERSION, "dev", items = emptyList()), readAt = 0)
        list(third)
        assertEquals(1, spaces())
        fun cremini(change: (Machine) -> Machine) {
            machines = machines.map { if (it.host == "cremini.ts.net") change(it) else it }
            screen.waitForIdle()
        }
        cremini { it.copy(heardCardAt = 200) }
        cremini { it.copy(heardCardAt = null, readAt = frontSince, link = Link.Reachable) }
        assertEquals(1, spaces())
    }

    @Test
    @Config(qualifiers = "w411dp-h800dp")
    fun `a card back after a press is announced while out of view, until it has been seen`() {
        val items = showMany()
        val first = items.first()
        screen.onNodeWithContentDescription("Dismiss 1").performClick()
        val press = Press(1, first, null, first.action("dismiss"))
        machines = machines.map { it.copy(presses = mapOf(first.id to press)) }
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Dismiss 1").assertDoesNotExist()
        machines = machines.map { it.copy(presses = mapOf(first.id to press.copy(outcome = Outcome.Stale))) }
        screen.waitForIdle()
        assertTrue("at the bottom, out of view", screen.onAllNodesWithContentDescription("Dismiss 1").fetchSemanticsNodes().isEmpty())
        settle()
        click("Needs another look: 1")
        screen.waitForIdle()
        settle()
        screen.onNodeWithContentDescription("Dismiss 1").assertIsDisplayed()
        screen.onNodeWithText("Needs another look: 1").assertDoesNotExist()
    }

    @Test
    fun `machines are added and removed`() {
        show("item-list.json", "turn")
        icon("Machines")
        icon("Remove")
        assertEquals(1, machines.size)
        click("Remove")
        screen.onNodeWithText("Add").assertIsNotEnabled()
        screen.onNode(hasSetTextAction()).performTextInput("https://Cremini.ts.net:8738/")
        click("Add")
        assertEquals(listOf("cremini.ts.net"), machines.map { it.host })
    }

    private var frontSince by mutableStateOf(0L)
    private val inboxAsks = kotlinx.coroutines.channels.Channel<Unit>(kotlinx.coroutines.channels.Channel.CONFLATED)

    @Test
    fun `a notification opens the inbox`() {
        machines = listOf(Machine("enoki.ts.net", Examples.list("item-list.json"), readAt = 1, link = Link.Reachable))
        screen.setContent {
            InboxTheme { InboxScreen(machines, {}, {}, handlers, noAssistants(), showInbox = androidx.compose.runtime.remember { inboxAsks.receiveAsFlow() }) }
        }
        icon("Machines")
        inboxAsks.trySend(Unit)
        screen.waitForIdle()
        screen.onNodeWithContentDescription("Inbox").assertIsSelected()
    }
}
