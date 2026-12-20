package app.dnbg.crook

import android.app.Activity
import android.content.Intent
import android.media.RingtoneManager
import android.net.Uri
import android.provider.Settings as AndroidSettings
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.LocalMinimumInteractiveComponentSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.core.content.IntentCompat

/** The Settings tab: the theme, what a swipe does, how cards notify, by category, how each machine's cards notify, and the app's version. */
@Composable
fun SettingsList(machines: List<Machine>, on: SettingsHandlers, notifying: Boolean) {
    val settings = on.settings
    val pickSound = rememberSoundPicker { host, sound ->
        on.change { s -> if (host == null) s.copy(sound = sound) else s.machine(host) { it.copy(sound = sound) } }
    }
    val focus = LocalFocusManager.current
    // A tap beside a text field lets go of it: with a hardware keyboard, no keyboard shows its Done.
    LazyColumn(Modifier.fillMaxSize().pointerInput(Unit) { detectTapGestures { focus.clearFocus() } }, contentPadding = PaddingValues(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item { Heading("Theme") }
        item {
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth().padding(horizontal = 8.dp)) {
                Theme.entries.forEachIndexed { i, theme ->
                    SegmentedButton(
                        selected = settings.theme == theme,
                        onClick = { on.change { it.copy(theme = theme) } },
                        shape = SegmentedButtonDefaults.itemShape(i, Theme.entries.size),
                    ) { Text(theme.label) }
                }
            }
        }
        item { Heading("Cards") }
        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 8.dp)) {
                    ChoiceRow("Swipe right", settings.swipeRight.label, Swipe.entries.map { swipe -> swipe.label to { on.change { it.copy(swipeRight = swipe) } } })
                    ChoiceRow("Swipe left", settings.swipeLeft.label, Swipe.entries.map { swipe -> swipe.label to { on.change { it.copy(swipeLeft = swipe) } } })
                    SnoozeRow(settings.snooze) { millis -> on.change { it.copy(snooze = millis) } }
                }
            }
        }
        item { Heading("Notifications") }
        item {
            Card(Modifier.fillMaxWidth()) {
                if (!notifying) {
                    Text(
                        "Android doesn't show this app's notifications. Allow them in Android's settings for this app.",
                        Modifier.padding(start = 16.dp, end = 16.dp, top = 12.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
                Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 8.dp, bottom = 8.dp)) {
                    Category.entries.forEach { category ->
                        ChoiceRow(
                            category.label,
                            settings.alertOf(category).label,
                            Alert.entries.map { alert -> alert.label to { on.change { it.alerting(category, alert) } } },
                        )
                    }
                }
                HorizontalDivider()
                Column(
                    Modifier.fillMaxWidth().clickable { pickSound(null, settings.sound, "Sound for cards") }.padding(horizontal = 16.dp, vertical = 12.dp),
                ) {
                    Text("Sound", style = MaterialTheme.typography.bodyLarge)
                    Muted(on.soundTitle(settings.sound))
                }
                HorizontalDivider()
                Row(
                    Modifier.fillMaxWidth()
                        .toggleable(settings.quietAtComputer, role = Role.Switch) { quiet -> on.change { it.copy(quietAtComputer = quiet) } }
                        .padding(horizontal = 16.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Column(Modifier.weight(1f)) {
                        Text("Quiet while I'm at my computer", style = MaterialTheme.typography.bodyLarge)
                        Muted("Cards post silently while a Mac running crook serve is in use, and one sounds when you leave it")
                    }
                    Switch(settings.quietAtComputer, onCheckedChange = null, Modifier.padding(start = 8.dp))
                }
                Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, bottom = 8.dp)) {
                    ChoiceRow(
                        "Away after",
                        minutesText(settings.awayAfter),
                        AWAY_AFTER.map { after -> minutesText(after) to { on.change { it.copy(awayAfter = after) } } },
                        muted = !settings.quietAtComputer,
                    )
                }
                HorizontalDivider()
                Column(Modifier.fillMaxWidth().clickable(onClick = on.more).padding(horizontal = 16.dp, vertical = 12.dp)) {
                    Text("Vibration and more", style = MaterialTheme.typography.bodyLarge)
                    Muted("In Android's settings")
                }
            }
        }
        if (machines.isNotEmpty()) {
            item { Heading("Machines") }
            item {
                Card(Modifier.fillMaxWidth()) {
                    machines.sortedBy { it.host }.forEachIndexed { i, machine ->
                        if (i > 0) HorizontalDivider()
                        MachineSettingsRow(
                            machine.host,
                            settings,
                            on.soundTitle,
                            onAlert = { category, alert -> on.change { s -> s.machine(machine.host) { it.alerting(category, alert) } } },
                            onSound = { sound -> on.change { s -> s.machine(machine.host) { it.copy(sound = sound) } } },
                            onPickSound = { pickSound(machine.host, settings.soundOf(machine.host), "Sound for ${machineName(machine.host)}") },
                        )
                    }
                }
            }
        }
        item { Heading("About") }
        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp)) {
                    Text("Version", style = MaterialTheme.typography.bodyLarge)
                    // The release's X.Y.Z, as `crook version` prints it, or dev for a build that is not a release.
                    Muted(appVersion())
                }
            }
        }
    }
}

@Composable
private fun appVersion(): String {
    val context = LocalContext.current
    return remember(context) { context.packageManager.getPackageInfo(context.packageName, 0).versionName.orEmpty() }
}

@Composable
private fun Heading(text: String) =
    Text(text, Modifier.padding(start = 8.dp, top = 12.dp, bottom = 4.dp), color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.labelLarge)

/**
 * A machine and how its cards of each category notify: [onAlert] and [onSound]
 * change that, and null is as all machines do.
 */
