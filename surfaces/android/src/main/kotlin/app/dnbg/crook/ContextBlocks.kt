package app.dnbg.crook

/** A block of an agent's Markdown, as [contextBlocks] finds it. */
sealed interface ContextBlock {
    val text: String

    data class Heading(override val text: String) : ContextBlock
    data class Item(override val text: String, val marker: String, val depth: Int) : ContextBlock
    data class Paragraph(override val text: String) : ContextBlock

    /** What a fence held, for a fixed-width font. */
    data class Code(override val text: String) : ContextBlock

    /** Rows whose columns line up in a fixed-width font. */
    data class Table(override val text: String) : ContextBlock
}

private val FENCE = Regex("""^(\s*)(`{3,}(?=[^`]*$)|~{3,})""")
private val TABLE_RULE = Regex("""^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$""")
private val HEADING = Regex("""^ {0,3}#{1,6}\s+(.+?)(\s+#+)?$""")
private val ITEM = Regex("""^(\s*)([-*+]|\d{1,9}[.)])\s+(.+)$""")
private val CELL_END = Regex("""(?<!\\)\|""")
private val ROW_ENDS = Regex("""^\||(?<!\\)\|$""")

private fun cellsOf(row: String) = row.trim().replace(ROW_ENDS, "").split(CELL_END).map { it.trim().replace("\\|", "|") }

private fun tableText(lines: List<String>): String {
    val rows = lines.filterIndexed { i, _ -> i != 1 }.map(::cellsOf)
    val widths = List(rows.maxOf { it.size }) { i -> maxOf(3, rows.maxOf { it.getOrElse(i) { "" }.length }) }
    fun line(row: List<String>, fill: Char) = widths.mapIndexed { i, w -> row.getOrElse(i) { "" }.padEnd(w, fill) }.joinToString(" | ").trimEnd()
    return (listOf(line(rows.first(), ' '), line(emptyList(), '-')) + rows.drop(1).map { line(it, ' ') }).joinToString("\n")
}

private fun closes(line: String, fence: String) = line.trim().let { it.length >= fence.length && it.all { c -> c == fence[0] } }

/**
 * An agent's Markdown [text] as the blocks to draw. What agents seldom write,
 * such as a quote, stays as typed. The web app makes the same ones, by
 * surfaces/card-layout/context-blocks.json.
 */
fun contextBlocks(text: String): List<ContextBlock> {
    val blocks = mutableListOf<ContextBlock>()
    val lines = text.split("\n")
    // Whether the next line may go on with the last block.
    var open = false
    var i = 0
    while (i < lines.size) {
        val line = lines[i].trimEnd()
        val fence = FENCE.find(lines[i])
        val heading = HEADING.find(line)
        val item = ITEM.find(line)
        val last = blocks.lastOrNull().takeIf { open }
        open = false
        when {
            fence != null -> {
                val (indent, marks) = fence.destructured
                val code = lines.drop(i + 1).takeWhile { !closes(it, marks) }
                blocks += ContextBlock.Code(code.joinToString("\n") { it.drop(minOf(indent.length, it.length - it.trimStart().length)) })
                i += code.size + 1
            }
            line.isEmpty() -> Unit
            "|" in line && lines.getOrNull(i + 1)?.let { "|" in it && TABLE_RULE.matches(it) } == true -> {
                val table = lines.drop(i).takeWhile { "|" in it }
                blocks += ContextBlock.Table(tableText(table))
                i += table.size - 1
            }
            heading != null -> blocks += ContextBlock.Heading(heading.groupValues[1])
            item != null -> {
                val (indent, marker, said) = item.destructured
                blocks += ContextBlock.Item(said, if (marker[0].isDigit()) marker else "•", minOf(4, indent.replace("\t", "  ").length / 2))
                open = true
            }
            last is ContextBlock.Paragraph -> {
                blocks[blocks.lastIndex] = last.copy(text = "${last.text}\n$line")
                open = true
            }
            last is ContextBlock.Item && line[0].isWhitespace() -> {
                blocks[blocks.lastIndex] = last.copy(text = "${last.text}\n${line.trim()}")
                open = true
            }
            else -> {
                blocks += ContextBlock.Paragraph(line)
                open = true
            }
        }
        i++
    }
    return blocks
}

private val LABEL = Regex("""\[([^\[\]\n]+)]\($""")

/**
 * A block's [text] in pieces, as [textPieces] has them, but without the marks
 * around bold, and with a link's label in place of its address.
 */
fun contextPieces(text: String): List<TextPiece> {
    val found = mutableListOf<TextPiece>()
    val all = textPieces(text).toMutableList()
    for (i in all.indices) {
        val piece = all[i]
        val after = all.getOrNull(i + 1)
        val label = if (piece.press == PiecePress.OPEN && after?.text?.startsWith(")") == true) LABEL.find(found.joinToString("") { it.text }) else null
        if (label == null) {
            found += piece
            continue
        }
        var length = label.value.length
        while (length > 0) {
            val last = found.removeAt(found.lastIndex)
            if (last.text.length > length) found += last.copy(text = last.text.dropLast(length))
            length -= last.text.length
        }
        found += piece.copy(text = label.groupValues[1].replace("`", ""))
        all[i + 1] = after!!.copy(text = after.text.drop(1))
    }
    val pieces = mutableListOf<TextPiece>()
    // Where in pieces the bold mark stands that nothing closed yet.
    var opened: Int? = null
    found.forEachIndexed { i, piece ->
        if (piece.press != null) {
            pieces += piece
            return@forEachIndexed
        }
        val runs = piece.text.split("**")
        runs.forEachIndexed { n, run ->
            if (n > 0) {
                val before = (if (n == 1 && runs[0].isEmpty()) found.getOrNull(i - 1)?.text else runs[n - 1])?.lastOrNull() ?: ' '
                val after = (if (n == runs.lastIndex && run.isEmpty()) found.getOrNull(i + 1)?.text else run)?.firstOrNull() ?: ' '
                val from = opened
                if (from != null && !before.isWhitespace()) {
                    pieces.removeAt(from)
                    for (at in from until pieces.size) pieces[at] = pieces[at].copy(bold = true)
                    opened = null
                } else {
                    if (from == null && !after.isWhitespace() && !before.isLetterOrDigit() && before != '/') opened = pieces.size
                    pieces += TextPiece("**", null)
                }
            }
            if (run.isNotEmpty()) pieces += TextPiece(run, null)
        }
    }
    return pieces.filter { it.text.isNotEmpty() }
}
