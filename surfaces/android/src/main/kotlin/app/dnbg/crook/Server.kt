package app.dnbg.crook

import java.io.IOException
import java.io.InterruptedIOException
import java.net.ConnectException
import java.net.UnknownHostException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.SerializationException
import okhttp3.Call
import okhttp3.Callback
import okhttp3.Connection
import okhttp3.EventListener
import okhttp3.HttpUrl
import okhttp3.MediaType
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.BufferedSink

/** How a press ended, as far as the app can tell. */
sealed interface Outcome {
    data class Done(val message: String?) : Outcome
    data object Stale : Outcome
    data class Failed(val message: String) : Outcome

    /** No answer came, so the press may or may not have run. */
    data class Lost(val reason: String) : Outcome
}

/** One machine's inbox server. */
interface Server {
    /**
     * The machine's cards, with their facts read again when [fresh]. Throws
     * [IOException], whose message is for the operator, when they can't be read:
     * [NotServing] when the machine answered, but not with them.
     */
    suspend fun cards(fresh: Boolean = false): ItemList

    /** Sends [request] once. */
    suspend fun press(request: ActRequest): Outcome

    /** Keeps a reaction, which can be sent again. */
    suspend fun react(request: ReactRequest): Outcome

    /**
     * Asks for the machine's events, and returns the machine's identity, or
     * null from a server older than identities. Throws [IOException] unless
     * the server took it.
     */
    suspend fun register(request: RegisterRequest): Identity?

    /** Ends them. Throws [IOException] unless the server took it. */
    suspend fun unregister(request: UnregisterRequest)
}

/** The port `crook setup --serve` publishes the server at. */
const val SERVER_PORT = 8738

class HttpServer(private val base: HttpUrl, client: OkHttpClient = OkHttpClient()) : Server, AssistantServer {
    // A connection keeps the ping interval of the client that opened it, and
    // the two below share theirs. The ping finds a dead one long before a
    // press's timeout does.
    private val pinging = client.newBuilder().pingInterval(10, TimeUnit.SECONDS).build()

    // The shorter connect time leaves room for its own error, which tells a
    // sleeping machine from a wrong name.
    private val listClient = pinging.newBuilder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .callTimeout(10, TimeUnit.SECONDS)
        .eventListenerFactory { call ->
            object : EventListener() {
                override fun connectionAcquired(call: Call, connection: Connection) {
                    call.request().tag(Connected::class.java)?.connected = true
                }
            }
        }
        .build()

    /** Whether a call got a connection: Tailscale publishes the port, so the machine is up. */
    private class Connected(@Volatile var connected: Boolean = false)

