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
            else -> event.presence.find { it.machine == null }?.presence
        }
    }
}

/** [presence] when it is newer than [held], and otherwise [held]. */
fun newer(held: Presence?, presence: Presence?): Presence? = if (presence != null && presence.time > (held?.time ?: 0)) presence else held

/**
 * What a machine's card said of the peer [id], which that machine reaches at
 * [address], for a peer the phone has no machine with that id for.
 */
@Serializable
data class Relayed(val id: String, val address: String, val presence: Presence)

/**
 * The machines with the peers' reports that a card of [host] carries: each
 * applied, when newer, to the machine whose identity has its id, or else kept
 * under its id on [host], when newer than what any machine holds under it.
 */
fun List<Machine>.relay(host: String, entries: List<PresenceEntry>): List<Machine> = entries.fold(this) { all, entry ->
    val id = entry.machine ?: return@fold all
    val presence = entry.presence
    when {
        all.any { it.identity?.id == id } -> all.map { if (it.identity?.id == id) it.copy(presence = newer(it.presence, presence)) else it }
        all.flatMap { it.relayed }.any { it.id == id && it.presence.time >= presence.time } -> all
        else -> all.map { m ->
            val others = m.relayed.filterNot { it.id == id }
            if (m.host == host) m.copy(relayed = others + Relayed(id, entry.address ?: id, presence)) else m.copy(relayed = others)
        }
    }
}

/**
 * The machines once [host] answered with [identity]: what any machine held
 * under its id merges into its presence, the newer kept, and is dropped.
 */
fun List<Machine>.identified(host: String, identity: Identity?): List<Machine> {
    val held = flatMap { it.relayed }.filter { it.id == identity?.id }.maxByOrNull { it.presence.time }
    return map { m ->
        val others = m.relayed.filterNot { it.id == identity?.id }
        if (m.host == host) m.copy(identity = identity, relayed = others, presence = newer(m.presence, held?.presence)) else m.copy(relayed = others)
    }
}

/**
 * When the quiet at [now] ends: the latest end of a presence that [machines]
 * hold, their own or a peer's they relayed, that says someone is at a machine,
 * with the operator counted as away after [awayAfter] without input, or null
 * when none quiets the phone.
 */
fun quietUntil(machines: List<Machine>, now: Long, awayAfter: Long): Long? =
    machines.flatMap { m -> listOfNotNull(m.presence) + m.relayed.map { it.presence } }.mapNotNull { it.quietUntil(now, awayAfter) }.maxOrNull()
