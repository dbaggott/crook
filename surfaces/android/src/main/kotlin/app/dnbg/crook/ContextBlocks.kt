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

private fun tableText(rows: List<List<String>>): String {
    val widths = List(rows.maxOf { it.size }) { i -> maxOf(3, rows.maxOf { it.getOrElse(i) { "" }.length }) }
    fun line(row: List<String>, fill: Char) = widths.mapIndexed { i, w -> row.getOrElse(i) { "" }.padEnd(w, fill) }.joinToString(" | ").trimEnd()
    return (listOf(line(rows.first(), ' '), line(emptyList(), '-')) + rows.drop(1).map { line(it, ' ') }).joinToString("\n")
}

/** The longest line of a table, in characters, that a card on a phone has room for. */
private const val TABLE_WIDTH = 35
private val CODE_OR_BREAK = Regex("""(`+)[^`]+\1|\s*<br\s*/?>\s*""", RegexOption.IGNORE_CASE)

/** A [cell]'s text with its line breaks, which agents write as `<br>`, but for those in code. */
private fun brokenCell(cell: String) = CODE_OR_BREAK.replace(cell) { if (it.groupValues[1].isEmpty()) "\n" else it.value }

/**
 * A table's blocks: one [ContextBlock.Table] where a phone has room for it, or
 * it is empty. Any other has each row as a paragraph, its first cell, and an item for each
 * further one, all under their column's name, since those wrap.
 */
private fun tableBlocks(lines: List<String>): List<ContextBlock> {
    val rows = lines.filterIndexed { i, _ -> i != 1 }.map { row -> cellsOf(row).map(::brokenCell) }
    val text = tableText(rows)
    if (rows.drop(1).flatten().all { it.isEmpty() } || (rows.flatten().none { "\n" in it } && text.lines().all { it.length <= TABLE_WIDTH })) return listOf(ContextBlock.Table(text))
    val names = rows.first().map { it.replace("**", "").replace("\n", " ") }
    return rows.drop(1).flatMap { row ->
        row.mapIndexed { i, c -> if (c.isEmpty() || names.getOrElse(i) { "" }.isEmpty()) c else "**${names[i]}:** $c" }
            .filter { it.isNotEmpty() }
            .mapIndexed { i, said -> if (i == 0) ContextBlock.Paragraph(said) else ContextBlock.Item(said, "•", 0) }
    }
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
                blocks += tableBlocks(table)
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
