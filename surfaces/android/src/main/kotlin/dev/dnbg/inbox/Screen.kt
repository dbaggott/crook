package dev.dnbg.inbox

import android.text.format.DateUtils
import androidx.activity.compose.BackHandler
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.Button
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.clipRect
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp

typealias OnPress = (host: String, item: Item, action: Action, input: String?) -> Unit
typealias OnDraft = (host: String, item: Item, action: Action, text: String) -> Unit

@Composable
fun InboxTheme(content: @Composable () -> Unit) {
    val context = LocalContext.current
    MaterialTheme(
        colorScheme = if (isSystemInDarkTheme()) dynamicDarkColorScheme(context) else dynamicLightColorScheme(context),
        content = content,
    )
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
fun InboxScreen(
    machines: List<Machine>,
    onAdd: (host: String) -> Unit,
    onRemove: (host: String) -> Unit,
    onPress: OnPress,
    onDraft: OnDraft,
    onDismiss: (host: String, unsent: Unsent) -> Unit,
) {
    var editing by rememberSaveable { mutableStateOf(false) }
    val showMachines = editing || machines.isEmpty()
    val groups = queue(machines)
    BackHandler(enabled = editing) { editing = false }
    Scaffold(
        topBar = {
            TopAppBar(
                title = {
                    val count = groups.sumOf { it.cards.size }
                    Text(if (showMachines) "Machines" else if (count > 0) "Inbox ($count)" else "Inbox")
                },
                actions = {
                    if (machines.isNotEmpty()) {
                        TextButton(onClick = { editing = !editing }) { Text(if (editing) "Done" else "Machines") }
                    }
                },
            )
        },
    ) { insets ->
        Box(Modifier.padding(insets).imePadding().fillMaxSize()) {
            if (showMachines) MachineList(machines, onAdd, onRemove) else Queue(machines, groups, onPress, onDraft, onDismiss)
        }
    }
}

@Composable
private fun MachineList(machines: List<Machine>, onAdd: (String) -> Unit, onRemove: (String) -> Unit) {
    var typed by rememberSaveable { mutableStateOf("") }
    val host = hostOf(typed)
    val add = {
        if (host != null) {
            onAdd(host)
            typed = ""
        }
    }
    LazyColumn(contentPadding = PaddingValues(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        items(machines, key = { it.host }) { machine ->
            Row(verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f)) {
                    Text(machine.host)
                    Muted(linkText(machine) ?: "Connected")
                }
                TextButton(onClick = { onRemove(machine.host) }) { Text("Remove") }
            }
        }
        item {
            OutlinedTextField(
                value = typed,
                onValueChange = { typed = it },
                modifier = Modifier.fillMaxWidth(),
                singleLine = true,
                label = { Text("Machine's Tailscale name") },
                placeholder = { Text("mac.tail1234.ts.net") },
                supportingText = { Text("Its full name, from the Tailscale app. The machine must run the inbox server.") },
                keyboardOptions = KeyboardOptions(
                    capitalization = KeyboardCapitalization.None,
                    autoCorrectEnabled = false,
                    keyboardType = KeyboardType.Uri,
                    imeAction = ImeAction.Done,
                ),
                keyboardActions = KeyboardActions(onDone = { add() }),
            )
        }
        item { Button(onClick = add, enabled = host != null) { Text("Add") } }
    }
}

