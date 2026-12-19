package app.dnbg.crook

import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.updateAndGet
import kotlinx.serialization.SerializationException
import kotlinx.serialization.Serializable

enum class Theme(val label: String) { SYSTEM("System"), LIGHT("Light"), DARK("Dark") }

/** How a card's notification gets the operator's attention. */
enum class Alert(val label: String) { SOUND("Sound"), SILENT("Silent"), OFF("Off") }

/** What a machine changes of how all machines' cards notify: null keeps what all do. */
@Serializable
data class MachineSettings(val alert: Alert? = null, val sound: String? = null)

/**
 * The operator's choices, with [machines] overriding [alert] and [sound] for a
 * machine. A sound is the URI of one Android can play, null for Android's
 * default notification sound.
 */
@Serializable
data class Settings(
    val theme: Theme = Theme.DARK,
    val alert: Alert = Alert.SOUND,
    val sound: String? = null,
    val machines: Map<String, MachineSettings> = emptyMap(),
) {
    fun alertOf(host: String): Alert = machines[host]?.alert ?: alert

    fun soundOf(host: String): String? = machines[host]?.sound ?: sound

    /** Changes [host]'s own settings by [to], and drops them once they change nothing. */
    fun machine(host: String, to: (MachineSettings) -> MachineSettings): Settings {
        val own = to(machines[host] ?: MachineSettings())
        return copy(machines = if (own == MachineSettings()) machines - host else machines + (host to own))
    }

    /** Without [host]'s own settings, as when the machine is removed. */
    fun without(host: String): Settings = copy(machines = machines - host)

    /** With [host]'s own settings moved to [to], as when the machine's address changes. */
    fun renamed(host: String, to: String): Settings = machines[host]?.let { copy(machines = machines - host + (to to it)) } ?: this
}

/** The settings, kept in [file] as they change. */
class SettingsStore(private val file: File) {
    private val state = MutableStateFlow(load())
    val settings: StateFlow<Settings> = state.asStateFlow()

    /** Changes the settings by [to], saves them, and returns what they are now. */
    @Synchronized
    fun change(to: (Settings) -> Settings): Settings {
        val now = state.updateAndGet(to)
        file.replace(wire.encodeToString(Settings.serializer(), now))
        return now
    }

    private fun load(): Settings {
        if (!file.exists()) return Settings()
        return try {
            wire.decodeFromString(Settings.serializer(), file.readText())
        } catch (_: SerializationException) {
            // Written by a version of the app whose settings this one can't read.
            Settings()
        }
    }
}
