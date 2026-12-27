package app.dnbg.crook

import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.semantics.LiveRegionMode
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.liveRegion
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.repeatOnLifecycle
import kotlinx.coroutines.delay

private const val READ_MILLIS = 5_000L

/** The Assistant tab: the switch and the operator's words for the assistant on every machine, how it is on each, and what it did. */
@Composable
fun AssistantList(machines: List<Machine>, assistants: Assistants) {
    val owner = LocalLifecycleOwner.current
    val hosts = machines.map { it.host }.sorted()
    LaunchedEffect(assistants, hosts) {
        owner.repeatOnLifecycle(Lifecycle.State.STARTED) {
            while (true) {
                assistants.read()
                delay(READ_MILLIS)
            }
        }
    }
    val draft = assistants.draft
    val focus = LocalFocusManager.current
    // A tap beside a text field lets go of it, as in the settings.
    LazyColumn(Modifier.fillMaxSize().pointerInput(Unit) { detectTapGestures { focus.clearFocus() } }, contentPadding = PaddingValues(8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        item {
            Card(Modifier.fillMaxWidth()) {
                Row(
                    Modifier.fillMaxWidth()
                        .toggleable(assistants.on, enabled = draft != null, role = Role.Switch, onValueChange = assistants::turn)
                        .padding(horizontal = 16.dp, vertical = 12.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Text("Answer my agents for me, on all my machines", Modifier.weight(1f), style = MaterialTheme.typography.bodyLarge)
                    Switch(assistants.on, onCheckedChange = null, Modifier.padding(start = 8.dp), enabled = draft != null)
                }
                Column(Modifier.fillMaxWidth().padding(start = 16.dp, end = 16.dp, bottom = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    assistants.refused?.let {
                        Text(it, Modifier.semantics { liveRegion = LiveRegionMode.Polite }, color = MaterialTheme.colorScheme.error, style = MaterialTheme.typography.bodySmall)
                    }
                    OutlinedTextField(
                        draft?.instructions.orEmpty(),
                        { assistants.type(draft!!.copy(instructions = it)) },
                        Modifier.fillMaxWidth(),
                        enabled = draft != null,
                        label = { Text("What it may answer, and how") },
                        placeholder = { Text("Use your judgment on naming and tests. Leave product choices to me.") },
                        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
                        minLines = 3,
                    )
                    OutlinedTextField(
                        draft?.repos.orEmpty(),
                        { assistants.type(draft!!.copy(repos = it)) },
                        Modifier.fillMaxWidth(),
                        enabled = draft != null,
                        label = { Text("Repos where it may merge") },
                        placeholder = { Text("owner/name") },
                        supportingText = { Text("What an agent asks to merge, one repo on each line") },
                        keyboardOptions = KeyboardOptions(KeyboardCapitalization.None, autoCorrectEnabled = false, keyboardType = KeyboardType.Uri),
                    )
                    if (assistants.words?.waitSeconds != null) {
                        OutlinedTextField(
                            draft?.wait.orEmpty(),
                            { assistants.type(draft!!.copy(wait = it.filter(Char::isDigit).take(4))) },
                            Modifier.fillMaxWidth(),
                            enabled = draft != null,
                            label = { Text("Seconds a card may wait for it") },
                            supportingText = { Text("You see the card then, or as soon as it is left to you. Up to $MAX_WAIT") },
                            keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Number),
                            singleLine = true,
                        )
                    }
                    if (assistants.unsaved) Button(assistants::save, enabled = !assistants.busy) { Text("Save") }
                    Muted(
                        "It answers a card only where your words cover it, and leaves the rest to you. Agents are told that the answer is not yours. " +
                            "Each card, with what the agent said, goes to Claude under your login and counts as your usage, unless you named another program in crook's config.",
                    )
                }
            }
        }
        item { Heading("Machines") }
        item {
            Card(Modifier.fillMaxWidth()) {
                Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    hosts.forEach { host ->
                        Column {
                            Text(machineName(host), style = MaterialTheme.typography.bodyLarge)
                            Muted(assistantLine(assistants.answer(host), assistants.words))
                        }
                    }
                }
            }
        }
        val acts = assistants.acts
        if (acts.isNotEmpty()) item { Heading("What it did") }
        items(acts) { (host, act) -> ActCard(host, act) }
    }
}

@Composable
private fun ActCard(host: String, act: AssistantAct) {
    Card(Modifier.fillMaxWidth()) {
        Column(Modifier.fillMaxWidth().padding(horizontal = 16.dp, vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Muted("${act.about} · ${machineName(host)} · ${timeText(act.atMs)}")
            Text(act.asked.joinToString("\n"))
            Text(act.did ?: "Left for you", fontWeight = FontWeight.Bold, color = if (act.did != null) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant)
            Text(act.why, style = MaterialTheme.typography.bodyMedium)
        }
    }
}