@Composable
private fun Queue(machines: List<Machine>, groups: List<Group>, onPress: OnPress, onDraft: OnDraft, onDismiss: (String, Unsent) -> Unit) {
    val list = rememberLazyListState()
    val away = machines.filter { it.link != Link.Reachable }
    val unsent = machines.flatMap { machine -> machine.left.map { machine.host to it } }
    val keys = unsent.map(::unsentKey) + away.map(::itemKey) + groups.flatMap { group -> listOf(itemKey(group)) + group.cards.map(::itemKey) }
    val moves = rememberMoves(list, keys.toSet())
    StayAtTop(list, keys.firstOrNull())
    LazyColumn(
        Modifier.fillMaxSize().nestedScroll(moves.scrolling),
        list,
        contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp),
    ) {
        items(unsent, key = ::unsentKey) { of ->
            val (host, what) = of
            UnsentLine(host, what, rememberButtonMoves(moves, unsentKey(of), setOf("dismiss"))) { onDismiss(host, what) }
        }
        items(away, key = ::itemKey) { machine ->
            val failed = machine.link is Link.Failed
            Text(
                "${machineName(machine.host)}: ${linkText(machine)}",
                Modifier.padding(start = 8.dp, end = 8.dp, bottom = 8.dp),
                style = MaterialTheme.typography.bodySmall,
                color = if (failed) MaterialTheme.colorScheme.error else MaterialTheme.colorScheme.onSurfaceVariant,
            )
        }
        if (groups.isEmpty() && unsent.isEmpty() && machines.all { it.link == Link.Reachable }) {
            item {
                Box(Modifier.fillParentMaxSize(), contentAlignment = Alignment.Center) { Muted("Nothing waiting") }
            }
        }
        for (group in groups) {
            val machine = machines.first { it.host == group.key.host }
            item(key = itemKey(group)) {
                AgentBox(top = true) { GroupHeader(group, machine, moves, onPress, onDraft) }
            }
            items(group.cards, key = ::itemKey) {
                AgentBox(bottom = it == group.cards.last()) { ItemCard(it, moves, onPress, onDraft) }
            }
        }
    }
}

/** Keeps a list that is at its top there when its [first] item changes. By itself it stays at the item that was first. */
@Composable
private fun StayAtTop(list: LazyListState, first: Any?) {
    DisposableEffect(list, first) {
        if (list.firstVisibleItemIndex == 0 && list.firstVisibleItemScrollOffset == 0) list.requestScrollToItem(0)
        onDispose {}
    }
}

private fun unsentKey(of: Pair<String, Unsent>) = "unsent ${of.first} ${of.second.number}"
private fun itemKey(machine: Machine) = "machine ${machine.host}"
private fun itemKey(group: Group) = "agent ${group.key}"
private fun itemKey(card: Card) = "card ${card.key}"

/** What was not sent, or did nothing, on a card that has left the list, with its text to copy. */
@Composable
private fun UnsentLine(host: String, unsent: Unsent, moves: ButtonMoves, onDismiss: () -> Unit) {
    Card(
        moves.itself.fillMaxWidth().padding(bottom = 12.dp),
        colors = CardDefaults.cardColors(MaterialTheme.colorScheme.errorContainer),
    ) {
        Row(Modifier.padding(start = 16.dp)) {
            Column(Modifier.weight(1f).padding(vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("${unsent.agent} · ${machineName(host)}", style = MaterialTheme.typography.titleSmall)
                Text("${unsent.label}: ${unsent.reason ?: "not sent before the card left the list"}", style = MaterialTheme.typography.bodySmall)
                if (unsent.text != null) SelectionContainer { Text(unsent.text, style = MaterialTheme.typography.bodyMedium) }
            }
            IconButton(onDismiss, moves.button("dismiss")) {
                Icon(painterResource(R.drawable.dismiss), "Dismiss", Modifier.size(20.dp))
            }
        }
    }
}

/**
 * A part of the box that holds an agent's header and its cards. The header and
 * each card are items of the list of their own, so each draws its part: the
 * first the box's [top], the last its [bottom] and the space to the next agent.
 */
@Composable
private fun AgentBox(top: Boolean = false, bottom: Boolean = false, content: @Composable () -> Unit) {
    val fill = MaterialTheme.colorScheme.surfaceContainerHigh
    val line = MaterialTheme.colorScheme.outline
    Box(
        Modifier
            .padding(bottom = if (bottom) 20.dp else 0.dp)
            .fillMaxWidth()
            .drawBehind {
                // The whole box's outline, of which only this part is in view.
                val round = 20.dp.toPx()
                val width = 1.dp.toPx()
                val above = if (top) width / 2 else -2 * round
                val below = if (bottom) size.height - width / 2 else size.height + 2 * round
                val box = Size(size.width - width, below - above)
                clipRect {
                    drawRoundRect(fill, Offset(width / 2, above), box, CornerRadius(round))
                    drawRoundRect(line, Offset(width / 2, above), box, CornerRadius(round), Stroke(width))
                }
            }
            .padding(start = 8.dp, end = 8.dp, bottom = 8.dp),
    ) { content() }
}

/** An agent: its status, title and place, with its own buttons beside them, lighter than its cards'. */
@Composable
private fun GroupHeader(group: Group, machine: Machine, moves: Moves, onPress: OnPress, onDraft: OnDraft) {
    val buttons = rememberButtons(group.key.host, group.agent, group.actionItem, group.actions, group.enabled, group.press, group.drafts, rememberButtonMoves(moves, itemKey(group), group.actions.ids()), onPress, onDraft)
    Column(buttons.moves.itself.padding(start = 8.dp, top = 8.dp)) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(Modifier.size(8.dp).background(statusColor(group.agent.status), CircleShape))
            Column(Modifier.weight(1f).padding(start = 8.dp)) {
                Text(agentTitle(group.agent), style = MaterialTheme.typography.titleMedium)
                Muted(placeLine(group.key.host, group.agent))
                if (machine.link != Link.Reachable && machine.readAt != null) Muted("As of ${timeText(machine.readAt)}")
            }
            for (action in buttons.actions) {
                key(action.id) {
                    TextButton(
                        { buttons.run(action) },
                        buttons.moves.button(action.id),
                        enabled = buttons.enabled,
                        contentPadding = PaddingValues(horizontal = 8.dp),
                    ) { Text(action.label) }
                }
            }
        }
        Pending(buttons)
    }
}

