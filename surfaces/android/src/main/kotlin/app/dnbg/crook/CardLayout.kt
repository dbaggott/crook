package app.dnbg.crook

import kotlinx.serialization.SerialName
import kotlinx.serialization.Serializable

/**
 * What an item's card shows and in what order, by id and kind, which the card
 * draws in its own look: the [header]'s lines, and beneath them, by the icon
 * that opens it, the context; the [corner] row's entries,
 * `react`, `context`, `info`, the card's navigate actions by id, `snooze` and `dismiss`; each ask's
 * parts; the [bottom] row's buttons by action id; and the [footer], under every
 * button, so a press's message moves none. surfaces/card-layout/ holds it in
 * common with herdr-mod/inbox.js's cardLayout.
 */
@Serializable
data class CardLayout(
    val header: List<HeaderPart>,
    val corner: List<String>,
    val asks: List<AskLayout>,
    val bottom: List<String>,
    val footer: List<FooterPart>,
)

@Serializable
enum class FooterPart {
    @SerialName("info") INFO,
    @SerialName("message") MESSAGE,
}

@Serializable
enum class HeaderPart {
    @SerialName("title") TITLE,
    @SerialName("where") WHERE,
    @SerialName("machine") MACHINE,
    @SerialName("context") CONTEXT,
}

/** One ask's [parts], top to bottom, its [number] when the card has several, and its [buttons] by action id. */
@Serializable
data class AskLayout(
    val key: String,
    val number: Int? = null,
    val parts: List<AskPart>,
    val buttons: List<String> = emptyList(),
)

@Serializable
enum class AskPart {
    @SerialName("subject") SUBJECT,
    @SerialName("text") TEXT,
    @SerialName("choices") CHOICES,
    @SerialName("options") OPTIONS,
    @SerialName("command") COMMAND,
    @SerialName("facts") FACTS,
    @SerialName("tick") TICK,
    @SerialName("buttons") BUTTONS,
    @SerialName("suggestions") SUGGESTIONS,
    @SerialName("box") BOX,
}

/** The facts of [subject] laid out as label and value: all but its title, its headline, and the issues it closes, which follow its reference. */
fun shownFacts(subject: Subject?): List<Fact> = subject?.facts.orEmpty().filter { it.name != "title" && it.name != "closes" }

/** What [item]'s Context shows: what the agent said, or that it said nothing more, or, also for an older crook's card, that crook can't tell. */
fun contextText(item: Item): String = item.context
    ?: if (item.contextRead) "The agent said nothing more than this card shows." else "crook can't tell whether the agent said more. Its terminal shows it."

fun cardLayout(item: Item): CardLayout {
    val send = sendOf(item)
    val several = item.asks.size > 1
    return CardLayout(
        header = listOfNotNull(
            HeaderPart.TITLE,
            HeaderPart.WHERE.takeIf { whereLine(item.agent).isNotEmpty() },
            HeaderPart.MACHINE,
            HeaderPart.CONTEXT,
        ),
        corner = listOfNotNull("react", "context", "info".takeIf { item.report != null }) +
            item.actions.filter { it.kind == "navigate" }.map { it.id } +
            listOfNotNull("snooze", "dismiss".takeIf { item.actions.any { it.id == "dismiss" } }),
        asks = item.asks.mapIndexed { i, ask ->
            val open = openAction(ask.actions)
            val buttons = orderActions(ask.actions.filter { it != open && it != tickOf(item, ask) }).map { it.id }
            AskLayout(
                key = ask.key,
                number = if (several) i + 1 else null,
                parts = listOfNotNull(
                    AskPart.SUBJECT.takeIf { ask.subject != null },
                    AskPart.TEXT,
                    (if (send != null) AskPart.CHOICES else AskPart.OPTIONS).takeIf { ask.options.isNotEmpty() },
                    AskPart.COMMAND.takeIf { ask.command != null },
                    AskPart.FACTS.takeIf { shownFacts(ask.subject).isNotEmpty() },
                    AskPart.TICK.takeIf { tickOf(item, ask) != null },
                    AskPart.BUTTONS.takeIf { buttons.isNotEmpty() },
                    AskPart.SUGGESTIONS.takeIf { send != null && ask.suggestions.isNotEmpty() },
                    AskPart.BOX.takeIf { send != null },
                ),
                buttons = buttons,
            )
        },
        bottom = listOf("exit", "close").filter { id -> item.actions.any { it.id == id } } + listOfNotNull(send?.id),
        footer = listOfNotNull(FooterPart.INFO.takeIf { item.report != null }, FooterPart.MESSAGE),
    )
}
