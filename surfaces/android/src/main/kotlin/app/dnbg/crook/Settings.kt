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

/** The operator's choices, with [machines] overriding [alert] for a machine. */
@Serializable
data class Settings(
    val theme: Theme = Theme.SYSTEM,
    val alert: Alert = Alert.SOUND,
    val machines: Map<String, Alert> = emptyMap(),
) {
    fun alertOf(host: String): Alert = machines[host] ?: alert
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
