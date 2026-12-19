package app.dnbg.crook

import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.selectable
import androidx.compose.material3.Card
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.RadioButton
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.unit.dp

/** The Settings tab: the theme, how cards notify, and how each machine's cards notify. */
@Composable
fun SettingsList(machines: List<Machine>, on: SettingsHandlers, notifying: Boolean) {
    val settings = on.settings
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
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
                Alert.entries.forEach { alert ->
                    Row(
                        Modifier.fillMaxWidth()
                            .selectable(settings.alert == alert, role = Role.RadioButton) { on.change { it.copy(alert = alert) } }
                            .padding(horizontal = 8.dp, vertical = 4.dp),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(settings.alert == alert, onClick = null, Modifier.padding(8.dp))
                        Column(Modifier.padding(start = 8.dp)) {
                            Text(alert.label, style = MaterialTheme.typography.bodyLarge)
                            Muted(alert.description)
                        }
                    }
                }
                HorizontalDivider()
                Column(
                    Modifier.fillMaxWidth().clickable(onClick = on.chooseSound).padding(horizontal = 16.dp, vertical = 12.dp),
                ) {
                    Text("Sound and vibration", style = MaterialTheme.typography.bodyLarge)
                    Muted("Choose them in Android's settings")
                }
            }
        }
        if (machines.isNotEmpty()) {
            item {
                Column {
                    Heading("Machines")
                    Muted("A machine can notify differently from the rest, or be silenced.", Modifier.padding(horizontal = 8.dp))
                }
            }
            item {
                Card(Modifier.fillMaxWidth()) {
                    machines.sortedBy { it.host }.forEachIndexed { i, machine ->
                        if (i > 0) HorizontalDivider()
                        MachineAlert(machine.host, settings) { alert ->
                            on.change { s -> s.copy(machines = if (alert == null) s.machines - machine.host else s.machines + (machine.host to alert)) }
                        }
                    }
                }
            }
        }
    }
}

@Composable
private fun Heading(text: String) =
    Text(text, Modifier.padding(start = 8.dp, top = 12.dp, bottom = 4.dp), color = MaterialTheme.colorScheme.primary, style = MaterialTheme.typography.labelLarge)

/** A machine and how its cards notify, which [onPick] changes: null is as all machines do. */
@Composable
private fun MachineAlert(host: String, settings: Settings, onPick: (Alert?) -> Unit) {
    val own = settings.machines[host]
    var open by remember { mutableStateOf(false) }
    Row(Modifier.fillMaxWidth().padding(start = 16.dp, end = 8.dp, top = 4.dp, bottom = 4.dp), verticalAlignment = Alignment.CenterVertically) {
        Column(Modifier.weight(1f)) {
            Text(machineName(host), style = MaterialTheme.typography.bodyLarge)
            Muted(host)
        }
        Box {
            TextButton({ open = true }) { Text(own?.label ?: "Default (${settings.alert.label})") }
            DropdownMenu(open, { open = false }) {
                DropdownMenuItem({ Text("Default (${settings.alert.label})") }, { onPick(null); open = false })
                Alert.entries.forEach { alert ->
                    DropdownMenuItem({ Text(alert.label) }, { onPick(alert); open = false })
                }
            }
        }
    }
}
