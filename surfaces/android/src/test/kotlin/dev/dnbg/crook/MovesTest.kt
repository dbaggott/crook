package dev.dnbg.inbox

import org.junit.Assert.assertEquals
import org.junit.Test

class MovesTest {
    private val last = layout(0f, "a" to 0, "b" to 100, "c" to 200)

    private fun layout(scrolled: Float, vararg offsets: Pair<String, Int>, keys: Set<String> = setOf("a", "b", "c", "d")) =
        Moves.Layout(keys, mapOf(*offsets), scrolled)

    @Test
    fun `scrolling moves nothing, what it brings into view included`() {
        assertEquals(emptySet<Any>(), moved(last, layout(-120.4f, "b" to -20, "c" to 80, "d" to 180)))
    }

    @Test
    fun `an item that moved by more than the list scrolled has moved`() {
        assertEquals(setOf("c"), moved(last, layout(-50f, "a" to -50, "b" to 50, "c" to 170)))
    }

    @Test
    fun `an item that is new has moved, even while the list scrolls`() {
        val next = layout(-50f, "a" to -50, "b" to 50, "c" to 150, "new" to 250, keys = setOf("a", "b", "c", "new"))
        assertEquals(setOf("new"), moved(last, next))
    }

    @Test
    fun `an item pulled into view by one that left has moved`() {
        assertEquals(setOf("b", "c", "d"), moved(last, layout(0f, "b" to 0, "c" to 100, "d" to 200, keys = setOf("b", "c", "d"))))
    }
}
