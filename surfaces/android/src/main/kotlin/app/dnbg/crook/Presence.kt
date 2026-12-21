package app.dnbg.crook

import kotlinx.serialization.Serializable

/**
 * What a machine last said of whether someone is at it: [present] until
 * [until], or away, because its screen is [locked] or for want of input since
 * [input], as of [time] on the machine's clock, which orders its reports.
 */
@Serializable
data class Presence(val present: Boolean, val until: Long, val time: Long, val input: Long = 0, val locked: Boolean = false) {
    /**
     * Until when it quiets the phone at [now], or null when it doesn't, with
     * the operator counted as away after [awayAfter] without input: [until]
     * while present, [awayAfter] after the last input once away, and not at
     * all once the screen locks.
     */
    fun quietUntil(now: Long, awayAfter: Long): Long? = when {
        present -> until
        locked -> null
        else -> input + awayAfter
    }?.takeIf { it > now }

    companion object {
        /**
         * The presence [event] says of its own machine, or null when it says
         * none: a presence event's, or the entry of a card's that names no
         * peer.
         */
        fun of(event: Event): Presence? = when {
            event.kind == Event.PRESENCE -> Presence(event.present == true, event.presentUntilMs ?: 0, event.observedAtMs, event.lastInputAtMs ?: 0, event.locked == true)
            else -> event.presence.find { it.machine == null }?.let { Presence(it.present, it.presentUntilMs ?: 0, it.observedAtMs, it.lastInputAtMs, it.locked == true) }
        }
    }
}

/**
 * When the quiet at [now] ends: the latest end of a presence of [machines]
 * that says someone is at a machine, with the operator counted as away after
 * [awayAfter] without input, or null when none quiets the phone.
 */
fun quietUntil(machines: List<Machine>, now: Long, awayAfter: Long): Long? =
    machines.mapNotNull { it.presence?.quietUntil(now, awayAfter) }.maxOrNull()