    // Merge waits on GitHub before it answers.
    private val pressClient = pinging.newBuilder()
        .readTimeout(PRESS_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .callTimeout(PRESS_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .build()

    override suspend fun cards(fresh: Boolean): ItemList {
        val connected = Connected()
        val (status, body, crookVersion) = try {
            listClient.newCall(request("v3/cards", fresh).tag(Connected::class.java, connected).build()).answer()
        } catch (e: InterruptedIOException) {
            // A dead connection the call reused is closed by its failed ping, so the read after it connects anew.
            if (connected.connected) throw NotServing("no answer in time: ${e.text()}", Fault.STUCK, e)
            throw e
        }
        if (status != 200) throw notServing(status, body, crookVersion)
        return try {
            parseItemList(body)
        } catch (e: OtherVersion) {
            throw NotServing(e.message!!, Fault.VERSION, e, crookVersion)
        } catch (e: SerializationException) {
            throw NotServing("Unreadable answer: ${e.message}", Fault.STRANGER, e)
        }
    }

    override suspend fun press(request: ActRequest): Outcome {
        val body = OnceBody(wire.encodeToString(ActRequest.serializer(), request))
        val (status, answer) = try {
            pressClient.newCall(request("v3/act").post(body).build()).answer()
        } catch (e: IOException) {
            return Outcome.Lost(e.text())
        }
        return outcome(status, answer)
    }

    private fun outcome(status: Int, answer: String): Outcome {
        // Tailscale answers for a server it can't reach, and its answer does
        // not say whether the request ran.
        val result = try {
            parseActResult(answer)
        } catch (_: SerializationException) {
            return Outcome.Lost("HTTP $status")
        }
        return when (result.result) {
            "ok" -> Outcome.Done(result.message)
            "stale" -> Outcome.Stale
            else -> Outcome.Failed(result.message ?: "HTTP $status")
        }
    }

    override suspend fun react(request: ReactRequest): Outcome {
        val (status, answer) = try {
            post("v3/react", wire.encodeToString(ReactRequest.serializer(), request))
        } catch (e: IOException) {
            return Outcome.Lost(e.text())
        }
        return outcome(status, answer)
    }

    override suspend fun register(request: RegisterRequest): Identity? {
        val (status, body) = post("v3/register", wire.encodeToString(RegisterRequest.serializer(), request))
        if (status != 200) throw IOException(errorMessage(status, body))
        return try {
            parseRegisterResult(body).identity
        } catch (e: SerializationException) {
            throw IOException("Unreadable answer: ${e.message}", e)
        }
    }

    // A server too old to know the request never had the phone.
    override suspend fun unregister(request: UnregisterRequest) {
        val (status, body) = post("v3/unregister", wire.encodeToString(UnregisterRequest.serializer(), request))
        if (status != 200 && status != 404) throw IOException(errorMessage(status, body))
    }

    override suspend fun assistant(change: AssistantRequest?): AssistantState {
        val (status, body, crookVersion) = if (change == null) {
            listClient.newCall(request("v3/assistant").build()).answer()
        } else {
            post("v3/assistant", wire.encodeToString(AssistantRequest.serializer(), change))
        }
        if (status == 404 && crookVersion != null) throw NotServing("its crook has no assistant yet; run crook self-upgrade there", Fault.VERSION, crookVersion = crookVersion)
        if (status != 200) throw notServing(status, body, crookVersion).let { if (status == 400 && it.fault != Fault.VERSION) Refused(it.text()) else it }
        return try {
            parseAssistantState(body)
        } catch (e: OtherVersion) {
            throw NotServing(e.message!!, Fault.VERSION, e, crookVersion)
        } catch (e: SerializationException) {
            throw NotServing("Unreadable answer: ${e.message}", Fault.STRANGER, e)
        }
    }

    private suspend fun post(path: String, json: String) =
        listClient.newCall(request(path).post(json.toRequestBody("application/json".toMediaType())).build()).answer()

    private fun request(path: String, fresh: Boolean = false) = Request.Builder()
        .url(base.newBuilder().addPathSegments(path).apply { if (fresh) addQueryParameter("fresh", null) }.build())
        .header("Crook-Client", "android")

    private fun errorMessage(status: Int, body: String) = notServing(status, body).text()

    // An inbox of another version answers an error in its own version, which
    // says which side to update. An answer that is not the server's comes from
    // Tailscale, whose 502 says the server behind it is not running.
    private fun notServing(status: Int, body: String, crookVersion: String? = null): NotServing {
        val result = try {
            wire.decodeFromString<ActResult>(body)
        } catch (_: SerializationException) {
            null
        }
        val version = result?.let { versionProblem(it.protocolVersion) }
        val fault = when {
            result == null -> if (status == 502) Fault.SERVER else Fault.STRANGER
            version != null -> Fault.VERSION
            status == 403 -> Fault.REFUSED
            status == 503 -> Fault.CARDS
            else -> Fault.STRANGER
        }
        return NotServing(version ?: result?.message ?: "HTTP $status", fault, crookVersion = crookVersion)
    }

    companion object {
        private const val PRESS_TIMEOUT_SECONDS = 270L

        fun at(host: String, client: OkHttpClient) =
            HttpServer(HttpUrl.Builder().scheme("https").host(host).port(SERVER_PORT).build(), client)
    }
}

/** A body OkHttp sends at most once, whatever the failure or the answer's status. */
private class OnceBody(json: String) : RequestBody() {
    private val bytes = json.encodeToByteArray()

    override fun contentType(): MediaType = "application/json".toMediaType()
    override fun contentLength() = bytes.size.toLong()
    override fun isOneShot() = true
    override fun writeTo(sink: BufferedSink) {
        sink.write(bytes)
    }
}

/** What has to be up, in order, for the phone to have a machine's cards. */
enum class Need { PHONE, MACHINE, PUBLISHED, SERVER }

/**
 * Where a read of a machine's cards most likely broke, as far as how it failed
 * shows: [reached] is the last [Need] known to be up, and [down] the one that
 * is down, if any. A machine that answered is up. A failure with no answer
 * marks nothing down: it can't tell the phone's side from the machine's.
 */
enum class Fault(val reached: Need?, val down: Need? = null) {
    /** Its name did not resolve: misspelt, or this phone is off the tailnet. Tailscale resolves a machine that is off too. */
    NAME(null),
    /**
     * No connection was made in time: the machine is asleep or off the
     * tailnet, or up with nothing published at the port, behind a firewall
     * that drops the connection rather than refusing it, as Windows' does.
     */
    SILENT(null),
    /** It refused the connection: up, with nothing published at the port. */
    UNPUBLISHED(Need.MACHINE, Need.PUBLISHED),
    /** Tailscale answered for the server, which is not running. */
    SERVER(Need.PUBLISHED, Need.SERVER),
    /** Tailscale took the request, and the server did not answer in time. */
    STUCK(Need.PUBLISHED, Need.SERVER),
    /** The server answered that it has no cards to give. */
    CARDS(Need.SERVER),
    /** The server refused this phone. */
    REFUSED(Need.SERVER),
    /** The server is of another version. */
    VERSION(Need.SERVER),
    /** Something answered at the port that is not a server this app reads. */
    STRANGER(Need.MACHINE),
    UNKNOWN(null),
    ;

    val answered: Boolean get() = reached != null

    init {
        require(down == null || answered) { "$name marks $down down without an answer" }
    }
}

/** The machine answered, so it is up, but not with its cards, for [fault]. [crookVersion] is of the crook on it, when the answer said. */
class NotServing(message: String, val fault: Fault, cause: Throwable? = null, val crookVersion: String? = null) : IOException(message, cause)

/** The failure in words: some exceptions have no message. */
fun IOException.text(): String = message ?: javaClass.simpleName

/** Where a read that ended in this failure broke. */
val IOException.fault: Fault get() = when {
    this is NotServing -> fault
    causes().any { it is UnknownHostException } -> Fault.NAME
    causes().any { it is ConnectException && it.message.orEmpty().contains("refused", ignoreCase = true) } -> Fault.UNPUBLISHED
    // A connect that ran out of time, or a call that did before it connected.
    causes().any { it is InterruptedIOException } -> Fault.SILENT
    else -> Fault.UNKNOWN
}

private fun Throwable.causes() = generateSequence(this) { it.cause }

/** [crookVersion] is of the server's crook, which names itself on all it answers, or null when something else answered. */
private data class HttpAnswer(val status: Int, val body: String, val crookVersion: String?)

private suspend fun Call.answer(): HttpAnswer = suspendCancellableCoroutine { waiting ->
    waiting.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) {
            waiting.resumeWithException(e)
        }

        override fun onResponse(call: Call, response: Response) {
            val answer = try {
                response.use {
                    HttpAnswer(it.code, it.body.string(), it.header("Server")?.takeIf { name -> name.startsWith("crook/") }?.removePrefix("crook/"))
                }
            } catch (e: IOException) {
                waiting.resumeWithException(e)
                return
            }
            waiting.resume(answer)
        }
    })
}
