package app.dnbg.crook

import androidx.compose.foundation.lazy.LazyListState
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.snapshotFlow
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.input.nestedscroll.NestedScrollConnection
import androidx.compose.ui.input.nestedscroll.NestedScrollSource
import androidx.compose.ui.input.pointer.PointerEventPass
import androidx.compose.ui.input.pointer.changedToDown
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.layout.LayoutCoordinates
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onPlaced
import kotlin.math.abs
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch

/** How long a button ignores presses after it appeared or moved, so that one can't land on a button that took another's place. */
const val SETTLE_MILLIS = 500L

/**
 * Which items of a list, and which buttons in them, have just moved on screen
 * by something other than scrolling, so that a press can't land on a button
 * that took another's place.
 */
class Moves(private val scope: CoroutineScope) {
    /** Tells how far the list scrolled. Goes on the list, as `Modifier.nestedScroll`. */
    val scrolling = object : NestedScrollConnection {
        override fun onPostScroll(consumed: Offset, available: Offset, source: NestedScrollSource): Offset {
            scrolled += consumed.y
            return Offset.Zero
        }
    }

    /** How far scrolling has moved the items since the list was first shown. */
    var scrolled = 0f
        private set

    /** The items as last laid out. */
    private var last = Layout(emptySet(), emptyMap(), 0f)

    /** The last move of each item and button that has not settled since. */
    private val moving = mutableMapOf<Any, Any>()

    fun settling(key: Any) = key in moving

    fun moved(keys: Collection<Any>) {
        if (keys.isEmpty()) return
        val move = Any()
        keys.forEach { moving[it] = move }
        scope.launch {
            delay(SETTLE_MILLIS)
            moving.values.removeAll { it === move }
        }
    }

    /** Every item's key, the offsets of the visible ones, and [scrolled] at the time. */
    data class Layout(val keys: Set<Any>, val offsets: Map<Any, Int>, val scrolled: Float)

    fun laidOut(next: Layout) {
        moved(moved(last, next))
        last = next
    }
}

/** The buttons of one item of the list: they move with it, and on their own inside it. */
class ButtonMoves(private val moves: Moves, private val item: Any) {
    private var origin: LayoutCoordinates? = null
    private var offered: Set<String>? = null

    /** Goes on the item's content, which the buttons' places are measured from. */
    val itself = Modifier.onPlaced { origin = it }

    /** Notes the buttons the item has now. Those it gained have just appeared. */
    fun offers(ids: Set<String>) {
        offered?.let { before -> moves.moved((ids - before).map(::key)) }
        offered = ids
    }

    /** Goes on the button [id], or on what holds the buttons a press opened. */
    @Composable
    fun button(id: String): Modifier {
        val last = remember { arrayOfNulls<Offset>(1) }
        return Modifier
            .onGloballyPositioned { button ->
                val at = origin?.takeIf { it.isAttached }?.localPositionOf(button) ?: return@onGloballyPositioned
                last[0]?.let { if ((at - it).getDistance() > 1f) moves.moved(listOf(key(id))) }
                last[0] = at
            }
            .pointerInput(this, id) {
                awaitPointerEventScope {
                    while (true) {
                        val event = awaitPointerEvent(PointerEventPass.Initial)
                        // A press that starts too soon is taken from the button. The list still scrolls under it.
                        if (moves.settling(item) || moves.settling(key(id))) {
                            event.changes.filter { it.changedToDown() }.forEach { it.consume() }
                        }
                    }
                }
            }
    }

    private fun key(id: String): Any = item to id
}

/** The visible items of [next] that something other than scrolling moved, or that are new, since [last]. */
fun moved(last: Moves.Layout, next: Moves.Layout): Set<Any> {
    val scroll = next.scrolled - last.scrolled
    // Offsets are whole pixels and a scroll is not.
    val moved = next.offsets.filter { (key, offset) -> last.offsets[key]?.let { abs(offset - it - scroll) > 1.5f } == true }.keys
    val appeared = next.offsets.keys - last.offsets.keys
    // Scrolling brings items into view; so does the list closing up.
    val pulled = scroll == 0f || moved.isNotEmpty()
    return moved + appeared.filter { pulled || it !in last.keys }
}

@Composable
fun rememberMoves(list: LazyListState, keys: Set<Any>): Moves {
    val scope = rememberCoroutineScope()
    val moves = remember { Moves(scope) }
    val current = rememberUpdatedState(keys)
    LaunchedEffect(moves, list) {
        snapshotFlow { Moves.Layout(current.value, list.layoutInfo.visibleItemsInfo.associate { it.key to it.offset }, moves.scrolled) }
            .collect(moves::laidOut)
    }
    return moves
}

/** Whether the last touch on what [modifier] goes on began while the item [key] had just moved, so that a swipe it starts is not taken. */
class Touch(private val moves: Moves, private val key: Any) {
    var early = false
        private set

    val modifier = Modifier.pointerInput(this) {
        awaitPointerEventScope {
            while (true) {
                val event = awaitPointerEvent(PointerEventPass.Initial)
                if (event.changes.any { it.changedToDown() }) early = moves.settling(key)
            }
        }
    }
}

@Composable
fun rememberTouch(moves: Moves, key: Any): Touch = remember(moves, key) { Touch(moves, key) }

/** The moves of the buttons [ids] of the item [key]. */
@Composable
fun rememberButtonMoves(moves: Moves, key: Any, ids: Set<String>): ButtonMoves {
    val buttons = remember(moves, key) { ButtonMoves(moves, key) }
    LaunchedEffect(buttons, ids) { buttons.offers(ids) }
    return buttons
}
