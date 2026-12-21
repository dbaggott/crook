package app.dnbg.crook

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.text.selection.SelectionContainer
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

/** How each [Need] of a machine whose read ended in [fault] is doing, with [phone] as [phoneOnTailnet] has it. */
fun marks(fault: Fault, phone: Boolean?): Map<Need, Mark> {
    val phoneUp = fault.answered || phone == true
    return Need.entries.associateWith { need ->
        val reached = fault.reached
        when {
            need == Need.PHONE -> if (phoneUp) Mark.UP else if (phone == false) Mark.DOWN else Mark.UNKNOWN
            need == fault.down -> Mark.DOWN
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
        Fault.SILENT -> "No connection to it was made in time. The machine may be asleep or off Tailscale, or up with nothing published at port $SERVER_PORT, behind a firewall that drops the connection instead of refusing it" +
            (if (phone == true) "." else ", or this phone may not be reaching Tailscale.") +
            " If Tailscale shows the machine connected, crook setup --serve on it publishes the server."
        Fault.UNPUBLISHED -> "The machine is up, but nothing is published at port $SERVER_PORT. crook setup --serve on it publishes the server."
        Fault.SERVER -> "Tailscale answered for crook's server, which isn't running. crook setup --serve on it starts it again, and its log says why it stopped."
        Fault.STUCK -> "crook's server took the request but didn't answer in time, so it may be stuck. Its log says what it was doing, and crook setup --serve on it restarts it."
        Fault.HERDR -> null
        Fault.REFUSED -> "crook serve turned this phone away. It serves only the Tailscale login it was set up with, at the machine's name then: sign this phone in to that login, or after a rename run crook setup --serve on it again."
        Fault.VERSION -> "crook on the machine and this app are of different versions. The error below says which to update."
        Fault.STRANGER -> "Something answered at port $SERVER_PORT that isn't crook's server. Another service on the machine may have the port."
        Fault.UNKNOWN -> "The error below is all the app has to go on."
    }
}

/**
 * Whether this phone reaches the tailnet, as its machines show: true when one
 * answered, and null when they can't tell. When every one failed with no
 * answer, false if [onVpn] says the app's traffic goes through no VPN, as when
 * Tailscale is off or leaves the app out; null if it does, since that VPN may
 * well be Tailscale's; and when it can't say, false only when several failed.
 */
fun phoneOnTailnet(machines: List<Machine>, onVpn: () -> Boolean?): Boolean? = when {
    machines.any { it.link == Link.Reachable || (it.link as? Link.Failed)?.answered == true } -> true
    machines.isEmpty() || machines.any { (it.link as? Link.Failed)?.answered != false } -> null
    else -> when (onVpn()) {
        false -> false
        true -> null
        null -> if (machines.size > 1) false else null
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
