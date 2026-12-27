package app.dnbg.crook

import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateMapOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import java.io.IOException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.async
import kotlinx.coroutines.awaitAll
import kotlinx.coroutines.coroutineScope
import kotlinx.coroutines.launch
import kotlinx.serialization.Serializable

/** How the operator's assistant is set on one machine, and what it did there, the latest first. */
@Serializable
data class AssistantState(
    val protocolVersion: Int,
    val setting: AssistantSetting,
    /** Why it can't work there, on or off. */
    val problem: String? = null,
    val acts: List<AssistantAct>,
)

@Serializable
data class AssistantSetting(
    val on: Boolean,
    val instructions: String,
    /** The repos, as owner/name, whose pull requests it may merge. */
    val mergeRepos: List<String>,
    /** When the operator last gave the instructions or repos, by the clock of the machine where they did, 0 for never. */
    val changedAtMs: Long,
    /** When they last turned it on or off, by such a clock, or null when no machine kept that. */
    val switchedAtMs: Long? = null,
    /** How long a card may wait for it before the operator sees it, or null of a crook that has no such wait, and when they last set that. */
    val waitSeconds: Int? = null,
    val waitChangedAtMs: Long? = null,
) {
    val words get() = AssistantWords(instructions, mergeRepos, waitSeconds)
}

/** One thing the assistant did, or, without [did], left to the operator, and [why]. */
@Serializable
data class AssistantAct(
    val decision: String,
    val atMs: Long,
    val about: String,
    val asked: List<String>,
    val did: String? = null,
    val why: String,
)

/** What to change of the setting: null stays as it is. */
@Serializable
data class AssistantRequest(val on: Boolean? = null, val instructions: String? = null, val mergeRepos: List<String>? = null, val waitSeconds: Int? = null)

/** What the assistant may do, as the operator says it, and how long a card may wait for it, or null for a wait not known. */
data class AssistantWords(val instructions: String, val mergeRepos: List<String>, val waitSeconds: Int? = null) {
    /** Whether they say the same as [other]. A wait not known differs from none. */
    fun same(other: AssistantWords?) = other != null && copy(waitSeconds = null) == other.copy(waitSeconds = null) &&
        (waitSeconds == null || other.waitSeconds == null || waitSeconds == other.waitSeconds)
}

/** The most seconds that a card can wait, as crook has it. */
const val MAX_WAIT = 600

/** The words as the operator types them, not saved yet, with a null [wait] while they typed none. */
data class AssistantDraft(val instructions: String, val repos: String, val wait: String? = null) {
    constructor(words: AssistantWords) : this(words.instructions, words.mergeRepos.joinToString("\n"), words.waitSeconds?.toString().orEmpty())

    val words get() = AssistantWords(instructions.trim(), repos.split(Regex("[\\s,]+")).filter { it.isNotEmpty() }, wait?.toIntOrNull())
}

/** The part of a machine's server that is about the assistant. */
interface AssistantServer {
    /**
     * The machine's assistant, after [change] if that is given. Throws
     * [IOException], whose message is for the operator, when it can't be read
     * or changed: [Refused] when the change makes no setting that can be.
     */
    suspend fun assistant(change: AssistantRequest? = null): AssistantState
}

/** The server took the request for a mistake of the operator's, which its message says. */
class Refused(message: String) : IOException(message)

/** What a machine said last of its assistant, and why its last request failed. */
data class AssistantAnswer(val state: AssistantState? = null, val error: String? = null)

/**
 * The operator's assistant on all their machines, [hosts]. Its changes run in
 * [scope], so that one outlives the screen it was made on. Used only on the main
 * thread.
 */
class Assistants(private val scope: CoroutineScope, private val hosts: () -> List<String>, private val server: (host: String) -> AssistantServer) {
    private val answers = mutableStateMapOf<String, AssistantAnswer>()

    /** How many requests to each machine began. Only the one begun last counts, so that a read from before a change does not undo what shows of it. */
    private val asked = mutableMapOf<String, Int>()

    private var typed by mutableStateOf<AssistantDraft?>(null)
    private var changing by mutableStateOf<AssistantRequest?>(null)
    private var job: Job? = null

    /** Why the last change was refused. */
    var refused by mutableStateOf<String?>(null)
        private set

    /** Whether a change is on its way to the machines. */
    val busy get() = changing != null

    fun answer(host: String) = answers[host] ?: AssistantAnswer()

    /** The setting to show: the one whose words were written last on any machine, or null when none has answered. */
    val setting get() = settings().maxByOrNull { it.changedAtMs }

