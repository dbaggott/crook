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
enum class Alert(val label: String, val description: String) {
    SOUND("Sound", "Makes a sound and shows at the top of the screen"),
    SILENT("Silent", "Shows in the notification shade without a sound"),
    OFF("Off", "No notifications: cards show only in the app"),
}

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
    val theme: Theme = Theme.SYSTEM,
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
}

/** The settings, kept in [file] as they change. */
class SettingsStore(private val file: File) {
    private val state = MutableStateFlow(load())
    val settings: StateFlow<Settings> = state.asStateFlow()

    /** Changes the settings by [to], and returns what they are now. */
    fun change(to: (Settings) -> Settings): Settings = state.updateAndGet(to).also(::save)

    /** Drops [host]'s override, as when the machine is removed. */
    fun forget(host: String) {
        change { it.copy(machines = it.machines - host) }
    }

    /** Moves [host]'s override to [to], as when the machine's address changes. */
    fun rename(host: String, to: String) {
        change { s -> s.machines[host]?.let { s.copy(machines = s.machines - host + (to to it)) } ?: s }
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

    @Synchronized
    private fun save(settings: Settings) = file.replace(wire.encodeToString(Settings.serializer(), settings))
}