/**
 * A card, laid out as herdr-mod/main.js's: a stripe in the color of how much it
 * needs; its subject's title, when it has one, over the subject's reference,
 * which opens it, then the ask, with Snooze and Dismiss in the top-right
 * corner; the subject's other facts; the buttons.
 */
@Composable
private fun ItemCard(card: Card, moves: Moves, onPress: OnPress, onDraft: OnDraft) {
    val item = card.item
    val facts = item.subject?.facts.orEmpty()
    val title = facts.find { it.name == "title" }
    val open = openAction(card.actions)
    val buttons = rememberButtons(card.key.host, item.agent, item, card.actions.filter { it != open }, card.enabled, card.press, card.drafts, rememberButtonMoves(moves, itemKey(card), card.actions.ids()), onPress, onDraft)
    val stripe = kindColor(item.ask.kind)
    Card(buttons.moves.itself.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.surfaceBright)) {
        Column(
            Modifier
                .fillMaxWidth()
                .drawBehind { drawRect(stripe, size = Size(4.dp.toPx(), size.height)) }
                .padding(start = 16.dp, bottom = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            Row {
                Column(Modifier.weight(1f).padding(top = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    if (item.subject != null) {
                        Column {
                            if (title != null) Text(title.value, style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface)
                            Reference(item.subject, open, buttons)
                        }
                    }
                    SelectionContainer {
                        Text(
                            item.ask.text,
                            style = MaterialTheme.typography.bodyMedium,
                            color = if (title != null) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
                        )
                    }
                }
                Corner(buttons)
            }
            Column(Modifier.padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (item.ask.options.isNotEmpty()) {
                    Column {
                        item.ask.options.forEachIndexed { i, option ->
                            Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                Muted("${i + 1}.")
                                Muted(option)
                            }
                        }
                    }
                }
                if (item.ask.command != null) {
                    Inset { SelectionContainer { Muted(item.ask.command, fontFamily = FontFamily.Monospace) } }
                }
                val shown = facts.filter { it != title && it.name != "closes" }
                if (shown.isNotEmpty()) {
                    Inset {
                        shown.forEach { fact ->
                            Row {
                                Muted(fact.name, Modifier.width(88.dp))
                                Muted(subjectRef(fact.value), Modifier.weight(1f))
                            }
                        }
                    }
                }
                ButtonRow(buttons)
                Pending(buttons)
            }
        }
    }
}

/**
 * A subject's reference, which is its Open. It needs nothing from the machine,
 * so it works whether or not the card's buttons do.
 */
