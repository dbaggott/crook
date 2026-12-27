package app.dnbg.crook

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.os.Build
import android.text.format.DateFormat
import android.text.format.DateUtils
import android.widget.Toast
import androidx.activity.compose.BackHandler
import androidx.compose.animation.animateColorAsState
import androidx.compose.animation.core.LinearEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.animateFloatAsState
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.Image
import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.awaitEachGesture
import androidx.compose.foundation.gestures.awaitFirstDown
import androidx.compose.foundation.gestures.waitForUpOrCancellation
import androidx.compose.foundation.isSystemInDarkTheme
import androidx.compose.foundation.interaction.DragInteraction
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.WindowInsets
import androidx.compose.foundation.layout.consumeWindowInsets
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.ime
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.navigationBarsPadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.requiredSize
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.toggleable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.horizontalScroll
import androidx.compose.ui.text.TextStyle
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.text.InlineTextContent
import androidx.compose.foundation.text.appendInlineContent
import androidx.compose.foundation.verticalScroll
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.text.KeyboardActions
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.text.selection.DisableSelection
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Badge
import androidx.compose.material3.BadgedBox
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.Card
import androidx.compose.material3.CardDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilledTonalButton
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LocalContentColor
import androidx.compose.material3.LocalMinimumInteractiveComponentSize
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBarDefaults
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.RadioButton
import androidx.compose.material3.Scaffold
import androidx.compose.material3.SnackbarDuration
import androidx.compose.material3.SnackbarHost
import androidx.compose.material3.SnackbarHostState
import androidx.compose.material3.SnackbarResult
import androidx.compose.material3.SwipeToDismissBox
import androidx.compose.material3.SwipeToDismissBoxValue
import androidx.compose.material3.SwipeToDismissBoxDefaults
import androidx.compose.material3.SwipeToDismissBoxState
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TimePicker
import androidx.compose.material3.rememberTimePickerState
import androidx.compose.material3.dynamicDarkColorScheme
import androidx.compose.material3.dynamicLightColorScheme
import androidx.compose.material3.pulltorefresh.PullToRefreshBox
import androidx.compose.runtime.Composable
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.MutableState
import androidx.compose.runtime.SideEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.mutableStateListOf
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.withFrameNanos
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawBehind
import androidx.compose.ui.focus.FocusRequester
import androidx.compose.ui.focus.focusRequester
import androidx.compose.ui.focus.onFocusChanged
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.LinkAnnotation
import androidx.compose.ui.text.Placeholder
import androidx.compose.ui.text.PlaceholderVerticalAlign
import androidx.compose.ui.text.TextLinkStyles
import androidx.compose.ui.text.style.TextDecoration
import androidx.compose.ui.text.withLink
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.geometry.CornerRadius
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.unit.em
import androidx.core.graphics.drawable.toBitmap
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.hapticfeedback.HapticFeedbackType
import androidx.compose.ui.input.nestedscroll.nestedScroll
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.platform.LocalHapticFeedback
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.res.painterResource
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.clearAndSetSemantics
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.semantics.stateDescription
import androidx.compose.ui.semantics.toggleableState
import androidx.compose.ui.state.ToggleableState
import androidx.compose.ui.text.SpanStyle
import androidx.compose.ui.text.TextRange
import androidx.compose.ui.text.buildAnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.input.ImeAction
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.TextFieldValue
import androidx.compose.ui.text.style.TextAlign
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.withStyle
import androidx.compose.ui.unit.Dp
import androidx.compose.ui.unit.dp
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.compose.LocalLifecycleOwner
import androidx.lifecycle.compose.currentStateAsState
import java.time.LocalTime
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.emptyFlow
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.launch

/** What the cards do with the operator's presses and input. */
class Handlers(
    /** Presses [action] of [ask], or of the card when that is null. */
    val press: (host: String, item: Item, ask: Ask?, action: Action, input: Input) -> Unit,
    /** Keeps what was typed so far for a button that takes one text. */
    val draft: (host: String, item: Item, ask: Ask?, action: Action, text: String) -> Unit,
    /** Keeps the answers given so far on a card, which its Send sends. */
    val fill: (host: String, item: Item, action: Action, answers: List<Answer>) -> Unit,
    val snooze: (host: String, item: Item, millis: Long) -> Unit,
    /** Dismisses what was not sent. */
    val dismiss: (host: String, unsent: Unsent) -> Unit,
    /** Reads every machine's list again, and returns the machines once those reads have ended. */
    val refresh: suspend () -> List<Machine> = { emptyList() },
    /** Reads one machine's list again now. */
    val retry: (host: String) -> Unit = {},
    /** Ends the snooze [id] of [host] now. */
    val wake: (host: String, id: String) -> Unit = { _, _ -> },
    /** Takes away what a press said. */
    val dismissSaid: (host: String, said: Said) -> Unit = { _, _ -> },
    /** Sets a reaction to a card, or takes it back. */
    val react: (host: String, item: Item, reaction: Reaction) -> Unit = { _, _, _ -> },
)

/** The settings as they are, and what changes them. */
class SettingsHandlers(
    val settings: Settings = Settings(),
    val change: ((Settings) -> Settings) -> Unit = {},
    /** Opens Android's settings of the app's notifications. */
    val more: () -> Unit = {},
    /** The name of a sound, as [Settings.sound] holds it. */
    val soundTitle: (String?) -> String = { it ?: "Android default" },
    /** The app's own version. */
    val version: String = "dev",
    /** The release the app can be updated to, or null when no machine runs a newer one. */
    val update: Release? = null,
    val updating: Updating = Updating.No,
    val onUpdate: (Release) -> Unit = {},
)

private enum class Tab { INBOX, MACHINES, ASSISTANT, SETTINGS }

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
    on: Handlers,
    assistants: Assistants,
    /** Puts the second host in the first's place. */
    onReplace: (host: String, to: String) -> Unit = { _, _ -> },
    now: () -> Long = System::currentTimeMillis,
    /** Whether Android shows the app's notifications. */
    notifying: Boolean = true,
    /** Whether the app's traffic goes through a VPN, or null when Android can't say. */
    onVpn: () -> Boolean? = { null },
    settings: SettingsHandlers = SettingsHandlers(),
    /** When the app last came to the front, as [Inbox.frontSince] has it. */
    frontSince: Long = 0,
    /** Each time it emits, the Inbox tab is chosen, as when a notification opened the app. */
    showInbox: Flow<Unit> = emptyFlow(),
) {
    var chosen by rememberSaveable { mutableStateOf(Tab.INBOX) }
    LaunchedEffect(showInbox) { showInbox.collect { chosen = Tab.INBOX } }
    val tab = if (machines.isEmpty()) Tab.MACHINES else chosen
    val snackbar = remember { SnackbarHostState() }
    val scope = rememberCoroutineScope()
    val latest by rememberUpdatedState(machines)
    val swipes = remember { Swipes(snackbar, scope) { key -> queue(latest, now()).find { it.key == key } } }
    val places = remember { Places() }
    val acting = remember(on) { places.acting(on) }
    val cards = queue(machines, now()).filterNot(swipes::hides)
    val listed = machines.flatMap { machine -> machine.items.map { Key(machine.host, it.id) } }.toSet()
    val arranged = places.arranged(machines, cards, swipes.offered.filter { it.key in listed })
    SideEffect { places.keep(arranged) }
    val slots = arranged.slots
    val asleep = snoozed(machines, now())
    // Cards seen in view since they came back, kept beside the slots so that another tab does not forget them.
    val seen = rememberSaveable { mutableStateOf(emptyList<String>()) }
    LaunchedEffect(tab) { if (tab == Tab.INBOX) places.close() }
    LaunchedEffect(frontSince) {
        snapshotFlow { readSince(latest, frontSince) }.first { it }
        places.close()
    }
    // What a press said waits until its card has left the list.
    val inList = slots.mapNotNull { (it as? Slot.Showing)?.card?.key }.toSet()
    val said = machines.flatMap { machine -> machine.said.filter { Key(machine.host, it.on) !in inList }.map { machine.host to it } }
    var covered by remember { mutableIntStateOf(0) }
    BackHandler(enabled = chosen != Tab.INBOX) { chosen = Tab.INBOX }
    Scaffold(
        bottomBar = {
            if (machines.isNotEmpty()) {
                // Shorter than Material's bar, to leave the inbox more room.
                Surface(color = NavigationBarDefaults.containerColor, tonalElevation = NavigationBarDefaults.Elevation) {
                    Row(Modifier.fillMaxWidth().navigationBarsPadding().height(56.dp).selectableGroup()) {
                        NavigationBarItem(
                            selected = tab == Tab.INBOX,
                            onClick = { chosen = Tab.INBOX },
                            modifier = Modifier.semantics {
                                // An item with a label takes its name from the label, which here has none.
                                contentDescription = "Inbox"
                                if (cards.isNotEmpty()) stateDescription = "${cards.size} waiting"
                            },
                            icon = {
                                BadgedBox(badge = { if (cards.isNotEmpty()) Badge(Modifier.clearAndSetSemantics {}) { Text("${cards.size}") } }) {
                                    Icon(painterResource(R.drawable.inbox), null)
                                }
                            },
                            // Each tab has a line below its indicator as tall as the Machines tab's bars, so that the icons line up.
                            label = { Box(Modifier.height(BARS_HEIGHT)) },
                        )
                        val counts = Health.entries.associateWith { health -> machines.count { it.health == health } }.filterValues { it > 0 }
                        NavigationBarItem(
                            selected = tab == Tab.MACHINES,
                            onClick = { chosen = Tab.MACHINES },
                            icon = { Icon(painterResource(R.drawable.machines), null) },
                            label = { MachineBars(machines) },
                            modifier = Modifier.semantics {
                                contentDescription = "Machines"
                                stateDescription = countsText(counts)
                            },
                        )
                        NavigationBarItem(
                            selected = tab == Tab.ASSISTANT,
                            onClick = { chosen = Tab.ASSISTANT },
                            icon = { Icon(painterResource(R.drawable.assistant), null) },
                            modifier = Modifier.semantics { contentDescription = "Assistant" },
                            label = { Box(Modifier.height(BARS_HEIGHT)) },
                        )
                        NavigationBarItem(
                            selected = tab == Tab.SETTINGS,
                            onClick = { chosen = Tab.SETTINGS },
                            icon = { Icon(painterResource(R.drawable.settings), null) },
                            modifier = Modifier.semantics { contentDescription = "Settings" },
                            label = { Box(Modifier.height(BARS_HEIGHT)) },
                        )
                    }
                }
            }
        },
    ) { insets ->
        // The keyboard covers the bottom bar, so only what it rises above that bar pads the content.
        Box(Modifier.padding(insets).consumeWindowInsets(insets).imePadding().fillMaxSize()) {
            when (tab) {
                Tab.INBOX -> Column {
                    MachinesLine(machines) { chosen = Tab.MACHINES }
                    Pulled({ places.close(once = readAfter(acting.refresh())) }) {
                        QueueList(machines, slots, asleep, acting, notifying, settings.settings, seen, places, { covered }) { card, swipe -> swipes.run(card, swipe, settings.settings.snooze, acting) }
                    }
                }
                Tab.MACHINES -> Pulled({ on.refresh() }) { MachineList(machines, onAdd, onReplace, onRemove, on.retry, onVpn, now, settings.settings.awayAfter) }
                Tab.ASSISTANT -> Pulled({ assistants.read() }) { AssistantList(machines, assistants) }
                Tab.SETTINGS -> SettingsList(machines, settings, notifying)
            }
            // Together, so that neither covers the other. What a press said waits while the keyboard is up, whose field it would cover.
            val typing = WindowInsets.ime.getBottom(LocalDensity.current) > 0
            Column(Modifier.align(Alignment.BottomCenter).onSizeChanged { covered = it.height }) {
                if (tab == Tab.INBOX && !typing) SaidOver(said) { (host, what) -> on.dismissSaid(host, what) }
                SnackbarHost(snackbar)
            }
        }
    }
}

