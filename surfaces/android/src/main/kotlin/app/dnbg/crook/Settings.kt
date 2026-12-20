package app.dnbg.crook

import java.io.File
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.updateAndGet
import kotlinx.serialization.Serializable
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonObject

enum class Theme(val label: String) { SYSTEM("System"), LIGHT("Light"), DARK("Dark") }

/** How a card's notification gets the operator's attention. */
enum class Alert(val label: String) { SOUND("Sound"), SILENT("Silent"), OFF("Off") }

/** What a swipe across a card does. */
enum class Swipe(val label: String) { SNOOZE("Snooze"), DISMISS("Dismiss"), NONE("Nothing") }

/**
 * The choices of how long without input counts as away. A Mac reports away
 * after presence.AwayAfter, in core/presence, so none is shorter than that.
 */
val AWAY_AFTER = listOf(2, 5, 10, 15).map { it * MINUTE }

/** How each category of card alerts to start with: those that need no answer, silently. */
private val DEFAULT_ALERTS = mapOf(
    Category.WAITING to Alert.SOUND,
    Category.UNKNOWN to Alert.SOUND,
    Category.LIMITED to Alert.SILENT,
    Category.DONE to Alert.SILENT,
)

/** [alerts] with [category]'s set to [alert], or taken out when that is null. */
private fun alerting(alerts: Map<Category, Alert>, category: Category, alert: Alert?) =
    if (alert == null) alerts - category else alerts + (category to alert)

/** What a machine changes of how all machines' cards notify, by category: what it leaves out is as all do. */
@Serializable
data class MachineSettings(val alerts: Map<Category, Alert> = emptyMap(), val sound: String? = null) {
    /** With [category]'s own alert set to [alert], or, when that is null, to all machines'. */
    fun alerting(category: Category, alert: Alert?) = copy(alerts = alerting(alerts, category, alert))
}

/**
 * The operator's choices. A card's alert is its machine's own for its
 * category in [machines], else its category's in [alerts]; its sound is its
 * machine's own, else [sound]. A sound is the URI of one Android can play,
 * null for Android's default notification sound. [snooze] is how long a
 * swipe's or a notification's Snooze lasts, in milliseconds.
 * [quietAtComputer] has cards post silently while a machine says someone is
 * at it, with the operator counted as away after [awayAfter] without input,
 * one of [AWAY_AFTER], in milliseconds.
 */
@Serializable
data class Settings(
    val theme: Theme = Theme.DARK,
    val alerts: Map<Category, Alert> = DEFAULT_ALERTS,
    val sound: String? = null,
    val machines: Map<String, MachineSettings> = emptyMap(),
    val swipeRight: Swipe = Swipe.SNOOZE,
    val swipeLeft: Swipe = Swipe.DISMISS,
    val snooze: Long = 20 * MINUTE,
    val quietAtComputer: Boolean = true,
    val awayAfter: Long = 5 * MINUTE,
) {
    // A category the saved settings predate alerts as it does to start with.
    fun alertOf(category: Category): Alert = alerts[category] ?: DEFAULT_ALERTS.getValue(category)

    fun alertOf(host: String, category: Category): Alert = machines[host]?.alerts?.get(category) ?: alertOf(category)

    fun alertOf(host: String, card: Item): Alert = alertOf(host, categoryOf(card))

    /** Whether some card of [host] notifies with a sound. */
    fun sounds(host: String): Boolean = Category.entries.any { alertOf(host, it) == Alert.SOUND }

    /** With all machines' alert for [category] set to [alert]. */
    fun alerting(category: Category, alert: Alert): Settings = copy(alerts = alerting(alerts, category, alert))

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

/**
 * [saved] with an alert saved before alerts were by category, by all machines
 * or by one, as that alert for every category, so that a muted one stays muted.
 */
private fun byCategory(saved: JsonObject): JsonObject {
    fun folded(o: JsonObject): JsonObject {
        val alert = o["alert"] ?: return o
        return JsonObject(o - "alert" + ("alerts" to JsonObject(Category.entries.associate { it.name to alert })))
    }
    val machines = (saved["machines"] as? JsonObject)?.let { all -> JsonObject(all.mapValues { (_, m) -> (m as? JsonObject)?.let(::folded) ?: m }) }
    return folded(if (machines == null) saved else JsonObject(saved + ("machines" to machines)))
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
            wire.decodeFromJsonElement(Settings.serializer(), byCategory(wire.parseToJsonElement(file.readText()).jsonObject))
        } catch (_: IllegalArgumentException) {
            // Written by a version of the app whose settings this one can't read.
            Settings()
        }
    }
}
