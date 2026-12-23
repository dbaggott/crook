package app.dnbg.crook

/**
 * Moves what the app holds under the names crook 6 gave an agent to the
 * agent's own, as a card with [Item.former] tells both. crook 6 named an agent
 * by its [address], and its cards and requests by that and its pid.
 */
class Renaming private constructor(private val address: String, pid: Int, private val name: String, private val was: String, private val now: String) {
    private val prefix = "$address:$pid:"

    /** [id] of a card or a request, under the agent's name when it was the agent's: the card's id [now] when it began with [was]. */
    fun id(id: String): String = when {
        id.startsWith(was) -> now
        names(id) -> "$name:${id.removePrefix(prefix)}"
        else -> id
    }

    /** Whether [id] is of a card or a request of the agent as crook 6 named them. */
    fun names(id: String): Boolean = id.startsWith(prefix)

    /** [agent], when it is not of this address, and otherwise its name now, also for an earlier agent of the terminal, whose cards the agent's end. */
    fun agent(agent: String): String = if (agent == address) name else agent

    fun card(card: Item): Item =
        if (names(card.id)) card.copy(id = id(card.id), request = card.request?.let(::id), agent = card.agent.copy(name = name)) else card

    companion object {
        /** That of [card]'s agent, or null when crook 6 never listed the card. */
        fun of(card: Item): Renaming? = card.former?.let { Renaming(it.agent, card.agent.pid, card.agent.key, it.id, card.id) }
    }
}

/** An agent's name as crook 7 and later give it, which no address of crook 6 is like. */
private val NAME = Regex("""\d+-\d+(-.*)?""")

/** Whether [agent] is what crook 6 named an agent. The events of a later crook that name agents alone say nothing of it. */
fun isFormer(agent: String): Boolean = !NAME.matches(agent)

/** The machine with everything it holds of [card]'s agent under the agent's name. */
fun Machine.renaming(card: Item): Machine {
    val to = Renaming.of(card) ?: return this
    return copy(
        snoozes = snoozes.map { s ->
            if (to.agent(s.agent) == s.agent) return@map s
            val id = to.id(s.id)
            s.copy(id = id, agent = to.agent(s.agent), request = s.request?.let(to::id), card = s.card?.let(to::card), former = s.id.takeIf { it != id })
        },
        unsent = unsent.map { it.copy(on = it.on?.let(to::id)) },
        said = said.map { it.copy(on = to.id(it.on)) },
        aware = aware.entries.associate { (agent, request) -> to.agent(agent) to to.id(request) },
    )
}