/** The test tag of a machine's card on the Machines tab while its list is read. */
const val SYNCING = "syncing"

/** The test tag of an empty slot, the space a card left. */
const val SPACE = "space"

/**
 * Each machine by name with the [HealthMark] of how it is doing, above the
 * inbox, so that whose cards may be missing shows beside the cards. It is there
 * also when nothing is missing: that every machine answered is what the
 * operator looks for.
 */
@Composable
private fun MachinesLine(machines: List<Machine>, onOpen: () -> Unit) {
    FlowRow(
        Modifier.fillMaxWidth().clickable(onClickLabel = "Show the machines", onClick = onOpen).padding(horizontal = 16.dp, vertical = 10.dp),
        horizontalArrangement = Arrangement.spacedBy(16.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp),
    ) {
        for (machine in machines.sortedBy { it.host }) {
            val name = machineName(machine.host)
            Row(
                Modifier.clearAndSetSemantics { contentDescription = "$name ${machine.listHealth.word}" },
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                verticalAlignment = Alignment.CenterVertically,
            ) {
                HealthMark(machine.listHealth)
                Muted(name)
            }
        }
    }
}

/** [health] as a shape, so that it reads without its color: a check, a turning arc, an exclamation mark, or an empty ring. */
@Composable
private fun HealthMark(health: Health) {
    val size = Modifier.size(14.dp)
    when (health) {
        Health.UP -> Icon(painterResource(R.drawable.copied), null, size, tint = health.color)
        Health.CONNECTING -> CircularProgressIndicator(size, color = health.color, strokeWidth = 2.dp)
        // Drawn, since a letter this small is cut off when the phone's text is large.
        Health.PARTLY, Health.NOT_SERVING -> Canvas(size) {
            val stroke = 2.5.dp.toPx()
            val middle = this.size.width / 2
            drawLine(health.color, Offset(middle, stroke / 2), Offset(middle, this.size.height * 0.6f), stroke, StrokeCap.Round)
            drawCircle(health.color, stroke / 2, Offset(middle, this.size.height - stroke / 2))
        }
        Health.UNREACHABLE -> Canvas(size) {
            val stroke = 2.dp.toPx()
            drawCircle(health.color, (this.size.minDimension - stroke) / 2, style = Stroke(stroke))
        }
    }
}

/** How a machine's link reads at a glance, in the order its bars are drawn. */
enum class Health(val word: String, val color: Color) {
    UP("up", Color(0xFF4CAF50)),
    CONNECTING("connecting", Color(0xFFFFC107)),
    // Up, but its core could not read everything its agents run in.
    PARTLY("partly up", Color(0xFFFF9800)),
    // Up but not serving its cards: something on it needs the operator.
    NOT_SERVING("not serving", Color(0xFFFF9800)),
    // A machine that is off may well be meant to be: grey, not an alarm.
    UNREACHABLE("unreachable", Color(0xFF9E9E9E)),
}

val Machine.health: Health get() = when (val link = link) {
    Link.Reachable -> if (unreadable.isEmpty()) Health.UP else Health.PARTLY
    Link.Waiting -> Health.CONNECTING
    is Link.Failed -> if (link.answered) Health.NOT_SERVING else Health.UNREACHABLE
}

/** How the inbox shows a machine: as its [health], but not up while the read that brings a card just announced is running. */
private val Machine.listHealth: Health get() = if (health == Health.UP && reading && heardCardAt != null) Health.CONNECTING else health

private val BARS_HEIGHT = 3.dp

/**
 * A dash for each machine, in the color of how it is doing, up first, so that
 * how many are up reads without a number. The dashes narrow as machines are
 * added, and once too narrow to tell apart they become one bar, its colors in
 * proportion.
 */
@Composable
private fun MachineBars(machines: List<Machine>, modifier: Modifier = Modifier) {
    val healths = machines.map { it.health }.sortedBy { it.ordinal }
    val most = 7.dp
    val total = (most + 2.dp) * 6
    Canvas(modifier.size(total, BARS_HEIGHT)) {
        val count = healths.size
        if (count == 0) return@Canvas
        val gap = 2.dp.toPx()
        val dash = minOf(most.toPx(), (size.width - gap * (count - 1)) / count)
        val corner = CornerRadius(size.height / 2)
        val tellApart = dash >= 2.dp.toPx()
        val runs = if (tellApart) healths.map { it to 1 } else healths.groupBy { it }.map { (h, all) -> h to all.size }
        val width = if (tellApart) dash * count + gap * (count - 1) else size.width
        var x = (size.width - width) / 2
        val each = if (tellApart) dash else (size.width - gap * (runs.size - 1)) / count
        for ((health, n) in runs) {
            val w = each * n
            drawRoundRect(health.color, Offset(x, 0f), Size(w, size.height), corner)
            x += w + gap
        }
    }
}

/** Whether a machine is listed as offline: it can't be reached, or it is being reached again after it last couldn't be, so that it does not move while it is. */
private val Machine.offline: Boolean get() = health == Health.UNREACHABLE || health == Health.CONNECTING && answeredLast == false

/** What the Machines tab says of its machines, such as "2 up, 1 unreachable". */
fun countsText(counts: Map<Health, Int>) = counts.entries.joinToString(", ") { (health, count) -> "$count ${health.word}" }

/** The most offline machines shown before they are folded away. */
private const val OFFLINE_SHOWN = 3

/** The machines as the Machines tab lists them: the online ones, then the offline ones, each by host. */
private fun onlineFirst(machines: List<Machine>): Pair<List<Machine>, List<Machine>> =
    machines.sortedBy { it.host }.partition { !it.offline }

/** The time [now] gives, moving each second only while a machine waits to retry, for the countdown to it. */
@Composable
private fun rememberClock(machines: List<Machine>, now: () -> Long): Long {
    var clock by remember { mutableLongStateOf(now()) }
    if (machines.any { it.retryAt != null }) {
        LaunchedEffect(Unit) {
            while (true) {
                clock = now()
                delay(1000)
            }
        }
    }
    return clock
}

@Composable
private fun MachineList(
    machines: List<Machine>,
    onAdd: (String) -> Unit,
    onReplace: (String, String) -> Unit,
    onRemove: (String) -> Unit,
    onRetry: (String) -> Unit,
    onVpn: () -> Boolean?,
    now: () -> Long,
    awayAfter: Long,
) {
    var adding by rememberSaveable { mutableStateOf(false) }
    var editing by rememberSaveable { mutableStateOf<String?>(null) }
    var removing by rememberSaveable { mutableStateOf<String?>(null) }
    val clock = rememberClock(machines, now)
    val phone = phoneOnTailnet(machines, onVpn)
    // The offline ones rest below the rest, quieter.
    val (online, offline) = onlineFirst(machines)
    // Many offline machines start folded away, and a machine being edited stays in sight.
    val taken = machines.map { it.host }.toSet()
    var offlineOpen by rememberSaveable { mutableStateOf<Boolean?>(null) }
    val open = offlineOpen ?: (offline.size <= OFFLINE_SHOWN) || offline.any { it.host == editing }
    LazyColumn(Modifier.fillMaxSize(), contentPadding = PaddingValues(horizontal = 8.dp, vertical = 8.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
        for ((title, group) in listOf("Online" to online, "Offline" to offline)) {
            if (group.isEmpty()) continue
            val folds = group === offline && offline.size > OFFLINE_SHOWN
            val shown = !folds || open
            item(key = title) {
                val header = Modifier.fillMaxWidth().then(if (folds) Modifier.clickable { offlineOpen = !open } else Modifier).padding(start = 8.dp, top = 8.dp, bottom = 4.dp)
                Row(header, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(title, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelLarge)
                    if (folds) Text("· ${group.size} ${if (shown) "▾" else "▸"}", color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelLarge)
                }
            }
            if (!shown) continue
            items(group, key = { it.host }) { machine ->
                if (editing == machine.host) {
                    MachineForm(machine.host, "Save", taken - machine.host, onSave = { onReplace(machine.host, it); editing = null }, onCancel = { editing = null })
                } else {
                    MachineRow(
                        machine,
                        phone,
                        clock,
                        awayAfter,
                        onRetry = { onRetry(machine.host) },
                        onEdit = { editing = machine.host; adding = false },
                        onRemove = { removing = machine.host },
                    )
                }
            }
        }
        item {
            if (adding || machines.isEmpty()) {
                MachineForm("", "Add", taken, onSave = { onAdd(it); adding = false }, onCancel = { adding = false }.takeIf { machines.isNotEmpty() })
            } else {
                TextButton({ adding = true; editing = null }, Modifier.padding(horizontal = 8.dp)) { Text("+ Add machine") }
            }
        }
    }
    removing?.let { host ->
        AlertDialog(
            onDismissRequest = { removing = null },
            title = { Text("Remove ${machineName(host)}?") },
            confirmButton = { TextButton({ onRemove(host); removing = null; editing = null }) { Text("Remove") } },
            dismissButton = { TextButton({ removing = null }) { Text("Cancel") } },
        )
    }
}

/**
 * A machine as a card, like an agent's, with a stripe in the color of how it
 * is doing, breathing while its list is read, and for a moment after each read
 * so that a quick one is seen: in yellow, or in its own color while it is failed.
 */
@Composable
private fun MachineRow(machine: Machine, phone: Boolean?, now: Long, awayAfter: Long, onRetry: () -> Unit, onEdit: () -> Unit, onRemove: () -> Unit) {
    val resting = machine.offline
    val stripe = rememberMachineColor(machine)
    val failed = machine.link as? Link.Failed
    var helping by rememberSaveable(machine.host) { mutableStateOf(false) }
    Card(
        onClick = onRetry,
        modifier = Modifier.fillMaxWidth().then(if (machine.reading) Modifier.testTag(SYNCING) else Modifier),
        colors = CardDefaults.cardColors(if (resting) MaterialTheme.colorScheme.surfaceContainer else MaterialTheme.colorScheme.surfaceBright),
    ) {
        Column(Modifier.fillMaxWidth().drawBehind { drawRect(stripe, size = Size(4.dp.toPx(), size.height)) }.padding(start = 20.dp, top = 12.dp, bottom = 12.dp, end = 4.dp)) {
            Row(Modifier.fillMaxWidth().alpha(if (resting) 0.7f else 1f), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                    MachineTitle(machine.host)
                    Muted(machineStatus(machine, now))
                    machine.unreadable.forEach { Muted("Could not read ${it.title}: ${it.error}") }
                    machine.presence?.quietUntil(now, awayAfter)?.let { Muted("You're at this machine · until ${timeText(it)}") }
                    for (peer in machine.relayed) {
                        peer.presence.quietUntil(now, awayAfter)?.let { Muted("You're at ${machineName(peer.address)} · until ${timeText(it)}") }
                    }
                }
                if (failed != null) MachineButton(R.drawable.help, if (helping) "Hide help" else "Help") { helping = !helping }
                MachineButton(R.drawable.edit, "Edit", onEdit)
                MachineButton(R.drawable.remove, "Remove", onRemove)
            }
            if (failed != null && helping) MachineHelp(failed, phone, Modifier.padding(top = 12.dp, end = 12.dp))
        }
    }
}