@Composable
private fun Reference(subject: Subject, open: Action?, buttons: Buttons) {
    Row(
        buttons.moves.button("open")
            .clickable(enabled = open != null, onClickLabel = open?.label) { if (open != null) buttons.run(open) }
            .padding(vertical = 4.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp),
        verticalAlignment = Alignment.CenterVertically,
    ) {
        Muted(subjectLine(subject), Modifier.weight(1f, fill = false))
        if (open != null) {
            Icon(painterResource(R.drawable.open), contentDescription = null, Modifier.size(14.dp), tint = MaterialTheme.colorScheme.onSurfaceVariant)
        }
    }
}

// How long a snooze can be, in Go's duration syntax.
private val SNOOZES = listOf("15m", "1h", "4h")

/** The buttons of one card or agent, with the input a pressed one waits for and the last press. */
private class Buttons(
    val actions: List<Action>,
    val enabled: Boolean,
    val last: Press?,
    val drafts: List<Unsent>,
    val moves: ButtonMoves,
    asking: MutableState<String?>,
    private val navigate: (Target) -> Unit,
    private val press: (Action, input: String?) -> Unit,
    private val keep: (Action, text: String) -> Unit,
) {
    private var askingId by asking

    /** The action waiting for its input, if one is. */
    val asking: Action? get() = actions.find { it.id == askingId }

    fun run(action: Action) = when {
        action.target != null -> navigate(action.target)
        action.input != null -> askingId = action.id
        else -> press(action, null)
    }

    fun typed(text: String) {
        asking?.let { keep(it, text) }
    }

    fun send(input: String) {
        asking?.let { press(it, input) }
        askingId = null
    }

    fun cancel() {
        typed("")
        askingId = null
    }
}

@Composable
private fun rememberButtons(
    host: String,
    agent: Agent,
    item: Item,
    actions: List<Action>,
    enabled: Boolean,
    last: Press?,
    drafts: List<Unsent>,
    moves: ButtonMoves,
    onPress: OnPress,
    onDraft: OnDraft,
): Buttons {
    val context = LocalContext.current
    return Buttons(
        actions, enabled, last, drafts, moves,
        asking = rememberSaveable { mutableStateOf(drafts.firstOrNull()?.action) },
        navigate = { navigate(context, host, agent, it) },
        press = { action, input -> onPress(host, item, action, input) },
        keep = { action, text -> onDraft(host, item, action, text) },
    )
}

private fun List<Action>.ids() = map { it.id }.toSet()

/** The buttons that are not quiet. */
@Composable
private fun ButtonRow(buttons: Buttons) {
    val shown = buttons.actions.filter { actionWeight(it) != Weight.QUIET }
    if (shown.isEmpty()) return
    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
        for (action in shown) {
            key(action.id) {
                val onClick = { buttons.run(action) }
                val modifier = buttons.moves.button(action.id)
                if (actionWeight(action) == Weight.PRIMARY) {
                    Button(onClick, modifier, buttons.enabled) { Text(action.label) }
                } else {
                    FilledTonalButton(onClick, modifier, buttons.enabled) { Text(action.label) }
                }
            }
        }
    }
}

/** The quiet buttons, as an icon each, for the card's top-right corner, away from the answers. */
@Composable
private fun Corner(buttons: Buttons) {
    Row {
        for (action in buttons.actions.filter { actionWeight(it) == Weight.QUIET }) {
            key(action.id) {
                IconButton({ buttons.run(action) }, buttons.moves.button(action.id), enabled = buttons.enabled) {
                    Icon(painterResource(if (action.id == "dismiss") R.drawable.dismiss else R.drawable.snooze), action.label, Modifier.size(20.dp))
                }
            }
        }
    }
}