@Composable
private fun MachineSettingsRow(
    host: String,
    settings: Settings,
    soundTitle: (String?) -> String,
    onAlert: (Category, Alert?) -> Unit,
    onSound: (String?) -> Unit,
    onPickSound: () -> Unit,
) {
    val own = settings.machines[host] ?: MachineSettings()
    val all = "Uses app default"
    Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 12.dp, bottom = 8.dp)) {
        MachineTitle(host)
        Category.entries.forEach { category ->
            ChoiceRow(
                category.label,
                own.alerts[category]?.label ?: all,
                listOf(all to { onAlert(category, null) }) + Alert.entries.map { alert -> alert.label to { onAlert(category, alert) } },
                muted = true,
            )
        }
        if (settings.sounds(host)) {
            ChoiceRow("Sound", own.sound?.let(soundTitle) ?: all, listOf(all to { onSound(null) }, "Choose…" to onPickSound), muted = true)
        }
    }
}

/**
 * How long a swiped or notification snooze lasts, [millis], typed in minutes.
 * The number goes to [onChange] when the field is let go of, so that the
 * numbers on the way to it are not kept; one it can't take shows [millis] again.
 */
@Composable
private fun SnoozeRow(millis: Long, onChange: (Long) -> Unit) {
    val saved = (millis / MINUTE).toString()
    var text by rememberSaveable { mutableStateOf(saved) }
    val minutes = text.toIntOrNull()?.takeIf { it in 1..MAX_SNOOZE_MINUTES }
    val focus = LocalFocusManager.current
    val letGo by rememberUpdatedState {
        if (minutes == null) text = saved else if (minutes * MINUTE != millis) onChange(minutes * MINUTE)
    }
    // Leaving the tab lets go of it too.
    DisposableEffect(Unit) { onDispose { letGo() } }
    Row(verticalAlignment = Alignment.CenterVertically) {
        Text("Snooze for", Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        OutlinedTextField(
            text,
            { typed -> text = typed.filter(Char::isDigit).take(5) },
            Modifier.width(140.dp).padding(end = 8.dp).onFocusChanged { if (!it.isFocused) letGo() },
            suffix = { Text("min") },
            supportingText = if (minutes != null) null else { { Text("1 to $MAX_SNOOZE_MINUTES") } },
            isError = minutes == null,
            singleLine = true,
            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number, imeAction = ImeAction.Done),
            keyboardActions = KeyboardActions(onDone = { focus.clearFocus() }),
        )
    }
}

/** [millis] as a number of minutes, such as "5 min". */
private fun minutesText(millis: Long) = "${millis / MINUTE} min"

/** [label], quieter when [muted], and beside it a [Choice]. */
@Composable
private fun ChoiceRow(label: String, current: String, options: List<Pair<String, () -> Unit>>, muted: Boolean = false) {
    Row(verticalAlignment = Alignment.CenterVertically) {
        if (muted) Muted(label, Modifier.weight(1f)) else Text(label, Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
        Choice(current, options)
    }
}

/** A button showing [current], which opens a menu of [options], each a label and what picking it does. */
@Composable
private fun Choice(current: String, options: List<Pair<String, () -> Unit>>) {
    var open by remember { mutableStateOf(false) }
    Box {
        // Laid out smaller than Material's touch target, so that a machine's rows sit close: Compose still takes a touch that near it.
        CompositionLocalProvider(LocalMinimumInteractiveComponentSize provides Dp.Unspecified) {
            TextButton({ open = true }, Modifier.heightIn(min = 36.dp), contentPadding = PaddingValues(horizontal = 12.dp)) { Text(current) }
        }
        DropdownMenu(open, { open = false }) {
            options.forEach { (label, pick) -> DropdownMenuItem({ Text(label) }, { pick(); open = false }) }
        }
    }
}

/**
 * Android's picker of notification sounds: calling the result with a host, or
 * null for all machines, the sound it has now and the picker's title, has
 * [onPicked] take the sound picked. Android's default sound is null.
 */
@Composable
private fun rememberSoundPicker(onPicked: (host: String?, sound: String?) -> Unit): (String?, String?, String) -> Unit {
    // Which machine the picker is open for: "" for all of them.
    var picking by rememberSaveable { mutableStateOf<String?>(null) }
    val launcher = rememberLauncherForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        val host = picking
        picking = null
        if (host == null || result.resultCode != Activity.RESULT_OK) return@rememberLauncherForActivityResult
        val uri = result.data?.let { IntentCompat.getParcelableExtra(it, RingtoneManager.EXTRA_RINGTONE_PICKED_URI, Uri::class.java) } ?: return@rememberLauncherForActivityResult
        val sound = uri.toString().takeIf { uri != AndroidSettings.System.DEFAULT_NOTIFICATION_URI }
        onPicked(host.ifEmpty { null }, sound)
    }
    return { host, sound, title ->
        picking = host ?: ""
        launcher.launch(
            Intent(RingtoneManager.ACTION_RINGTONE_PICKER)
                .putExtra(RingtoneManager.EXTRA_RINGTONE_TYPE, RingtoneManager.TYPE_NOTIFICATION)
                .putExtra(RingtoneManager.EXTRA_RINGTONE_SHOW_DEFAULT, true)
                .putExtra(RingtoneManager.EXTRA_RINGTONE_SHOW_SILENT, false)
                .putExtra(RingtoneManager.EXTRA_RINGTONE_EXISTING_URI, sound?.let(Uri::parse) ?: AndroidSettings.System.DEFAULT_NOTIFICATION_URI)
                .putExtra(RingtoneManager.EXTRA_RINGTONE_TITLE, title),
        )
    }
}