/** The color of how [machine] is doing: yellow while its list is read, and for a moment after each read so that a quick one is seen, breathing meanwhile. */
@Composable
private fun rememberMachineColor(machine: Machine): Color {
    val busy = rememberBusy(machine.reads, machine.reading)
    val color by animateColorAsState(if (busy && machine.link !is Link.Failed) Health.CONNECTING.color else machine.health.color, label = "health")
    val breath = if (busy) {
        rememberInfiniteTransition("breath").animateFloat(1f, 0.3f, infiniteRepeatable(tween(600), RepeatMode.Reverse), "breath").value
    } else {
        1f
    }
    return color.copy(alpha = breath)
}

/** A machine's name, with the rest of its address smaller after it. */
@Composable
fun MachineTitle(host: String) {
    val name = machineName(host)
    Text(
        buildAnnotatedString {
            append(name)
            withStyle(MaterialTheme.typography.bodySmall.toSpanStyle().copy(color = MaterialTheme.colorScheme.onSurfaceVariant)) {
                append(host.removePrefix(name))
            }
        },
        style = MaterialTheme.typography.titleMedium,
    )
}

@Composable
private fun MachineButton(icon: Int, description: String, onClick: () -> Unit) =
    CloseIconButton(onClick) { Icon(painterResource(icon), description, Modifier.size(ICON)) }

/** The size of the icon in a [CloseIconButton]. */
private val ICON = 22.dp

/**
 * An icon button laid out smaller than Material's touch target, so that several
 * sit close: Compose still takes a touch that near it, given to the nearest button.
 */
@Composable
private fun CloseIconButton(onClick: () -> Unit, modifier: Modifier = Modifier, enabled: Boolean = true, content: @Composable () -> Unit) =
    CompositionLocalProvider(LocalMinimumInteractiveComponentSize provides Dp.Unspecified) {
        IconButton(onClick, modifier.size(36.dp), enabled, content = content)
    }

/** How long a [HoldButton] is held before it runs, as in the Herdr mod. */
private const val PRESS_HOLD_MILLIS = 600

private const val HOLD_DRAIN_MILLIS = 150
private const val HINT_MILLIS = 1500L

/**
 * A button that runs [onHeld] once held for [PRESS_HOLD_MILLIS], filling up
 * meanwhile. Sliding off it or scrolling lets go of it, and letting go too
 * soon shows [hint]. A press that can't be held, TalkBack's or a keyboard's,
 * runs [onClick].
 */
@Composable
private fun HoldButton(label: String, hint: String, onHeld: () -> Unit, onClick: () -> Unit, modifier: Modifier, enabled: Boolean) {
    var held by remember { mutableStateOf(false) }
    var hints by remember { mutableIntStateOf(0) }
    var hinted by remember { mutableStateOf(false) }
    val haptics = LocalHapticFeedback.current
    val run by rememberUpdatedState(onHeld)
    LaunchedEffect(hints) {
        if (hints == 0) return@LaunchedEffect
        hinted = true
        delay(HINT_MILLIS)
        hinted = false
    }
    val fill by animateFloatAsState(if (held) 1f else 0f, tween(if (held) PRESS_HOLD_MILLIS else HOLD_DRAIN_MILLIS, easing = LinearEasing), label = "hold")
    val color = MaterialTheme.colorScheme.errorContainer
    OutlinedButton(
        onClick,
        modifier.pointerInput(enabled) {
            if (!enabled) return@pointerInput
            awaitEachGesture {
                // Taken before the button sees it, so that a touch is never its click.
                awaitFirstDown(pass = PointerEventPass.Initial).consume()
                awaitPointerEvent(PointerEventPass.Final)
                held = true
                hinted = false
                var released = false
                val full = try {
                    withTimeoutOrNull(PRESS_HOLD_MILLIS.toLong()) { released = waitForUpOrCancellation() != null } == null
                } finally {
                    held = false
                }
                if (full) {
                    haptics.performHapticFeedback(HapticFeedbackType.LongPress)
                    run()
                } else if (released) {
                    hints++
                }
            }
        },
        enabled = enabled,
        contentPadding = PaddingValues(),
    ) {
        Box(
            Modifier
                .heightIn(min = ButtonDefaults.MinHeight)
                .drawBehind { drawRect(color, size = Size(size.width * fill, size.height)) }
                .padding(ButtonDefaults.ContentPadding),
            contentAlignment = Alignment.Center,
        ) {
            // The label keeps its place under the hint, so the button keeps its width.
            Text(label, Modifier.alpha(if (hinted) 0f else 1f))
            if (hinted) Text(hint, maxLines = 1, softWrap = false)
        }
    }
}

/** An agent's Jump, as the Herdr app's icon, which needs nothing from its machine. */
@Composable
private fun JumpButton(host: String, item: Item, jump: Action, modifier: Modifier, enabled: Boolean = true) {
    val context = LocalContext.current
    CloseIconButton({ navigate(context, host, item.agent, jump.target!!) }, modifier, enabled) { HerdrIcon(jump.label, enabled) }
}

/** The id of the button that copies [ask]'s command, among its card's buttons. */
private fun copyId(ask: Ask) = "${ask.key}/copy"

/** The id of [ask]'s text, whose links are buttons, among its card's buttons: another text has other links in its place. */
private fun textId(ask: Ask) = "${ask.key}/text/${ask.text}"

/** The id of the context's [block] at [i], among its card's buttons, as [textId] is a text's. */
private fun contextId(i: Int, block: ContextBlock) = "context/$i/${block.text}"

private fun copy(context: Context, label: String, text: String) {
    context.getSystemService(ClipboardManager::class.java).setPrimaryClip(ClipData.newPlainText(label, text))
}

/** What stands for the backtick that ends what a press copies, in [pressableText]: the copy icon, then that backtick. */
private const val COPY_END = "copy"

private val copyEnd = mapOf(
    COPY_END to InlineTextContent(Placeholder(1.6.em, 1.4.em, PlaceholderVerticalAlign.TextCenter)) { tick ->
        Row(Modifier.fillMaxSize(), verticalAlignment = Alignment.CenterVertically) {
            Icon(painterResource(R.drawable.copy), contentDescription = null, Modifier.weight(1f).padding(horizontal = 2.dp))
            // The text itself has this backtick to select.
            DisableSelection { Text(tick, style = MaterialTheme.typography.bodyMedium) }
        }
    },
)

/**
 * The [pieces] of an agent's text, in which a press opens a web link, and copies what was in
 * backticks, which has a ground of its own and an icon at its end, by [copyEnd].
 * Without the [icon] it is as wide as its characters.
 * Its characters are the text's own, so that a selection copies them alone.
 */
@Composable
private fun pressableText(pieces: List<TextPiece>, icon: Boolean = true): AnnotatedString {
    val context = LocalContext.current
    val link = SpanStyle(color = MaterialTheme.colorScheme.primary, textDecoration = TextDecoration.Underline)
    val copied = SpanStyle(background = MaterialTheme.colorScheme.secondaryContainer, color = MaterialTheme.colorScheme.onSecondaryContainer)
    return remember(pieces, icon, context, link, copied) {
        buildAnnotatedString {
            var ended = 0
            for (piece in pieces) {
                if (piece.bold) pushStyle(SpanStyle(fontWeight = FontWeight.Bold))
                when (piece.press) {
                    null -> append(piece.text.drop(ended))
                    PiecePress.OPEN -> withLink(LinkAnnotation.Clickable("open", TextLinkStyles(link)) { openLink(context, piece.url!!) }) { append(piece.text) }
                    PiecePress.COPY -> withLink(LinkAnnotation.Clickable("copy", TextLinkStyles(copied)) {
                        copy(context, "Text", piece.text)
                        // Later versions of Android show what was copied themselves.
                        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.TIRAMISU) Toast.makeText(context, "Copied", Toast.LENGTH_SHORT).show()
                    }) {
                        append(piece.text)
                        if (icon) appendInlineContent(COPY_END, "`")
                    }
                }
                ended = if (icon && piece.press == PiecePress.COPY) 1 else 0
                if (piece.bold) pop()
            }
        }
    }
}

/** How long a copy button says it copied. */
private const val COPIED_SHOWN = 2000L

/** Copies [code], and shows a check in place of the icon for a moment. [label] says what it copies. */
@Composable
private fun CopyButton(code: String, label: String, modifier: Modifier) {
    val context = LocalContext.current
    var copies by remember(code) { mutableIntStateOf(0) }
    var copied by remember(code) { mutableStateOf(false) }
    LaunchedEffect(code, copies) {
        if (copies == 0) return@LaunchedEffect
        copied = true
        delay(COPIED_SHOWN)
        copied = false
    }
    CloseIconButton({
        copy(context, "Code", code)
        copies++
    }, modifier) {
        Icon(painterResource(if (copied) R.drawable.copied else R.drawable.copy), if (copied) "Copied" else label, Modifier.size(18.dp))
    }
}

/** How long a read shows at least, so that a quick one is seen. */
private const val BUSY_SHOWN = 700L

/** Whether a machine is [reading], or began a read of its [reads] less than [BUSY_SHOWN] ago. One that ended before the screen showed is not. */
@Composable
private fun rememberBusy(reads: Int, reading: Boolean): Boolean {
    var lately by remember { mutableStateOf(false) }
    val seen = remember { reads }
    LaunchedEffect(reads) {
        if (reads == seen) return@LaunchedEffect
        lately = true
        delay(BUSY_SHOWN)
        lately = false
    }
    return reading || lately
}

/**
 * Keeps what it modifies in sight above the keyboard while something in it has
 * focus, with [below] more under it, such as the button that sends what was
 * typed. The list shrinks as the keyboard rises, after the focus moved, so
 * Compose's own scroll to the focused field leaves the rest covered.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun rememberAboveKeyboard(below: Dp = 0.dp): Modifier {
    val inSight = remember { BringIntoViewRequester() }
    var focused by remember { mutableStateOf(false) }
    var size by remember { mutableStateOf(IntSize.Zero) }
    val density = LocalDensity.current
    val keyboard = WindowInsets.ime.getBottom(density)
    LaunchedEffect(focused, keyboard) {
        if (focused && keyboard > 0) inSight.bringIntoView(Rect(0f, 0f, size.width.toFloat(), size.height + with(density) { below.toPx() }))
    }
    return Modifier.bringIntoViewRequester(inSight).onSizeChanged { size = it }.onFocusChanged { focused = it.hasFocus }
}

/**
 * The field a machine's address is typed in, starting at [initial], which
 * takes none of the [taken] ones. [onCancel] is null when there is nothing to
 * go back to. It keeps itself in sight above the keyboard.
 */
