package app.dnbg.crook

import kotlinx.serialization.Serializable

/**
 * What a machine last said of whether someone is at it: [present] until
 * [until], as of [time] on the machine's clock, which orders its reports, and
 * [heard] on the phone's.
 */
@Serializable
data class Presence(val present: Boolean, val until: Long, val time: Long, val heard: Long) {
    /** Whether it says someone is at the machine at [now]. */
    fun at(now: Long) = present && until > now

    companion object {
        /** The presence [event] says, heard at [at], or null when it says none. */
        fun of(event: Event, at: Long): Presence? =
            if (event.kind == Event.PRESENCE) Presence(event.present == true, event.until ?: 0, event.time, at) else null
    }
}

/**
 * When the quiet at [now] ends: the latest end of a presence of [machines]
 * that says someone is at a machine and was heard after the app was last
 * [opened], or null when none quiets the phone.
 */
fun quietUntil(machines: List<Machine>, now: Long, opened: Long): Long? =
    machines.mapNotNull { m -> m.presence?.takeIf { it.at(now) && it.heard > opened }?.until }.maxOrNull()
