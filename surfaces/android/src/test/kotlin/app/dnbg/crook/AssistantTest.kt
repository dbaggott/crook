package app.dnbg.crook

import androidx.activity.ComponentActivity
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.isToggleable
import androidx.compose.ui.test.junit4.v2.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithContentDescription
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performTextReplacement
import java.io.IOException
import java.net.UnknownHostException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.MainScope
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

/** For a screen whose assistants don't matter. */
fun noAssistants() = Assistants(MainScope(), { emptyList() }) { throw IllegalStateException("no machine has one") }

@RunWith(RobolectricTestRunner::class)
@Config(qualifiers = "w411dp-h4000dp")
class AssistantTest {
    @get:Rule
    val screen = createAndroidComposeRule<ComponentActivity>()

    /** A machine's server, which merges a change into its setting as crook's does. */
    private class Fake(var setting: AssistantSetting, val acts: List<AssistantAct> = emptyList()) : AssistantServer {
        val changes = mutableListOf<AssistantRequest>()
        var fails: IOException? = null
        /** Holds up the next change until it is completed. */
        var held: CompletableDeferred<Unit>? = null

        override suspend fun assistant(change: AssistantRequest?): AssistantState {
            if (change != null) held?.also { held = null }?.await()
            fails?.let { throw it }
            if (change != null) {
                changes += change
                if (change.mergeRepos?.contains("bad") == true) throw Refused("bad is no repo")
                if (change.waitSeconds != null && setting.waitSeconds == null) throw Refused("unknown field waitSeconds")
                val words = AssistantWords(change.instructions ?: setting.instructions, change.mergeRepos ?: setting.mergeRepos, setting.waitSeconds)
                val at = if (words == setting.words) setting.changedAtMs else ++clock
                setting = AssistantSetting(change.on ?: setting.on, words.instructions, words.mergeRepos, at, waitSeconds = change.waitSeconds ?: setting.waitSeconds, waitChangedAtMs = change.waitSeconds?.let { ++clock } ?: setting.waitChangedAtMs)
            }
            return AssistantState(PROTOCOL_VERSION, setting, acts = acts)
        }
    }

    private val older = Fake(AssistantSetting(on = false, "older and wider", listOf("o/r", "o/s"), 1))
    private val newer = Fake(AssistantSetting(on = false, "naming is yours", listOf("o/r"), 2))
    private val fakes = mapOf("alder.ts.net" to older, "birch.ts.net" to newer)
    private val assistants = Assistants(CoroutineScope(Dispatchers.Unconfined), { fakes.keys.toList() }, fakes::getValue)

    private fun read() = runBlocking { assistants.read() }
    private fun line(host: String) = assistantLine(assistants.answer(host), assistants.words)

    @Test
    fun `the words written last show, and turning it on gives them to every machine`() {
        assertNull(assistants.draft)
        assertEquals("asking it", line("alder.ts.net"))
        read()
        assertEquals("naming is yours", assistants.draft!!.instructions)
        assertTrue(line("alder.ts.net").contains("press Save"))
        assertTrue(assistants.unsaved)
        assistants.turn(true)
        assertEquals(listOf("on", "on"), fakes.keys.map(::line))
        assertEquals(newer.setting.words, older.setting.words)
        assertFalse(assistants.unsaved)
    }

    @Test
    fun `turning it off changes no words, whatever is typed, and one that is on is enough to show it on`() {
        older.setting = older.setting.copy(on = true)
        read()
        assertTrue(assistants.on)
        assistants.type(AssistantDraft("half a sent", "bad"))
        assistants.turn(false)
        assertFalse(assistants.on)
        assertEquals(listOf(AssistantRequest(on = false)), older.changes)
        assertEquals("older and wider", older.setting.instructions)
        assertEquals("half a sent", assistants.draft!!.instructions)
        assertEquals("naming is yours", assistants.setting!!.instructions)
    }

    @Test
    fun `a save turns nothing on, and what is refused stays to be put right`() {
        read()
        // Turned on elsewhere since the app last read it.
        newer.setting = newer.setting.copy(on = true)
        assistants.type(AssistantDraft(" tests are yours ", "o/r, bad"))
        assistants.save()
        assertEquals("bad is no repo", assistants.refused)
        assertEquals("o/r, bad", assistants.draft!!.repos)
        assistants.type(AssistantDraft(" tests are yours ", "o/r, o/s"))
        assistants.save()
        assertNull(assistants.refused)
        assertEquals(listOf(false, true), fakes.values.map { it.setting.on })
        assertEquals(List(2) { AssistantWords("tests are yours", listOf("o/r", "o/s")) }, fakes.values.map { it.setting.words })
        assertEquals("o/r\no/s", assistants.draft!!.repos)
        assertFalse(assistants.unsaved)
    }

