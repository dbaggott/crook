package app.dnbg.crook

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.width
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.unit.dp

// Hints say where to look, not the steps to take there, which change with the
// machine, the phone and their tools.

enum class Mark(val glyph: String, val word: String) { UP("✓", "up"), DOWN("✗", "down"), UNKNOWN("?", "unknown") }

/**
 * How each [Need] of a machine whose read ended in [fault] is doing. [phone]
 * is whether this phone reaches the tailnet, as the other machines show: true
 * when one answered, false when several failed and none answered, and null
 * when they can't tell.
 */
fun marks(fault: Fault, phone: Boolean?): Map<Need, Mark> {
    val phoneUp = fault.answered || phone == true
    return Need.entries.associateWith { need ->
        val reached = fault.reached
        when {
            need == Need.PHONE -> if (phoneUp) Mark.UP else if (phone == false) Mark.DOWN else Mark.UNKNOWN
            need == fault.down -> if (phoneUp) Mark.DOWN else Mark.UNKNOWN
            reached != null && need <= reached -> Mark.UP
            else -> Mark.UNKNOWN
        }
    }
}

private fun needText(need: Need) = when (need) {
    Need.PHONE -> "Tailscale connected on this phone, with crook allowed to use it"
    Need.MACHINE -> "The machine awake and connected to Tailscale"
    Need.PUBLISHED -> "Tailscale configured to publish crook's server"
    Need.SERVER -> "crook's server running on the machine"
    Need.HERDR -> "Herdr running on the machine"
}

/** Where to look for [fault], with [phone] as [marks] takes it, or null when the checklist says it all. */
fun hintText(fault: Fault, phone: Boolean?): String? = when {
    phone == false && !fault.answered ->
        "No machine answers, so the trouble is likely on this phone. Check that Tailscale is connected, and that its settings for which apps use it let crook through."
    else -> when (fault) {
        Fault.NAME -> "The name doesn't resolve. Check that it is the machine's full Tailscale name" +
            if (phone == true) "." else ", that this phone is connected to Tailscale, and that Tailscale's settings let crook use it."
        Fault.SILENT -> null
        Fault.UNPUBLISHED -> "The machine is up, but nothing is published at port $SERVER_PORT. install.sh --serve on it publishes the server."
        Fault.SERVER -> "Tailscale answered for crook's server, which isn't running. install.sh --serve on it starts it again, and its log says why it stopped."
        Fault.HERDR -> null
        Fault.REFUSED -> "crook serve turned this phone away. It serves only the Tailscale login it was set up with, at the machine's name then: sign this phone in to that login, or after a rename run install.sh --serve on it again."
        Fault.VERSION -> "crook on the machine and this app are of different versions. The error below says which to update."
        Fault.STRANGER -> "Something answered at port $SERVER_PORT that isn't crook's server. Another service on the machine may have the port."
        Fault.UNKNOWN -> "The error below is all the app has to go on."
    }
}

/** What a machine needs for its cards to reach this phone, each marked as [marks] has it, then where to look, then the error itself. */
@Composable
fun MachineHelp(failed: Link.Failed, phone: Boolean?, modifier: Modifier = Modifier) {
    val fault = failed.fault
    Column(modifier, verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text("For its cards to reach this phone, it needs:", style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.onSurfaceVariant)
        for ((need, mark) in marks(fault, phone)) {
            val color = when (mark) {
                Mark.UP -> Health.UP.color
                Mark.DOWN -> MaterialTheme.colorScheme.error
                Mark.UNKNOWN -> MaterialTheme.colorScheme.outline
            }
            Row(Modifier.semantics(mergeDescendants = true) { contentDescription = "${needText(need)}: ${mark.word}" }, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                Text(mark.glyph, Modifier.width(16.dp), color = color, fontWeight = FontWeight.Bold, textAlign = TextAlign.Center, style = MaterialTheme.typography.bodySmall)
                Text(
                    needText(need),
                    style = MaterialTheme.typography.bodySmall,
                    color = if (mark == Mark.DOWN) MaterialTheme.colorScheme.onSurface else MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
        }
        hintText(fault, phone)?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
        SelectionContainer {
            Text(failed.reason, Modifier.padding(top = 4.dp), color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
        }
    }
}