/** The input a pressed button asks for, then what the last press came to. */
@Composable
private fun Pending(buttons: Buttons) {
    val asking = buttons.asking
    val last = buttons.last
    when (asking?.input) {
        // What was typed comes back, also when its press did nothing or its answer was lost.
        "text" -> Column(buttons.moves.button("input")) {
            TextInput(
                initial = buttons.drafts.find { it.action == asking.id }?.text
                    ?: last?.takeIf { it.action.id == asking.id && it.outcome is Outcome.Lost }?.input.orEmpty(),
                label = asking.label,
                enabled = buttons.enabled,
                onType = buttons::typed,
                onSend = buttons::send,
                onCancel = buttons::cancel,
            )
        }
        "duration" -> FlowRow(
            buttons.moves.button("input"),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            itemVerticalAlignment = Alignment.CenterVertically,
        ) {
            Muted("${asking.label} for")
            SNOOZES.forEach { length -> FilledTonalButton({ buttons.send(length) }, enabled = buttons.enabled) { Text(length) } }
            TextButton(buttons::cancel) { Text("Cancel") }
        }
    }
    if (last != null) PressText(last)
}

@Composable
private fun TextInput(initial: String, label: String, enabled: Boolean, onType: (String) -> Unit, onSend: (String) -> Unit, onCancel: () -> Unit) {
    var text by rememberSaveable { mutableStateOf(initial) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { focus.requestFocus() }
    OutlinedTextField(
        value = text,
        onValueChange = {
            text = it
            onType(it)
        },
        modifier = Modifier.fillMaxWidth().focusRequester(focus),
        label = { Text(label) },
        maxLines = 8,
        keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
    )
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Button({ onSend(text) }, enabled = enabled && text.isNotBlank()) { Text("Send") }
        TextButton(onCancel) { Text("Cancel") }
    }
}

@Composable
private fun PressText(press: Press) {
    val label = press.action.label
    val (text, good) = when (val outcome = press.outcome) {
        null -> "$label: running…" to true
        is Outcome.Done -> (outcome.message ?: "$label: done") to true
        Outcome.Stale, is Outcome.Failed -> "$label: ${undoneText(outcome)}" to false
        is Outcome.Lost -> "$label: no answer (${outcome.reason}). " +
            (if (press.settled) "The card is still here, so check before you press again." else "Checking whether it ran…") to false
    }
    Text(
        text,
        Modifier.padding(top = 4.dp),
        style = MaterialTheme.typography.bodySmall,
        color = if (good) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.error,
    )
}

@Composable
private fun Muted(text: String, modifier: Modifier = Modifier, fontFamily: FontFamily? = null) =
    Text(text, modifier, MaterialTheme.colorScheme.onSurfaceVariant, fontFamily = fontFamily, style = MaterialTheme.typography.bodySmall)

@Composable
private fun Inset(content: @Composable ColumnScope.() -> Unit) =
    Surface(Modifier.fillMaxWidth(), shape = MaterialTheme.shapes.small, color = MaterialTheme.colorScheme.surfaceContainerHigh) {
        Column(Modifier.padding(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp), content = content)
    }

/** Why a machine's cards are not current, with when they were read, or null when they are. */
@Composable
private fun linkText(machine: Machine): String? {
    val read = machine.readAt?.let { "last read ${timeText(it)}" }
    return when (val link = machine.link) {
        Link.Reachable -> null
        Link.Waiting -> listOfNotNull("connecting…", read).joinToString(" · ")
        is Link.Failed -> listOfNotNull(link.reason, read).joinToString(" · ")
    }
}

@Composable
private fun timeText(at: Long): String {
    val date = if (DateUtils.isToday(at)) 0 else DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_ABBREV_MONTH
    return DateUtils.formatDateTime(LocalContext.current, at, DateUtils.FORMAT_SHOW_TIME or date)
}

// An agent blocked or failed is stuck; an ask its workflow wrote is the
// accent; one that stopped without declaring anything recedes.
@Composable
private fun kindColor(kind: String): Color = when (kind) {
    "blocked", "error" -> MaterialTheme.colorScheme.error
    "stopped" -> MaterialTheme.colorScheme.outline
    else -> MaterialTheme.colorScheme.primary
}

@Composable
private fun statusColor(status: String): Color = when (status) {
    "blocked", "error" -> MaterialTheme.colorScheme.error
    "working" -> MaterialTheme.colorScheme.tertiary
    "done" -> MaterialTheme.colorScheme.primary
    else -> MaterialTheme.colorScheme.outline
}
