package app.dnbg.crook

import kotlinx.serialization.ExperimentalSerializationApi
import kotlinx.serialization.SerializationException
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.longOrNull
import java.time.Instant
import java.time.ZoneId
import java.time.format.DateTimeFormatter

/**
 * What a card's info shows, as herdr-mod/inbox.js's debugInfo: readable
 * [lines], the [report] as written, laid out when it is JSON, and the [card] as
 * listed, without the report.
 */
data class DebugInfo(val lines: List<String>, val report: String?, val card: String)

@OptIn(ExperimentalSerializationApi::class)
private val laidOut = Json(wire) {
    prettyPrint = true
    prettyPrintIndent = "  "
}

private val clock = DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm:ss")

/**
 * What [item]'s info shows, or null from a crook that sends no report. [listed]
 * is when its machine's cards were read, by the crook of [crookVersion], and
 * [now] the time to count back from, both in Unix milliseconds, and [zone] the
 * zone to show times in.
 */
fun debugInfo(item: Item, listed: Long?, crookVersion: String?, now: Long, zone: ZoneId = ZoneId.systemDefault()): DebugInfo? {
    val r = item.report ?: return null
    val a = item.agent
    val report = r.raw?.let {
        try {
            Json.parseToJsonElement(it) as? JsonObject
        } catch (_: SerializationException) {
            null
        }
    }
    fun at(ms: Long) = "${clock.format(Instant.ofEpochMilli(ms).atZone(zone))}, ${ago(now - ms)}"
    val lines = buildList {
        report?.get("time")?.let { runCatching { it.jsonPrimitive.longOrNull }.getOrNull() }?.let { add("Agent reported ${at(it)}") }
        listed?.let { add("Cards fetched ${at(it)}") }
        crookVersion?.let { add("crook $it") }
        add(if (a.address != null) "Terminal pid ${a.pid}, Herdr turn ${a.turn}, ${a.status}" else "Process ${a.pid}, turn ${a.turn}, ${a.status}")
        a.message?.takeIf { it.isNotEmpty() }?.let { add("${if (a.address != null) "Herdr" else "Its status"} says: $it") }
        when (r.state) {
            "none" -> add("The agent has reported nothing")
            "refused" -> add("Report refused: ${r.error}")
        }
    }
    return DebugInfo(
        lines,
        r.raw?.let { raw -> report?.let { laidOut.encodeToString(JsonElement.serializer(), it) } ?: raw },
        laidOut.encodeToString(Item.serializer(), item.copy(report = null)),
    )
}

/** How long ago a span of milliseconds was, in its largest whole unit. */
private fun ago(ms: Long): String {
    if (ms < 0) return "in the future"
    val s = ms / 1000
    for ((unit, size) in listOf("d" to 86400L, "h" to 3600L, "m" to 60L)) if (s >= size) return "${s / size}$unit ago"
    return "${s}s ago"
}
