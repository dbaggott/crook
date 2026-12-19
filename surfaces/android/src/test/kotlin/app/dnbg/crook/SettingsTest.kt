package app.dnbg.crook

import java.io.File
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class SettingsTest {
    @get:Rule
    val folder = TemporaryFolder()

    @Test
    fun `a machine's own settings override all machines', and go once they change nothing`() {
        val all = Settings(alert = Alert.SILENT, sound = "a")
        val own = all.machine("enoki") { it.copy(sound = "b") }
        assertEquals(Alert.SILENT, own.alertOf("enoki", Category.WAITING))
        assertEquals("b", own.soundOf("enoki"))
        assertEquals("a", own.soundOf("cremini"))
        assertEquals(all, own.machine("enoki") { it.copy(sound = null) })
    }

    @Test
    fun `a card's alert is its machine's own, else its category's, else the app's, and done cards start silent`() {
        val settings = Settings(alert = Alert.OFF)
        assertEquals(Alert.SILENT, settings.alertOf("enoki", Category.DONE))
        assertEquals(Alert.OFF, settings.alertOf("enoki", Category.WAITING))
        val waiting = settings.category(Category.WAITING, Alert.SOUND)
        assertEquals(Alert.SOUND, waiting.alertOf("enoki", Category.WAITING))
        assertEquals(Alert.OFF, waiting.alertOf("enoki", Category.UNKNOWN))
        val own = waiting.machine("enoki") { it.copy(alert = Alert.SOUND) }
        assertEquals(Alert.SOUND, own.alertOf("enoki", Category.DONE))
        assertEquals(Alert.SILENT, own.alertOf("cremini", Category.DONE))
        assertEquals(Alert.OFF, waiting.category(Category.WAITING, null).alertOf("enoki", Category.WAITING))
    }

    @Test
    fun `a snooze lasts an hour, a right swipe snoozes and a left one dismisses, until changed`() {
        val settings = Settings()
        assertEquals(60 * 60_000L, settings.snooze)
        assertEquals(Swipe.SNOOZE, settings.swipeRight)
        assertEquals(Swipe.DISMISS, settings.swipeLeft)
    }

    @Test
    fun `settings saved before swipes and categories read with their defaults`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"theme":"LIGHT","alert":"SILENT"}""") }
        assertEquals(Settings(theme = Theme.LIGHT, alert = Alert.SILENT), SettingsStore(file).settings.value)
    }

    @Test
    fun `settings outlive the store, follow a machine's new address, and go with it`() {
        val file = File(folder.root, "settings.json")
        val store = SettingsStore(file)
        store.change { it.copy(theme = Theme.LIGHT).machine("enoki") { m -> m.copy(alert = Alert.OFF) } }
        store.change { it.renamed("enoki", "shiitake") }
        assertEquals(Alert.OFF, SettingsStore(file).settings.value.alertOf("shiitake", Category.WAITING))
        store.change { it.without("shiitake") }
        assertEquals(Settings(theme = Theme.LIGHT), SettingsStore(file).settings.value)
    }

    @Test
    fun `settings an unreadable file held are the defaults`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"alert":"LOUD"}""") }
        assertEquals(Settings(), SettingsStore(file).settings.value)
    }
}
