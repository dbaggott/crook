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
        assertEquals(Alert.SILENT, own.alertOf("enoki"))
        assertEquals("b", own.soundOf("enoki"))
        assertEquals("a", own.soundOf("cremini"))
        assertEquals(all, own.machine("enoki") { it.copy(sound = null) })
    }

    @Test
    fun `settings outlive the store, follow a machine's new address, and go with it`() {
        val file = File(folder.root, "settings.json")
        val store = SettingsStore(file)
        store.change { it.copy(theme = Theme.LIGHT).machine("enoki") { m -> m.copy(alert = Alert.OFF) } }
        store.change { it.renamed("enoki", "shiitake") }
        assertEquals(Alert.OFF, SettingsStore(file).settings.value.alertOf("shiitake"))
        store.change { it.without("shiitake") }
        assertEquals(Settings(theme = Theme.LIGHT), SettingsStore(file).settings.value)
    }

    @Test
    fun `settings an unreadable file held are the defaults`() {
        val file = File(folder.root, "settings.json").apply { writeText("""{"alert":"LOUD"}""") }
        assertEquals(Settings(), SettingsStore(file).settings.value)
    }
}
