package app.dnbg.crook

/** What a press on a piece of an agent's text does. */
enum class PiecePress { COPY, OPEN }

/** A piece of an agent's text, which a press copies, or for a link opens its [url], when it has a [press]. */
data class TextPiece(val text: String, val press: PiecePress?, val url: String? = text.takeIf { press == PiecePress.OPEN }, val bold: Boolean = false)

/** What an agent put in backticks, on one line, and the web links outside them. */
private val PRESSABLE = Regex("""(?<!`)(`+)(?!`)(.+?)(?<!`)\1(?!`)|https?://[^\s\p{Z}<>"`]+""", RegexOption.IGNORE_CASE)

private val NO_LINK = Regex("https?:/*", RegexOption.IGNORE_CASE)

/** A web link without what only follows it in its sentence or its Markdown. */
private fun trimLink(found: String): String {
    var link = found.substringBefore("](")
    fun unmatched(open: Char, close: Char) = link.endsWith(close) && link.count { it == close } > link.count { it == open }
    while (link.isNotEmpty() && (link.last() in ".,;:!?'’”*_~" || unmatched('(', ')') || unmatched('[', ']'))) link = link.dropLast(1)
    return link
}

/**
 * An agent's [text] in pieces: what was in backticks copies, and a web link
 * opens. Joined, they are the text as it was. The web app and the Herdr mod find
 * the same ones, by surfaces/card-layout/text-spans.json.
 */
fun textPieces(text: String): List<TextPiece> = buildList {
    var from = 0
    fun add(to: Int, press: PiecePress?) {
        if (to > from) add(TextPiece(text.substring(from, to), press))
        from = maxOf(from, to)
    }
    var match = PRESSABLE.find(text)
    while (match != null) {
        val ticks = match.groups[1]?.value?.length ?: 0
        val found = if (ticks > 0) match.groups[2]!!.value else trimLink(match.value)
        var next = match.range.last + 1
        if (ticks > 0 || !NO_LINK.matches(found)) {
            add(match.range.first + ticks, null)
            add(from + found.length, if (ticks > 0) PiecePress.COPY else PiecePress.OPEN)
            next = from + ticks
        }
        match = PRESSABLE.find(text, next)
    }
    add(text.length, null)
}
