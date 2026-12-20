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
    fun `a machine's own settings override all machines', category by category, and go once they change nothing`() {
        val all = Settings(sound = "a").alerting(Category.WAITING, Alert.SILENT)
        val own = all.machine("enoki") { it.copy(sound = "b").alerting(Category.DONE, Alert.SOUND) }
        assertEquals(Alert.SILENT, own.alertOf("enoki", Category.WAITING))
        assertEquals(Alert.SOUND, own.alertOf("enoki", Category.DONE))
        assertEquals(Alert.SILENT, own.alertOf("cremini", Category.DONE))
        assertEquals("b", own.soundOf("enoki"))
        assertEquals("a", own.soundOf("cremini"))
        assertEquals(all, own.machine("enoki") { it.copy(sound = null).alerting(Category.DONE, null) })
    }

    @Test
    fun `cards waiting on the operator and stopped ones sound, and usage-limit and done ones are silent, until changed`() {
        val settings = Settings()
        assertEquals(Alert.SOUND, settings.alertOf("enoki", Category.WAITING))
        assertEquals(Alert.SOUND, settings.alertOf("enoki", Category.UNKNOWN))
        assertEquals(Alert.SILENT, settings.alertOf("enoki", Category.LIMITED))
        assertEquals(Alert.SILENT, settings.alertOf("enoki", Category.DONE))
        assertEquals(Alert.OFF, settings.alerting(Category.DONE, Alert.OFF).alertOf("enoki", Category.DONE))
    }

    @Test
    fun `a snooze lasts 20 minutes, a right swipe snoozes and a left one dismisses, until changed`() {
        val settings = Settings()
        assertEquals(20 * 60_000L, settings.snooze)
        assertEquals(Swipe.SNOOZE, settings.swipeRight)
        assertEquals(Swipe.DISMISS, settings.swipeLeft)
    }

    @Test
    fun `a snooze length reads in hours when it is whole hours, and in minutes otherwise`() {
        assertEquals("1 minute", lengthText(MINUTE))
        assertEquals("20 minutes", lengthText(20 * MINUTE))
        assertEquals("90 minutes", lengthText(90 * MINUTE))
        assertEquals("1 hour", lengthText(HOUR))
        assertEquals("4 hours", lengthText(4 * HOUR))
    }

    @Test
    fun `an alert saved before alerts were by category holds for every category, for all machines and for one`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"alert":"OFF","machines":{"enoki":{"alert":"SILENT","sound":"b"}}}""") }
        val settings = SettingsStore(file).settings.value
        assertEquals(Category.entries.map { Alert.OFF }, Category.entries.map { settings.alertOf("cremini", it) })
        assertEquals(Category.entries.map { Alert.SILENT }, Category.entries.map { settings.alertOf("enoki", it) })
        assertEquals("b", settings.soundOf("enoki"))
    }

    @Test
    fun `a category the saved alerts predate alerts as it does to start with`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"alerts":{"WAITING":"OFF","UNKNOWN":"OFF","DONE":"OFF"}}""") }
        val settings = SettingsStore(file).settings.value
        assertEquals(Alert.OFF, settings.alertOf("enoki", Category.WAITING))
        assertEquals(Alert.SILENT, settings.alertOf("enoki", Category.LIMITED))
    }

    @Test
    fun `settings saved before swipes and categories read with their defaults`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"theme":"LIGHT","sound":"a"}""") }
        assertEquals(Settings(theme = Theme.LIGHT, sound = "a"), SettingsStore(file).settings.value)
    }

    @Test
    fun `settings outlive the store, follow a machine's new address, and go with it`() {
        val file = File(folder.root, "settings.json")
        val store = SettingsStore(file)
        store.change { it.copy(theme = Theme.LIGHT).machine("enoki") { m -> m.alerting(Category.WAITING, Alert.OFF) } }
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