@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun MachineForm(initial: String, save: String, taken: Set<String>, onSave: (String) -> Unit, onCancel: (() -> Unit)?) {
    // The cursor starts at the end, where an address is changed.
    var typed by rememberSaveable(stateSaver = TextFieldValue.Saver) { mutableStateOf(TextFieldValue(initial, TextRange(initial.length))) }
    val host = hostOf(typed.text)
    val listed = host in taken
    val done = { if (host != null && !listed) onSave(host) }
    val focus = remember { FocusRequester() }
    if (onCancel != null) LaunchedEffect(Unit) { focus.requestFocus() }
    Column(rememberAboveKeyboard().padding(16.dp), verticalArrangement = Arrangement.spacedBy(12.dp)) {
        OutlinedTextField(
            value = typed,
            onValueChange = { typed = it },
            modifier = Modifier.fillMaxWidth().focusRequester(focus),
            singleLine = true,
            label = { Text("Address") },
            placeholder = { Text("mac.tail1234.ts.net") },
            isError = listed,
            supportingText = { Text(if (listed) "Already added" else "The machine's full Tailscale name, as copied from the Tailscale app. It must run the inbox server.") },
            keyboardOptions = KeyboardOptions(
                capitalization = KeyboardCapitalization.None,
                autoCorrectEnabled = false,
                keyboardType = KeyboardType.Uri,
                imeAction = ImeAction.Done,
            ),
            keyboardActions = KeyboardActions(onDone = { done() }),
        )
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
            Button(onClick = done, enabled = host != null && !listed) { Text(save) }
            if (onCancel != null) TextButton(onCancel) { Text("Cancel") }
        }
    }
}

/** [content], which a pull reads again by [refresh]; its spinner stays until the reads it asked for have ended. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun Pulled(refresh: suspend () -> Unit, content: @Composable () -> Unit) {
    var pulled by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    val pull = {
        pulled = true
        scope.launch {
            try {
                refresh()
            } finally {
                pulled = false
            }
        }
        Unit
    }
    PullToRefreshBox(pulled, pull) { content() }
}

@Composable
private fun QueueList(
    machines: List<Machine>,
    slots: List<Slot>,
    asleep: List<Snoozed>,
    on: Handlers,
    notifying: Boolean,
    settings: Settings,
    seen: MutableState<List<String>>,
    places: Places,
    /** How much of the list's bottom is covered by what is laid over it, in pixels. */
    covered: () -> Int,
    onSwipe: (Card, Swipe) -> Unit,
) {
    val list = rememberLazyListState()
    val unsent = machines.flatMap { machine -> machine.left.map { machine.host to it } }
    val cards = slots.mapNotNull { (it as? Slot.Showing)?.card }
    var asleepOpen by rememberSaveable { mutableStateOf(false) }
    // The requests whose context is open, so that it is open again when an agent repeats its asks.
    var contexts by rememberSaveable { mutableStateOf(emptyList<String>()) }
    val empty = cards.isEmpty() && unsent.isEmpty()
    // Every item's key, in the list's order.
    val keys = listOf(NOTIFYING).filter { !notifying } + listOf(NOTHING).filter { empty } +
        slots.mapNotNull(::slotKey) + unsent.map(::unsentKey) + listOf(SNOOZED).filter { asleep.isNotEmpty() } + asleep.filter { asleepOpen }.map(::snoozedKey)
    val moves = rememberMoves(list, keys.toSet())
    StayAtTop(list, keys.firstOrNull())
    val back = cards.filter(::cameBack).map(::itemKey)
    val unseen = rememberUnseen(list, back + unsent.map(::unsentKey), seen, covered)
    // A line is laid out, and so seen where it is in view, only in the frame after it is listed: until then it is not announced.
    var laidOut by remember { mutableStateOf(emptyList<String>()) }
    LaunchedEffect(unseen) {
        withFrameNanos {}
        laidOut = unseen
    }
    val announced = unseen.filter { it in laidOut }
    val noticing = announced.isNotEmpty()
    LaunchedEffect(noticing) { if (noticing) moves.moved(listOf(UNSENT_NOTICE)) }
    // Only the operator's own drag closes the spaces: the list also scrolls itself, above the keyboard and to what the notice names.
    LaunchedEffect(list) { list.interactionSource.interactions.collect { if (it is DragInteraction.Start) places.close() } }
    val density = LocalDensity.current
    val scope = rememberCoroutineScope()
    Box(Modifier.fillMaxSize()) {
        LazyColumn(
            Modifier.fillMaxSize().nestedScroll(moves.scrolling),
            list,
            // The bottom leaves room to scroll the last item clear of what a press said. An empty inbox has none to scroll, and keeps its middle.
            contentPadding = PaddingValues(start = 8.dp, top = 8.dp, end = 8.dp, bottom = if (empty && asleep.isEmpty()) 8.dp else 120.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            if (!notifying) {
                item(key = NOTIFYING) {
                    Text(
                        "Notifications are off, so no card is shown while the app is closed. Allow them in Android's settings for this app.",
                        Modifier.padding(horizontal = 8.dp),
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.error,
                    )
                }
            }
            if (empty) {
                item(key = NOTHING) {
                    Box(Modifier.fillParentMaxWidth(), contentAlignment = Alignment.Center) {
                        // Snoozed cards below it stay in sight. It gives the least height, so that many machines on a short screen can be scrolled to.
                        Spacer(Modifier.fillParentMaxHeight(if (asleep.isEmpty()) 1f else 0.6f))
                        NothingListed(machines)
                    }
                }
            }
            for (slot in slots) {
                val key = slotKey(slot) ?: continue
                item(key = key) {
                    val least = with(density) { slot.height.toDp() }
                    when (slot) {
                        is Slot.Showing -> Box(Modifier.heightIn(min = least).onSizeChanged { places.measured(slot.card.key, it.height) }) {
                            Swiped(slot.card, moves, settings, onSwipe) {
                                val request = "${slot.card.key.host} ${slot.card.item.requestKey}"
                                AgentCard(slot.card, machines.first { it.host == slot.card.key.host }, moves, on, showContext = request in contexts) {
                                    contexts = if (request in contexts) contexts - request else contexts + request
                                }
                            }
                        }
                        is Slot.Empty -> Spacer(Modifier.fillMaxWidth().height(least).testTag(SPACE))
                        is Slot.Away -> {}
                    }
                }
            }
            // Beneath the cards, so that no card moves when one comes.
            items(unsent, key = ::unsentKey) { of ->
                val (host, what) = of
                UnsentLine(host, what, rememberButtonMoves(moves, unsentKey(of), setOf("dismiss"))) { on.dismiss(host, what) }
            }
            if (asleep.isNotEmpty()) {
                item(key = SNOOZED) {
                    Row(Modifier.fillMaxWidth().clickable { asleepOpen = !asleepOpen }.padding(start = 8.dp, top = 8.dp, bottom = 4.dp), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text("Snoozed", color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelLarge)
                        Text("· ${asleep.size} ${if (asleepOpen) "▾" else "▸"}", color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelLarge)
                    }
                }
                if (asleepOpen) {
                    items(asleep, key = ::snoozedKey) { one ->
                        SnoozedRow(one, machines.first { it.host == one.card.key.host }, rememberButtonMoves(moves, snoozedKey(one), setOf("wake") + one.card.item.actions.filter { it.target != null }.map { it.id })) {
                            on.wake(one.card.key.host, one.snooze)
                        }
                    }
                }
            }
        }
        // Laid over the list, so no card moves when it comes or goes.
        if (noticing) {
            UnsentNotice(announced.size, rememberButtonMoves(moves, UNSENT_NOTICE, setOf("show")), Modifier.align(Alignment.TopCenter).padding(top = 8.dp)) {
                val first = keys.indexOf(announced.first())
                if (first >= 0) scope.launch { list.animateScrollToItem(first) }
            }
        }
    }
}

/**
 * Whether a swipe of [swipe] would dismiss [card], whose Dismiss is missing or
 * off: the card may be stuck, so it snoozes until it changes, since a snooze
 * reaches no machine.
 */
private fun stuck(card: Card, swipe: Swipe): Boolean = swipe == Swipe.DISMISS && dismissOf(card) == null

/** The card's Dismiss, when it has one and its buttons are on. */
private fun dismissOf(card: Card): Action? = card.item.actions.find { it.id == "dismiss" }?.takeIf { card.enabled }

/**
 * [content], [card], swiped in either direction as [settings] says, which
 * [onSwipe] runs. A swipe whose touch began while the card had just moved is
 * not taken.
 */
@Composable
private fun Swiped(card: Card, moves: Moves, settings: Settings, onSwipe: (Card, Swipe) -> Unit, content: @Composable () -> Unit) {
    // Not saved: a card that comes back, as after Undo, comes back in place rather than swiped.
    val threshold = SwipeToDismissBoxDefaults.positionalThreshold
    val state = remember { SwipeToDismissBoxState(SwipeToDismissBoxValue.Settled, threshold) }
    val scope = rememberCoroutineScope()
    val touch = rememberTouch(moves, itemKey(card))
    fun swipeOf(value: SwipeToDismissBoxValue) = if (value == SwipeToDismissBoxValue.StartToEnd) settings.swipeRight else settings.swipeLeft
    SwipeToDismissBox(
        state,
        backgroundContent = {
            val direction = state.dismissDirection
            if (direction != SwipeToDismissBoxValue.Settled) {
                val start = direction == SwipeToDismissBoxValue.StartToEnd
                Box(
                    Modifier.fillMaxSize().clip(CardDefaults.shape).background(MaterialTheme.colorScheme.secondaryContainer).padding(horizontal = 24.dp),
                    contentAlignment = if (start) Alignment.CenterStart else Alignment.CenterEnd,
                ) {
                    Text(swipeOf(direction).label, color = MaterialTheme.colorScheme.onSecondaryContainer, style = MaterialTheme.typography.labelLarge)
                }
            }
        },
        modifier = touch.modifier,
        enableDismissFromStartToEnd = settings.swipeRight != Swipe.NONE,
        enableDismissFromEndToStart = settings.swipeLeft != Swipe.NONE,
        onDismiss = { value ->
            scope.launch { state.reset() }
            if (!touch.early) onSwipe(card, swipeOf(value))
        },
    ) { content() }
}

/**
 * The cards swiped away: a snooze at once, and a dismiss held until its offer
 * to undo ends, and pressed only then, so that an undo sends nothing. A held
 * dismiss whose screen goes before its offer ends is not sent, since it could
 * no longer be undone. [current] is a card as it is now, or null once it left.
 */
private class Swipes(private val snackbar: SnackbarHostState, private val scope: CoroutineScope, private val current: (Key) -> Card?) {
    private val held = mutableStateListOf<Key>()

    /** The cards swiped away whose Undo is on offer, as they were swiped. */
    val offered = mutableStateListOf<Card>()

    /** Whether [card] is kept off the list: its dismiss is held. */
    fun hides(card: Card): Boolean = card.key in held

    /** Runs [swipe] on [card] with [on]'s handlers, snoozing for [snooze] milliseconds, and offers to undo it. */
    fun run(card: Card, swipe: Swipe, snooze: Long, on: Handlers) {
        if (swipe == Swipe.NONE) return
        // A new offer ends the one showing, whose dismiss goes now.
        snackbar.currentSnackbarData?.dismiss()
        when {
            stuck(card, swipe) -> snooze(card, UNTIL_CHANGED, "Can't be dismissed now, so snoozed until it changes", on)
            swipe == Swipe.SNOOZE -> snooze(card, snooze, "Snoozed for ${lengthText(snooze)}", on)
            else -> {
                held += card.key
                offered += card
                scope.launch {
                    try {
                        if (offer("Dismissed", card)) return@launch
                        // The card may have changed while it was held: what was dismissable may be stuck now.
                        val now = current(card.key) ?: return@launch
                        val dismiss = dismissOf(now)
                        if (dismiss == null) {
                            snooze(now, UNTIL_CHANGED, "Couldn't be dismissed, so snoozed until it changes", on)
                        } else {
                            on.press(now.key.host, now.item, null, dismiss, Input())
                        }
                    } finally {
                        held -= card.key
                    }
                }
            }
        }
    }

    /** Snoozes [card] for [millis], and says [text] with Undo, which wakes it. */
    private fun snooze(card: Card, millis: Long, text: String, on: Handlers) {
        offered += card
        on.snooze(card.key.host, card.item, millis)
        scope.launch { if (offer(text, card)) on.wake(card.key.host, card.item.id) }
    }

    /** Says [text] with Undo of [card], which the caller put among [offered] at the swipe, and returns whether the operator undid. */
    private suspend fun offer(text: String, card: Card): Boolean {
        try {
            return snackbar.showSnackbar(text, "Undo", duration = SnackbarDuration.Short) == SnackbarResult.ActionPerformed
        } finally {
            offered -= card
        }
    }
}

private const val SNOOZED = "snoozed"
private fun snoozedKey(one: Snoozed) = "snoozed ${one.card.key}"

/** A snoozed card, folded to its agent and place and when it comes back, with its Jump, and Wake, a sunrise, which brings it back now. */
@Composable
private fun SnoozedRow(one: Snoozed, machine: Machine, moves: ButtonMoves, onWake: () -> Unit) {
    val item = one.card.item
    val stripe = categoryColor(categoryOf(item)).copy(alpha = 0.5f)
    Card(moves.itself.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.surfaceContainer)) {
        Row(
            Modifier.fillMaxWidth().drawBehind { drawRect(stripe, size = Size(4.dp.toPx(), size.height)) }.padding(end = 4.dp),
            verticalAlignment = Alignment.CenterVertically,
        ) {
            Column(Modifier.weight(1f).padding(start = 16.dp, top = 12.dp, bottom = 12.dp).alpha(0.8f), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(agentTitle(item.agent), style = MaterialTheme.typography.titleSmall)
                PlaceLine(one.card.key.host, item.agent, machine, cardLayout(item).header)
                Muted(if (one.until == UNTIL_CHANGED) "Until it changes" else "Back at ${timeText(one.until)}")
            }
            item.actions.find { it.target != null && it.target.url == null }?.let { jump ->
                JumpButton(one.card.key.host, item, jump, moves.button(jump.id))
            }
            CloseIconButton(onWake, moves.button("wake")) {
                Icon(painterResource(R.drawable.wake), "Wake", Modifier.size(ICON))
            }
        }
    }
}