    /** The words to show: those of [setting], with the wait set last on any machine. */
    val words get() = setting?.words?.copy(waitSeconds = settings().filter { it.waitSeconds != null }.maxByOrNull { it.waitChangedAtMs ?: 0 }?.waitSeconds)

    /**
     * Whether the switch shows on: one machine that is on is enough to need
     * turning off. One that did not answer last can't be, so it counts only when
     * none did, and never keeps the others from being turned on.
     */
    val on get() = changing?.on ?: hosts().map(::answer).filter { it.state != null }.let { known -> known.filter { it.error == null }.ifEmpty { known } }.any { it.state!!.setting.on }

    /** What the fields show. */
    val draft get() = words?.let(::AssistantDraft).let { shown -> typed?.let { it.copy(wait = it.wait ?: shown?.wait) } ?: shown }

    /** Whether some machine that answered has other words than the fields. */
    val unsaved get() = draft?.words.let { words -> settings().any { !it.words.same(words) } }

    /** What it did on all machines, each with its host, the latest first. */
    val acts get() = hosts().flatMap { host -> answer(host).state?.acts.orEmpty().map { host to it } }.sortedByDescending { it.second.atMs }

    private fun settings() = hosts().mapNotNull { answer(it).state?.setting }

    fun type(draft: AssistantDraft) {
        // What is as it was follows the setting again.
        val shown = words?.let(::AssistantDraft)
        typed = draft.takeIf { it != shown }?.let { it.copy(wait = it.wait.takeIf { wait -> wait != shown?.wait }) }
    }

    /** Turns it on with the words in the fields, or off, at once and whatever they are, on every machine. */
    fun turn(on: Boolean) = change(if (on) saying(on = true) else AssistantRequest(on = false))

    /** Gives every machine the words in the fields, and turns none on or off. */
    fun save() = change(saying())

    private fun saying(on: Boolean? = null) = draft?.words.let { AssistantRequest(on, it?.instructions, it?.mergeRepos, it?.waitSeconds) }

    /** Reads every machine's, unless a change is on its way, whose answers say the same. */
    suspend fun read() {
        if (!busy) askAll(null)
    }

    // A change still on its way, as one that a sleeping machine holds up, gives way.
    private fun change(change: AssistantRequest) {
        // Checked here too, since a crook that has no wait takes the rest of a change that the others refuse.
        if ((change.waitSeconds ?: 0) > MAX_WAIT) {
            refused = "A card can wait 0 to $MAX_WAIT seconds"
            return
        }
        job?.cancel()
        changing = change
        refused = null
        job = scope.launch {
            // What one refuses, all do, and what was typed stays to be put right.
            refused = askAll(change).firstNotNullOfOrNull { (it as? Refused)?.message }
            changing = null
            if (typed != null && draft?.words?.same(words) == true) typed = null
        }
    }

    /** Asks every machine at once, and returns why each that failed did. */
    private suspend fun askAll(change: AssistantRequest?): List<IOException?> = coroutineScope {
        hosts().map { host -> async { ask(host, change) } }.awaitAll()
    }

    private suspend fun ask(host: String, change: AssistantRequest?): IOException? {
        val turn = (asked[host] ?: 0) + 1
        asked[host] = turn
        val (state, failed) = try {
            // A crook that has no wait refuses a change that names one.
            server(host).assistant(if (answer(host).state?.setting?.waitSeconds == null) change?.copy(waitSeconds = null) else change) to null
        } catch (e: IOException) {
            null to e
        }
        if (asked[host] == turn) {
            // Without the server's own answer, nothing says whether a change reached it.
            val error = failed?.let { if (it is Refused || (it.fault.answered && it.fault.down == null)) it.text() else "no answer, so it may still have the setting from before" }
            answers[host] = AssistantAnswer(state ?: answer(host).state, error)
        }
        return failed
    }
}

/** How a machine's assistant is doing, in words, when the app shows the words [newest]. */
fun assistantLine(answer: AssistantAnswer, newest: AssistantWords?): String {
    if (answer.error != null) return answer.error
    val state = answer.state ?: return "asking it"
    val on = if (state.setting.on) "on" else "off"
    return when {
        state.problem != null -> "$on, and it can't work: ${state.problem}"
        !state.setting.words.copy(waitSeconds = null).same(newest) -> "$on, with other instructions or repos; press Save to give it these"
        !state.setting.words.same(newest) -> "$on, with another wait; press Save to give it this one"
        else -> on
    }
}