    @Test
    fun `a machine not reached is named so, and one that holds up a change does not hold up the next`() {
        older.fails = IOException(UnknownHostException("alder"))
        read()
        assertTrue(line("alder.ts.net").startsWith("no answer, so it may still"))
        older.fails = NotServing("HTTP 502", Fault.SERVER)
        read()
        assertTrue(line("alder.ts.net").startsWith("no answer, so it may still"))
        older.fails = NotServing("its crook is old", Fault.VERSION)
        read()
        assertEquals("its crook is old", line("alder.ts.net"))
        older.fails = null
        older.held = CompletableDeferred()
        assistants.turn(true)
        assertTrue(assistants.busy && assistants.on)
        assertEquals("on", line("birch.ts.net"))
        // A read meanwhile would show the setting from before.
        read()
        assertTrue(assistants.on)
        assistants.turn(false)
        assertFalse(assistants.busy || assistants.on)
        assertEquals(listOf(false, false), fakes.values.map { it.setting.on })
    }

    @Test
    fun `one that was on and gives no answer does not keep the others from being turned on`() {
        fakes.values.forEach { it.setting = it.setting.copy(on = true) }
        read()
        older.fails = IOException("asleep")
        assistants.turn(false)
        assertFalse(assistants.on)
        assistants.turn(true)
        assertTrue(assistants.on && newer.setting.on)
        // With no answer from any, what they said last is all there is to go by.
        newer.fails = older.fails
        read()
        assertTrue(assistants.on)
    }

    @Test
    fun `how long a card waits is set on every machine that has such a wait, and the one set last shows`() {
        older.setting = older.setting.copy(waitSeconds = 60)
        read()
        assertEquals("60", assistants.draft!!.wait)
        assistants.type(assistants.draft!!.copy(wait = "90"))
        assertTrue(assistants.unsaved)
        assistants.save()
        assertNull(assistants.refused)
        assertEquals(listOf(90, null), fakes.values.map { it.setting.waitSeconds })
        assertFalse(assistants.unsaved)
        assistants.type(assistants.draft!!.copy(instructions = "wider", wait = "700"))
        assistants.save()
        assertTrue(assistants.refused!!.contains("0 to 600"))
        assertEquals("naming is yours", newer.setting.instructions)
        // Set elsewhere while the words are edited here.
        assistants.type(assistants.draft!!.copy(wait = "90"))
        newer.setting = newer.setting.copy(waitSeconds = 30, waitChangedAtMs = 1_000)
        read()
        assertEquals("30", assistants.draft!!.wait)
        assertTrue(line("alder.ts.net").contains("another wait"))
    }

    @Test
    fun `an edit taken back is none, and follows what is set elsewhere`() {
        read()
        val shown = assistants.draft!!
        assistants.type(shown.copy(instructions = shown.instructions + " "))
        assertEquals("naming is yours ", assistants.draft!!.instructions)
        assistants.type(shown)
        newer.setting = newer.setting.copy(instructions = "nothing", changedAtMs = 5)
        read()
        assertEquals("nothing", assistants.draft!!.instructions)
    }

    @Test
    fun `the tab turns it on, saves what is typed, and shows what it did`() {
        val acts = parseAssistantState(Examples.text("assistant-state.json")).acts
        val fake = Fake(AssistantSetting(on = false, "", emptyList(), 0), acts)
        fake.fails = IOException("asleep")
        val shown = Assistants(CoroutineScope(Dispatchers.Unconfined), { listOf("enoki.ts.net") }) { fake }
        screen.setContent { InboxTheme { InboxScreen(listOf(Machine("enoki.ts.net")), {}, {}, Handlers({ _, _, _, _, _ -> }, { _, _, _, _, _ -> }, { _, _, _, _ -> }, { _, _, _ -> }, { _, _ -> }), shown) } }
        screen.onNodeWithContentDescription("Assistant").performClick()
        val switch = screen.onNode(isToggleable())
        switch.assertIsNotEnabled()
        fake.fails = null
        screen.mainClock.advanceTimeBy(5_000)
        screen.waitForIdle()
        switch.assertIsEnabled().assertIsOff()
        screen.onNodeWithText("Save").assertDoesNotExist()
        screen.onNode(hasSetTextAction() and hasText("What it may answer, and how")).performTextReplacement("naming is yours")
        screen.onNodeWithText("Save").assertIsDisplayed()
        switch.performClick()
        switch.assertIsOn()
        assertEquals(listOf(AssistantRequest(true, "naming is yours", emptyList())), fake.changes)
        screen.onNodeWithText("Save").assertDoesNotExist()
        screen.onNodeWithText("readTurn").assertIsDisplayed()
        screen.onNodeWithText("Left for you").assertIsDisplayed()
    }

    private companion object {
        var clock = 10L
    }
}