/** What an inbox with no cards says of [machines]: that nothing waits only once every one has said so. */
fun emptyText(machines: List<Machine>): String = when {
    machines.all { it.listHealth == Health.UP } -> "Baa-ram-ewe, baa-ram-ewe\nThere are no messages for you"
    machines.any { it.listHealth == Health.CONNECTING } -> "Checking your machines…"
    else -> "Some cards may be missing"
}

/** The inbox with no cards: the app's icon when nothing waits, and otherwise the machines, so that whose cards may be missing shows, over the [emptyText]. */
@Composable
private fun NothingListed(machines: List<Machine>) {
    Column(horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.spacedBy(16.dp)) {
        if (machines.all { it.listHealth == Health.UP }) {
            // The icon's foreground is drawn for a mask that shows its middle two thirds.
            Box(Modifier.size(112.dp).clip(CircleShape).background(Color.Black), contentAlignment = Alignment.Center) {
                Image(painterResource(R.drawable.ic_launcher_foreground), null, Modifier.requiredSize(168.dp))
            }
        } else {
            MachineGrid(machines)
        }
        Text(
            emptyText(machines),
            textAlign = TextAlign.Center,
            style = MaterialTheme.typography.bodyLarge,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
        )
    }
}

/** Each machine as the Machines tab's icon in the color of how it is doing, over its name and that in a word. */
@Composable
private fun MachineGrid(machines: List<Machine>) {
    FlowRow(
        Modifier.padding(horizontal = 16.dp),
        horizontalArrangement = Arrangement.Center,
        verticalArrangement = Arrangement.spacedBy(16.dp),
        maxItemsInEachRow = 3,
    ) {
        for (machine in machines.sortedBy { it.host }) {
            val health = machine.listHealth
            Column(Modifier.width(104.dp).semantics(mergeDescendants = true) {}, horizontalAlignment = Alignment.CenterHorizontally) {
                Icon(painterResource(R.drawable.machines), null, Modifier.size(48.dp), tint = health.color)
                Text(machineName(machine.host), Modifier.padding(top = 4.dp), maxLines = 1, overflow = TextOverflow.Ellipsis, style = MaterialTheme.typography.bodyMedium)
                Muted(health.word)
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

private fun saidKey(of: Pair<String, Said>) = "said ${of.first} ${of.second.number}"

/** How long what a press said stays in view before it goes by itself. */
private val SAID_SHOWN = 10.seconds

/**
 * One of [said], what presses said, laid over the inbox so that no card
 * moves when it comes or goes. [onDone] is called once it was dismissed or has
 * been there for [SAID_SHOWN] with the app in front, and the next one follows.
 * One that goes stays, fading, while presses settle, so that a press meant for
 * its Dismiss lands on no button beneath it.
 */
@Composable
private fun SaidOver(said: List<Pair<String, Said>>, onDone: (Pair<String, Said>) -> Unit) {
    var drawn by remember { mutableStateOf(said.firstOrNull()) }
    val next = drawn?.takeIf { it in said } ?: said.firstOrNull()
    LaunchedEffect(next) {
        if (drawn != null) delay(SETTLE_MILLIS)
        drawn = next
    }
    val of = drawn ?: return
    val (host, what) = of
    val scope = rememberCoroutineScope()
    val moves = remember { Moves(scope) }
    // By the whole line: a machine can use a number again once its line has gone.
    key(of) {
        val lifecycle by LocalLifecycleOwner.current.lifecycle.currentStateAsState()
        val inFront = lifecycle.isAtLeast(Lifecycle.State.RESUMED)
        val done by rememberUpdatedState(onDone)
        LaunchedEffect(inFront) {
            if (inFront) {
                delay(SAID_SHOWN)
                done(of)
            }
        }
        val alpha by animateFloatAsState(if (of == next) 1f else 0f, tween(SETTLE_MILLIS.toInt()))
        val place = remember { arrayOfNulls<Offset>(1) }
        Box(
            Modifier.padding(8.dp).alpha(alpha).onGloballyPositioned {
                val at = it.positionInRoot()
                if (at != place[0]) moves.moved(listOf(saidKey(of)))
                place[0] = at
            },
        ) {
            LeftLine(what.agent, host, if (what.unkept) MaterialTheme.colorScheme.errorContainer else MaterialTheme.colorScheme.primaryContainer, rememberButtonMoves(moves, saidKey(of), setOf("dismiss")), { onDone(of) }) {
                Text(what.text, Modifier.heightIn(max = 160.dp).verticalScroll(rememberScrollState()), style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}

/**
 * The keys of the items in view above the bottom [covered] pixels: whole, or,
 * as for one taller than the view, with their top in its upper half. Offsets
 * count from below the top padding, so one whose top is under it is not yet.
 */
private fun LazyListState.inView(covered: Int): List<Any> {
    val end = layoutInfo.viewportEndOffset - covered
    return layoutInfo.visibleItemsInfo.filter { it.offset >= 0 && (it.offset + it.size <= end || it.offset < end / 2) }.map { it.key }
}

/** The key under which the notice of unsent lines moves. It is not an item of the list. */
private const val UNSENT_NOTICE = "unsent notice"

/** Those of [lines], keys of items of [list], that have not been in its view, less its bottom [covered] pixels, as [seen] keeps them. */
@Composable
private fun rememberUnseen(list: LazyListState, lines: List<String>, seen: MutableState<List<String>>, covered: () -> Int): List<String> {
    var seen by seen
    val current = rememberUpdatedState(lines)
    LaunchedEffect(list) {
        snapshotFlow {
            list.inView(covered()).filterIsInstance<String>().filter { it in current.value } to current.value
        }.collect { (visible, now) -> seen = (seen.filter { it in now } + visible).distinct() }
    }
    return lines.filter { it !in seen }
}

/** Says how many unsent lines, and cards back after a press, are out of view and not yet seen, and brings the first into view when pressed. */
@Composable
private fun UnsentNotice(count: Int, moves: ButtonMoves, modifier: Modifier, onClick: () -> Unit) {
    Button(
        onClick,
        modifier.then(moves.itself).then(moves.button("show")),
        colors = ButtonDefaults.buttonColors(MaterialTheme.colorScheme.error, MaterialTheme.colorScheme.onError),
    ) { Text("Needs another look: $count") }
}

private fun itemKey(card: Card) = "card ${card.key}"

/** A slot's item key: its card's, so that a card taking another's place counts as having appeared, or its own for an empty one. A put-away slot is no item. */
private fun slotKey(slot: Slot): String? = when (slot) {
    is Slot.Showing -> itemKey(slot.card)
    is Slot.Empty -> "space ${slot.agent}"
    is Slot.Away -> null
}

/** Whether machines are as new as [ended], each with as many reads begun: those reads' cards are in them. */
private fun readAfter(ended: List<Machine>): (List<Machine>) -> Boolean = { all ->
    all.all { machine -> machine.reads >= (ended.find { it.host == machine.host }?.reads ?: 0) }
}

/** Whether each of [machines] with cards has been read, or shown failing, since [since], when the app came to the front. */
private fun readSince(machines: List<Machine>, since: Long): Boolean =
    machines.all { !it.inPlay || it.link is Link.Failed || (it.readAt ?: 0) >= since }

private const val NOTIFYING = "notifying"
private const val NOTHING = "nothing waiting"

/**
 * The inbox's slots (`arrange`), kept above the tabs so that another tab does
 * not lose their order, with the cards' heights as drawn. A card the operator
 * acted on here takes its slot with it: one a press of the app's takes off
 * ([Press.takesCard]), or one snoozed here. A card that a press made on a
 * notification took off leaves its slot empty.
 */
private class Places {
    private var slots by mutableStateOf(emptyList<Slot>())

    /** The cards snoozed here, which the snooze itself does not tell from one made on a notification. */
    private val snoozedHere = mutableSetOf<Key>()
    private val heights = mutableMapOf<Key, Int>()

    /** A close asked for, to apply to the first slots arranged from machines it accepts. */
    private var closing by mutableStateOf<((List<Machine>) -> Boolean)?>(null)

    /** The slots, from [machines], drawn with the cards [shown] and those [away] while their Undo is on offer, and whether a close applied: to [keep] once drawn. */
    data class Arranged(val slots: List<Slot>, val closed: Boolean)

    fun arranged(machines: List<Machine>, shown: List<Card>, away: List<Card>): Arranged {
        val pressed = machines.flatMap { machine -> machine.presses.filterValues { it.takesCard }.keys.map { Key(machine.host, it) } }
        val keys = (shown + away).map { it.key }.toSet()
        val next = arrange(slots, shown, away, pressed.toSet() + (snoozedHere - keys), heights)
        return if (closing?.invoke(machines) == true) Arranged(closed(next), closed = true) else Arranged(next, closed = false)
    }

    /** Keeps [drawn], the slots the list now shows. */
    fun keep(drawn: Arranged) {
        slots = drawn.slots
        if (drawn.closed) closing = null
        val held = drawn.slots.mapNotNull { it.card?.key }.toSet()
        // A snooze's act is over once its slot has gone with it.
        snoozedHere.retainAll(held)
        heights.keys.retainAll(held)
    }

    fun measured(card: Key, height: Int) {
        heights[card] = height
    }

    /**
     * Closes the empty slots and drops the heights kept for shorter cards,
     * once the machines drawn are those [once] accepts: a close at the end of
     * reads waits for the cards they took away to have left, so that those
     * leave no space.
     */
    fun close(once: (List<Machine>) -> Boolean = { true }) {
        closing = once
    }

    private fun closed(slots: List<Slot>) = slots.mapNotNull {
        when (it) {
            is Slot.Showing -> it.copy(height = 0)
            is Slot.Away -> it.copy(height = 0)
            is Slot.Empty -> null
        }
    }

    /** [on], with each snooze here noted, until a wake, as of an Undo, ends it. */
    fun acting(on: Handlers) = Handlers(
        press = on.press,
        draft = on.draft,
        fill = on.fill,
        snooze = { host, item, millis ->
            snoozedHere += Key(host, item.id)
            on.snooze(host, item, millis)
        },
        dismiss = on.dismiss,
        refresh = on.refresh,
        retry = on.retry,
        wake = { host, id ->
            snoozedHere -= Key(host, id)
            on.wake(host, id)
        },
        dismissSaid = on.dismissSaid,
        react = on.react,
    )
}

/** The warning on text whose press got no answer. */
private const val MAY_HAVE_ARRIVED = ", so it may already have reached the agent"

/** What was not sent, or did nothing, on a card that has left the list, with what was filled in, to copy. */
@Composable
private fun UnsentLine(host: String, unsent: Unsent, moves: ButtonMoves, onDismiss: () -> Unit) {
    LeftLine(unsent.agent, host, MaterialTheme.colorScheme.errorContainer, moves, onDismiss) {
        Text("${unsent.label}: ${unsent.reason ?: "not sent before the card left the list"}${MAY_HAVE_ARRIVED.takeIf { unsent.mayHaveArrived }.orEmpty()}", style = MaterialTheme.typography.bodySmall)
        SelectionContainer {
            Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
                if (unsent.text != null) Text(unsent.text, style = MaterialTheme.typography.bodyMedium)
                for (given in unsent.answers) {
                    Column {
                        Text(given.question, style = MaterialTheme.typography.bodySmall)
                        Text((listOfNotNull(given.ticked) + given.options + listOfNotNull(given.text)).joinToString("\n"), style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
        }
    }
}

/** A line about a card of [agent] on [host] that has left the list: [content] beneath whose it was, and Dismiss. */
@Composable
private fun LeftLine(agent: String, host: String, color: Color, moves: ButtonMoves, onDismiss: () -> Unit, content: @Composable ColumnScope.() -> Unit) {
    Card(moves.itself.fillMaxWidth(), colors = CardDefaults.cardColors(color)) {
        Row(Modifier.padding(start = 16.dp)) {
            Column(Modifier.weight(1f).padding(vertical = 12.dp), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                Text("$agent · ${machineName(host)}", style = MaterialTheme.typography.titleSmall)
                content()
            }
            IconButton(onDismiss, moves.button("dismiss")) {
                Icon(painterResource(R.drawable.dismiss), "Dismiss", Modifier.size(20.dp))
            }
        }
    }
}

/** The id under which a button of [ask], or of the card when that is null, moves. */
private fun buttonId(ask: Ask?, action: Action) = if (ask == null) action.id else "${ask.key}/${action.id}"

/** The id under which the card's Send moves: another one when what it could merge changes, so that a press just then is ignored. */
private fun sendId(item: Item, send: Action) = "${send.id}/${item.asks.mapNotNull { tickOf(item, it)?.id }}"

/**
 * What the operator is filling in on a card: the labels of the options chosen
 * and the texts typed, by ask key, the keys of the asks whose tick they took
 * off or answered otherwise, and the button whose text they are typing.
 */
private class Filling(start: List<Answer>, unticked: List<String>, typing: String?) {
    val chosen = mutableStateMapOf<String, List<String>>().apply { start.forEach { a -> if (a.options.isNotEmpty()) put(a.ask, a.options) } }
    val texts = mutableStateMapOf<String, String>().apply { start.forEach { a -> a.text?.let { put(a.ask, it) } } }
    var unticked by mutableStateOf(unticked.toSet())
    var typing by mutableStateOf(typing)

    fun answers(item: Item): List<Answer> = filledIn(item, chosen, texts, unticked)
}

/**
 * An agent's card, as [cardLayout] lays it out: a stripe in the color of how
 * much it needs; the agent's title and place beside the corner row, whose menu
 * holds the reactions and the info, to leave the title room; what the agent
 * said, when it is open; each ask; the bottom row, with Send for all the
 * answers given; and its footer: what crook read and what the card's press said.
 */
@Composable
private fun AgentCard(card: Card, machine: Machine, moves: Moves, on: Handlers, showContext: Boolean, onContext: () -> Unit) {
    val item = card.item
    val host = card.key.host
    val context = LocalContext.current
    val send = sendOf(item)
    val layout = cardLayout(item)
    val contexts = remember(item, showContext) { if (showContext) contextBlocks(contextText(item)) else emptyList() }
    val ids = buildSet {
        item.actions.forEach { add(it.id) }
        if (send != null) add(sendId(item, send))
        add("snooze")
        add("context")
        add("more")
        item.asks.forEach { ask ->
            ask.actions.forEach { add(buttonId(ask, it)) }
            if (ask.command != null) add(copyId(ask))
            add(textId(ask))
        }
        contexts.forEachIndexed { i, block -> add(contextId(i, block)) }
    }
    val buttons = rememberButtonMoves(moves, itemKey(card), ids)
    val filling = remember(card.key) {
        // What was filled in comes back, also when its press did nothing or its answer was lost.
        val lost = card.press?.takeIf { it.outcome is Outcome.Lost }
        val draft = card.drafts.find { it.ask == null && it.action == send?.id }
        Filling(
            draft?.answers?.map { it.answer } ?: lost?.takeIf { it.action == send }?.input?.answers.orEmpty(),
            draft?.unticked ?: lost?.takeIf { it.action == send }?.let { untickedIn(item, it.input.answers) }.orEmpty(),
            card.drafts.find { it.text != null }?.let { "${it.ask}/${it.action}" },
        )
    }
    var snoozing by rememberSaveable(card.key.toString()) { mutableStateOf(false) }
    var picking by rememberSaveable(card.key.toString()) { mutableStateOf(false) }
    var closing by rememberSaveable(card.key.toString()) { mutableStateOf(false) }
    var showInfo by rememberSaveable(card.key.toString()) { mutableStateOf(false) }
    val close = item.actions.find { it.id == "close" }
    val answers = filling.answers(item)
    fun filled() {
        if (send != null) on.fill(host, item, send, filling.answers(item))
    }
    val stripe = categoryColor(categoryOf(item))
    Card(buttons.itself.fillMaxWidth(), colors = CardDefaults.cardColors(MaterialTheme.colorScheme.surfaceBright)) {
        Column(
            Modifier
                .fillMaxWidth()
                .drawBehind { drawRect(stripe, size = Size(4.dp.toPx(), size.height)) }
                .padding(start = 16.dp, bottom = 12.dp),
            verticalArrangement = Arrangement.spacedBy(12.dp),
        ) {
            Row(Modifier.padding(end = 4.dp), verticalAlignment = Alignment.CenterVertically) {
                Column(Modifier.weight(1f).padding(top = 12.dp)) {
                    if (HeaderPart.TITLE in layout.header) Text(agentTitle(item.agent), style = MaterialTheme.typography.titleMedium)
                    PlaceLine(host, item.agent, machine, layout.header)
                }
                val reactions = machine.list?.reactions.orEmpty()
                for (entry in layout.corner.filter { it != "info" && (it != "react" || reactions.isNotEmpty() || item.report != null) }) {
                    key(entry) {
                        val action = item.actions.find { it.id == entry }
                        when {
                            entry == "react" -> MoreButton(
                                reactions, machine.reactions(item), { on.react(host, item, it) },
                                showInfo.takeIf { item.report != null }, { showInfo = !showInfo }, buttons.button("more"),
                            )
                            entry == "context" -> {
                                val label = if (showContext) "Hide the context" else if (item.context != null) "Context" else "Context: nothing to read"
                                val color = if (showContext) MaterialTheme.colorScheme.primary else if (item.context != null) LocalContentColor.current else MaterialTheme.colorScheme.outline
                                CloseIconButton(onContext, buttons.button("context")) {
                                    Icon(painterResource(if (item.context != null) R.drawable.context else R.drawable.context_empty), label, Modifier.size(ICON), tint = color)
                                }
                            }
                            entry == "snooze" -> Box {
                                CloseIconButton({ snoozing = true }, buttons.button("snooze")) {
                                    Icon(painterResource(R.drawable.snooze), "Snooze", Modifier.size(ICON))
                                }
                                SnoozeMenu(snoozing, onClose = { snoozing = false }, onPick = { picking = true }) { millis -> on.snooze(host, item, millis) }
                                if (picking) {
                                    SnoozeTime(onCancel = { picking = false }) { millis ->
                                        picking = false
                                        on.snooze(host, item, millis)
                                    }
                                }
                            }
                            action?.target?.url != null -> TextButton({ navigate(context, host, item.agent, action.target) }, buttons.button(action.id), enabled = card.enabled, contentPadding = PaddingValues(horizontal = 8.dp)) { Text(action.label) }
                            action?.target != null -> JumpButton(host, item, action, buttons.button(action.id), card.enabled)
                            action != null -> CloseIconButton({ on.press(host, item, null, action, Input()) }, buttons.button(action.id), card.enabled) {
                                Icon(painterResource(R.drawable.dismiss), action.label, Modifier.size(ICON))
                            }
                        }
                    }
                }
            }
            Column(Modifier.padding(end = 12.dp), verticalArrangement = Arrangement.spacedBy(16.dp)) {
                if (showContext && HeaderPart.CONTEXT in layout.header) ContextInset(contexts, buttons)
                layout.asks.forEachIndexed { i, ask ->
                    key(ask.key) {
                        AskBlock(card, item.asks[i], ask, buttons, filling, on, ::filled, last = i == item.asks.lastIndex)
                    }
                }
                if (layout.bottom.isNotEmpty()) {
                    FlowRow(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp, Alignment.End)) {
                        for (id in layout.bottom) {
                            val action = item.actions.first { it.id == id }
                            key(id) {
                                if (action == send) {
                                    Button(
                                        { on.press(host, item, null, send, Input(answers = answers)) },
                                        buttons.button(sendId(item, send)),
                                        enabled = card.enabled && canSend(item, answers),
                                    ) { Text(sendLabel(answers)) }
                                } else if (action == close) {
                                    HoldButton(
                                        close.label,
                                        hint = "Hold to close",
                                        onHeld = { on.press(host, item, null, close, Input()) },
                                        onClick = { closing = true },
                                        buttons.button(close.id),
                                        card.enabled,
                                    )
                                } else {
                                    OutlinedButton({ on.press(host, item, null, action, Input()) }, buttons.button(action.id), enabled = card.enabled) { Text(action.label) }
                                }
                            }
                        }
                    }
                }
                if (closing && close != null) {
                    AlertDialog(
                        onDismissRequest = { closing = false },
                        title = { Text("Close this agent's terminal?") },
                        text = { Text("The agent stops and its terminal is removed. This can't be undone.") },
                        confirmButton = { TextButton({ closing = false; on.press(host, item, null, close, Input()) }) { Text(close.label) } },
                        dismissButton = { TextButton({ closing = false }) { Text("Cancel") } },
                    )
                }
                for (part in layout.footer) {
                    when (part) {
                        FooterPart.INFO -> if (showInfo) debugInfo(item, machine.readAt, machine.list?.crookVersion, System.currentTimeMillis())?.let { DebugBlock(it) }
                        FooterPart.MESSAGE -> {
                            if (card.drafts.any { it.mayHaveArrived }) {
                                Text(
                                    "A reply from a notification got no answer$MAY_HAVE_ARRIVED. It is filled in above.",
                                    style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.error,
                                )
                            }
                            for (said in machine.said.filter { it.unkept && it.on == item.id }) {
                                Text(said.text, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
                            }
                            card.press?.let { press -> PressText(press, layout.asks.find { it.key == press.ask?.key }?.number) }
                        }
                    }
                }
            }
        }
    }
}

/** What the agent said before it asked, its Markdown formatted, to select across its blocks. */
@Composable
private fun ContextInset(blocks: List<ContextBlock>, buttons: ButtonMoves) = Inset {
    val style = MaterialTheme.typography.bodyMedium
    SelectionContainer {
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            blocks.forEachIndexed { i, block ->
                val button = buttons.button(contextId(i, block))

                @Composable
                fun Marked(style: TextStyle, modifier: Modifier = Modifier) =
                    Text(pressableText(remember(block.text) { contextPieces(block.text) }), modifier.then(button), inlineContent = copyEnd, style = style)
                when (block) {
                    is ContextBlock.Heading -> Marked(MaterialTheme.typography.titleSmall)
                    is ContextBlock.Paragraph -> Marked(style)
                    is ContextBlock.Item -> Row(Modifier.padding(start = 16.dp * block.depth)) {
                        Text("${block.marker} ", style = style, color = MaterialTheme.colorScheme.onSurfaceVariant)
                        Marked(style, Modifier.weight(1f))
                    }
                    is ContextBlock.Code -> Surface(shape = MaterialTheme.shapes.extraSmall, color = MaterialTheme.colorScheme.surfaceContainerLowest) {
                        Row(Modifier.fillMaxWidth().padding(start = 8.dp)) {
                            Muted(block.text, Modifier.weight(1f).padding(vertical = 8.dp), fontFamily = FontFamily.Monospace)
                            CopyButton(block.text, "Copy the code", button)
                        }
                    }
                    is ContextBlock.Table -> Text(
                        pressableText(remember(block.text) { textPieces(block.text) }, icon = false),
                        Modifier.horizontalScroll(rememberScrollState()).then(button),
                        softWrap = false,
                        style = MaterialTheme.typography.bodySmall.copy(fontFamily = FontFamily.Monospace),
                    )
                }
            }
        }
    }
}

/** What crook read of a card's agent: [info]'s lines, then the report and the card, each selectable to copy. */
@Composable
private fun DebugBlock(info: DebugInfo) = Inset {
    info.lines.forEach { Muted(it) }
    @Composable
    fun raw(title: String, text: String) {
        Text(title, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.outline, modifier = Modifier.padding(top = 4.dp))
        SelectionContainer { Muted(text, fontFamily = FontFamily.Monospace) }
    }
    info.report?.let { raw("Agent's report", it) }
    raw("Card", info.card)
}

/**
 * One ask of a card, its parts as its [layout] has them: its number, when it
 * has one, beside its subject, which opens it, and its text; then the rest,
 * the box for a button's text after its buttons. The answer box keeps the
 * card's Send in sight above the keyboard when this is the [last] ask.
 */
@Composable
private fun AskBlock(card: Card, ask: Ask, layout: AskLayout, buttons: ButtonMoves, filling: Filling, on: Handlers, filled: () -> Unit, last: Boolean) {
    val item = card.item
    val host = card.key.host
    val context = LocalContext.current
    val title = ask.subject?.facts.orEmpty().find { it.name == "title" }
    val open = openAction(ask.actions)

    // What the box holds, if anything, takes the place of the ask's tick, and of an option where the ask takes one answer.
    fun type(text: String) {
        filling.texts[ask.key] = text
        if (text.isNotBlank()) {
            filling.unticked += ask.key
            if (!ask.multiSelect) filling.chosen.remove(ask.key)
        }
        filled()
    }

    @Composable
    fun part(part: AskPart) {
        when (part) {
            AskPart.SUBJECT -> ask.subject?.let { subject ->
                Column {
                    if (title != null) SelectionContainer { Text(title.value, style = MaterialTheme.typography.titleMedium, color = MaterialTheme.colorScheme.onSurface) }
                    Reference(subject, open, buttons.button("${ask.key}/open")) {
                        open?.target?.let { navigate(context, host, item.agent, it) }
                    }
                }
            }
            AskPart.TEXT -> SelectionContainer {
                Text(
                    pressableText(remember(ask.text) { textPieces(ask.text) }),
                    buttons.button(textId(ask)),
                    inlineContent = copyEnd,
                    style = MaterialTheme.typography.bodyMedium,
                    color = if (title != null) MaterialTheme.colorScheme.onSurfaceVariant else MaterialTheme.colorScheme.onSurface,
                )
            }
            AskPart.CHOICES -> Column {
                ask.options.forEachIndexed { i, option ->
                    val chosen = option.label in filling.chosen[ask.key].orEmpty()
                    fun choose() {
                        filling.chosen[ask.key] = chooseOption(ask, filling.chosen[ask.key].orEmpty(), option.label)
                        if (!chosen && !ask.multiSelect) filling.texts.remove(ask.key)
                        filling.unticked += ask.key
                        filled()
                    }
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .then(buttons.button("${ask.key}/choice-$i"))
                            .then(
                                if (ask.multiSelect) {
                                    Modifier.toggleable(chosen, enabled = card.enabled, role = Role.Checkbox) { choose() }
                                } else {
                                    Modifier.selectable(chosen, enabled = card.enabled, role = Role.RadioButton) { choose() }
                                },
                            ),
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        if (ask.multiSelect) Checkbox(chosen, onCheckedChange = null, enabled = card.enabled) else RadioButton(chosen, onClick = null, enabled = card.enabled)
                        Column(Modifier.padding(start = 8.dp, top = 4.dp, bottom = 4.dp)) {
                            Text(option.label, style = MaterialTheme.typography.bodyMedium)
                            option.description?.let { Muted(it) }
                        }
                    }
                }
            }
            AskPart.OPTIONS -> SelectionContainer {
                Column(Modifier.padding(start = 8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    for (option in ask.options) {
                        Column {
                            Text(option.label, style = MaterialTheme.typography.bodyMedium)
                            option.description?.let { Muted(it) }
                        }
                    }
                }
            }
            AskPart.COMMAND -> ask.command?.let { command ->
                Inset {
                    Row {
                        SelectionContainer(Modifier.weight(1f)) { Muted(command, fontFamily = FontFamily.Monospace) }
                        CopyButton(command, "Copy the command", buttons.button(copyId(ask)))
                    }
                }
            }
            AskPart.FACTS -> SelectionContainer {
                Inset {
                    shownFacts(ask.subject).forEach { fact ->
                        Row {
                            Muted(fact.name, Modifier.width(88.dp))
                            Muted(subjectRef(fact.value), Modifier.weight(1f))
                        }
                    }
                }
            }
            AskPart.TICK -> tickOf(item, ask)?.let { tick ->
                val ticked = filling.answers(item).any { it.ask == ask.key && it.action != null }
                Row(
                    Modifier
                        .fillMaxWidth()
                        .then(buttons.button(buttonId(ask, tick)))
                        .toggleable(ticked, enabled = card.enabled, role = Role.Checkbox) {
                            if (ticked) {
                                filling.unticked += ask.key
                            } else {
                                filling.unticked -= ask.key
                                filling.chosen.remove(ask.key)
                                filling.texts.remove(ask.key)
                            }
                            filled()
                        },
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Checkbox(ticked, onCheckedChange = null, enabled = card.enabled)
                    Text(tick.label, Modifier.padding(start = 8.dp, top = 4.dp, bottom = 4.dp), style = MaterialTheme.typography.bodyMedium)
                }
            }
            AskPart.BUTTONS -> {
                val own = layout.buttons.map { id -> ask.actions.first { it.id == id } }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                    for (action in own) {
                        key(action.id) {
                            val onClick = {
                                when {
                                    action.target != null -> navigate(context, host, item.agent, action.target)
                                    action.input == "text" -> filling.typing = buttonId(ask, action)
                                    else -> on.press(host, item, ask, action, Input())
                                }
                            }
                            val modifier = buttons.button(buttonId(ask, action))
                            if (actionWeight(action) == Weight.PRIMARY) {
                                Button(onClick, modifier, card.enabled) { Text(action.label) }
                            } else {
                                FilledTonalButton(onClick, modifier, card.enabled) {
                                    Column {
                                        Text(action.label)
                                        action.description?.let { Text(it, style = MaterialTheme.typography.bodySmall) }
                                    }
                                }
                            }
                        }
                    }
                }
                own.find { it.input == "text" && filling.typing == buttonId(ask, it) }?.let { typed ->
                    Column(buttons.button("${buttonId(ask, typed)}/input")) {
                        TextInput(
                            initial = card.drafts.find { it.ask == ask.key && it.action == typed.id }?.text
                                ?: card.press?.takeIf { it.action == typed && it.outcome is Outcome.Lost }?.input?.text.orEmpty(),
                            label = typed.label,
                            enabled = card.enabled,
                            onType = { on.draft(host, item, ask, typed, it) },
                            onSend = {
                                filling.typing = null
                                on.press(host, item, ask, typed, Input(text = it))
                            },
                            onCancel = {
                                on.draft(host, item, ask, typed, "")
                                filling.typing = null
                            },
                        )
                    }
                }
            }
            AskPart.SUGGESTIONS -> Column {
                Muted("Your assistant suggests")
                ask.suggestions.forEachIndexed { i, reply ->
                    val text = filling.texts[ask.key].orEmpty()
                    Row(
                        Modifier
                            .fillMaxWidth()
                            .then(buttons.button("${ask.key}/suggestion-$i"))
                            .selectable(text == reply, enabled = card.enabled, role = Role.RadioButton) { type(pickSuggestion(text, reply)) },
                        verticalAlignment = Alignment.CenterVertically,
                    ) {
                        RadioButton(text == reply, onClick = null, enabled = card.enabled)
                        Text(reply, Modifier.padding(start = 8.dp, top = 4.dp, bottom = 4.dp), style = MaterialTheme.typography.bodyMedium)
                    }
                }
            }
            AskPart.BOX -> OutlinedTextField(
                value = filling.texts[ask.key].orEmpty(),
                onValueChange = ::type,
                modifier = Modifier.fillMaxWidth().then(rememberAboveKeyboard(if (last) SEND_ROW else 0.dp)),
                label = { Text(if (ask.options.isNotEmpty()) "Another answer" else "Answer") },
                maxLines = 8,
                keyboardOptions = KeyboardOptions(capitalization = KeyboardCapitalization.Sentences),
            )
        }
    }

    val beside = setOf(AskPart.SUBJECT, AskPart.TEXT)
    Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (layout.number != null) {
                Box(Modifier.size(20.dp).background(MaterialTheme.colorScheme.secondaryContainer, CircleShape), contentAlignment = Alignment.Center) {
                    Text("${layout.number}", style = MaterialTheme.typography.labelSmall)
                }
            }
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(8.dp)) {
                layout.parts.filter { it in beside }.forEach { part(it) }
            }
        }
        layout.parts.filter { it !in beside }.forEach { part(it) }
    }
}

/**
 * The place line's [parts] of the card's header: where an agent runs, and its
 * machine, after a dot in the color of how the machine is doing; when it is not
 * up, also how, and when its cards were read.
 */
@Composable
private fun PlaceLine(host: String, agent: Agent, machine: Machine, parts: List<HeaderPart>) {
    val health = machine.health
    val where = whereLine(agent)
    val name = machineName(host)
    val down = health != Health.UP
    val readAt = machine.readAt?.takeIf { down }?.let { "as of ${timeText(it)}" }
    val place = parts - HeaderPart.TITLE - HeaderPart.CONTEXT
    Text(
        buildAnnotatedString {
            place.forEachIndexed { i, part ->
                if (i > 0) append(" · ")
                when (part) {
                    HeaderPart.WHERE -> append(where)
                    HeaderPart.MACHINE -> {
                        withStyle(SpanStyle(color = health.color)) { append("● ") }
                        append(listOfNotNull(if (down) "$name ${health.word}" else name, readAt).joinToString(" · "))
                    }
                    HeaderPart.TITLE, HeaderPart.CONTEXT -> Unit
                }
            }
        },
        Modifier.semantics {
            contentDescription = place.joinToString(", ") { part ->
                when (part) {
                    HeaderPart.WHERE -> where
                    HeaderPart.MACHINE -> listOfNotNull("$name ${health.word}", readAt).joinToString(", ")
                    HeaderPart.TITLE, HeaderPart.CONTEXT -> ""
                }
            }
        },
        color = MaterialTheme.colorScheme.onSurfaceVariant,
        style = MaterialTheme.typography.bodySmall,
    )
}

/** Jump's face: the Herdr app's own icon, or, when it is not installed, a terminal. */
@Composable
private fun HerdrIcon(description: String, enabled: Boolean) {
    val context = LocalContext.current
    val icon = remember(context) { herdrIcon(context)?.toBitmap()?.asImageBitmap() }
    if (icon != null) {
        Image(icon, description, Modifier.size(ICON).alpha(if (enabled) 1f else 0.38f))
    } else {
        Icon(painterResource(R.drawable.jump), description, Modifier.size(ICON))
    }
}

/**
 * A card's menu of what concerns crook and not the agent, lit while the card has
 * a reaction: the reactions in [choices], which keep it open for more than one,
 * and what crook read, unless [showInfo], whether that shows, is null.
 */
@Composable
private fun MoreButton(choices: List<Reaction>, set: Set<String>, onReact: (Reaction) -> Unit, showInfo: Boolean?, onInfo: () -> Unit, modifier: Modifier) {
    var open by remember { mutableStateOf(false) }
    Box {
        CloseIconButton({ open = true }, modifier) {
            Icon(painterResource(R.drawable.more), "More", Modifier.size(ICON), tint = if (set.isEmpty()) MaterialTheme.colorScheme.outline else MaterialTheme.colorScheme.primary)
        }
        DropdownMenu(open, { open = false }) {
            if (choices.isNotEmpty()) Text("React: only crook sees it", Modifier.padding(horizontal = 12.dp, vertical = 8.dp), MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
            for (choice in choices) {
                DropdownMenuItem(
                    text = { Text(choice.label) },
                    leadingIcon = { Checkbox(choice.id in set, onCheckedChange = null) },
                    onClick = { onReact(choice) },
                    modifier = Modifier.semantics { toggleableState = ToggleableState(choice.id in set) },
                )
            }
            if (showInfo != null) {
                if (choices.isNotEmpty()) HorizontalDivider()
                DropdownMenuItem(
                    text = { Text(if (showInfo) "Hide what crook read" else "What crook read") },
                    onClick = {
                        open = false
                        onInfo()
                    },
                )
            }
        }
    }
}

/**
 * The snoozes a card offers, each with the time it ends, as a menu under the
 * card's Snooze, ending on a time the operator picks. A choice's length is
 * taken again at the tap, so a menu left open still ends where it said.
 */
@Composable
private fun SnoozeMenu(open: Boolean, onClose: () -> Unit, onPick: () -> Unit, onSnooze: (millis: Long) -> Unit) {
    DropdownMenu(open, onClose) {
        val now = System.currentTimeMillis()
        Text("Snooze until", Modifier.padding(horizontal = 12.dp, vertical = 8.dp), MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.labelMedium)
        snoozeChoices(now).forEachIndexed { i, (label, millis) ->
            DropdownMenuItem(
                text = { Text(label) },
                trailingIcon = { Muted(DateUtils.formatDateTime(LocalContext.current, now + millis, DateUtils.FORMAT_SHOW_TIME)) },
                onClick = {
                    onClose()
                    onSnooze(snoozeChoices(System.currentTimeMillis())[i].second)
                },
            )
        }
        DropdownMenuItem(
            text = { Text("Pick a time…") },
            onClick = {
                onClose()
                onPick()
            },
        )
    }
}

/** Asks for the time a snooze ends, an hour on to start; it is part of its card, so it goes when the card does. */
@OptIn(ExperimentalMaterial3Api::class)
@Composable
private fun SnoozeTime(onCancel: () -> Unit, onSnooze: (millis: Long) -> Unit) {
    val soon = remember { LocalTime.now().plusHours(1) }
    val state = rememberTimePickerState(soon.hour, 0, DateFormat.is24HourFormat(LocalContext.current))
    AlertDialog(
        onDismissRequest = onCancel,
        title = { Text("Snooze until") },
        text = { TimePicker(state) },
        confirmButton = { TextButton({ onSnooze(untilNext(System.currentTimeMillis(), state.hour, state.minute)) }) { Text("Snooze") } },
        dismissButton = { TextButton(onCancel) { Text("Cancel") } },
    )
}

/**
 * A subject's reference, which is its Open. It needs nothing from the machine,
 * so it works whether or not the card's buttons do.
 */
@Composable
private fun Reference(subject: Subject, open: Action?, modifier: Modifier, onOpen: () -> Unit) {
    Row(
        modifier
            .clickable(enabled = open != null, onClickLabel = open?.label, onClick = onOpen)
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

@Composable
private fun TextInput(initial: String, label: String, enabled: Boolean, onType: (String) -> Unit, onSend: (String) -> Unit, onCancel: () -> Unit) {
    var text by rememberSaveable { mutableStateOf(initial) }
    val focus = remember { FocusRequester() }
    LaunchedEffect(Unit) { focus.requestFocus() }
    Column(rememberAboveKeyboard()) {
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
}

/** How much a card's Send takes under the last ask: the gap above it and the button. */
private val SEND_ROW = 64.dp

@Composable
private fun PressText(press: Press, number: Int?) {
    val label = press.action.label
    val (text, good) = when (val outcome = press.outcome) {
        null -> "$label: running…" to true
        is Outcome.Done -> (outcome.message ?: "$label: done") to true
        Outcome.Stale, is Outcome.Failed -> "$label: ${undoneText(outcome)}" to false
        is Outcome.Lost -> "$label: no answer (${outcome.reason}). " +
            (if (press.settled) "The card is still here, so check before you press again." else "Checking whether it ran…") to false
    }
    Text(
        if (number == null) text else "$number · $text",
        Modifier.padding(top = 4.dp),
        style = MaterialTheme.typography.bodySmall,
        color = if (good) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.error,
    )
}

@Composable
internal fun Muted(text: String, modifier: Modifier = Modifier, fontFamily: FontFamily? = null) =
    Text(text, modifier, MaterialTheme.colorScheme.onSurfaceVariant, fontFamily = fontFamily, style = MaterialTheme.typography.bodySmall)

@Composable
private fun Inset(content: @Composable ColumnScope.() -> Unit) =
    Surface(Modifier.fillMaxWidth(), shape = MaterialTheme.shapes.small, color = MaterialTheme.colorScheme.surfaceContainerHigh) {
        Column(Modifier.padding(8.dp), verticalArrangement = Arrangement.spacedBy(4.dp), content = content)
    }

/** How a machine is doing, with when its cards were read, for one that failed, when it is tried again, as of [now], and its crook's version. Why it failed is in its help. */
@Composable
private fun machineStatus(machine: Machine, now: Long): String = listOfNotNull(
    linkText(machine) ?: listOfNotNull("Connected", machine.readAt?.let { "read ${timeText(it)}" }).joinToString(" · "),
    machine.retryAt?.let { retryText(it - now) },
    machine.crookVersion?.let { "crook $it" },
).joinToString(" · ")

private fun retryText(millis: Long): String {
    val seconds = (millis + 999) / 1000
    return when {
        seconds <= 0 -> "retrying…"
        seconds < 60 -> "retrying in ${seconds}s"
        else -> "retrying in ${seconds / 60}m"
    }
}

@Composable
private fun linkText(machine: Machine): String? {
    val read = machine.readAt?.let { "last read ${timeText(it)}" }
    return when (val link = machine.link) {
        Link.Reachable -> null
        Link.Waiting -> listOfNotNull("connecting…", read).joinToString(" · ")
        is Link.Failed -> machine.health.word.replaceFirstChar { it.uppercase() }
    }
}

@Composable
internal fun timeText(at: Long): String {
    val date = if (DateUtils.isToday(at)) 0 else DateUtils.FORMAT_SHOW_DATE or DateUtils.FORMAT_ABBREV_MONTH
    return DateUtils.formatDateTime(LocalContext.current, at, DateUtils.FORMAT_SHOW_TIME or date)
}

// An agent that can't go on is the alarm; one that stopped without
// declaring anything recedes; work ready to wrap up is the accent.
@Composable
private fun categoryColor(category: Category): Color = when (category) {
    Category.WAITING -> MaterialTheme.colorScheme.error
    Category.UNKNOWN -> MaterialTheme.colorScheme.outline
    Category.LIMITED -> MaterialTheme.colorScheme.tertiary
    Category.DONE -> MaterialTheme.colorScheme.primary
}
