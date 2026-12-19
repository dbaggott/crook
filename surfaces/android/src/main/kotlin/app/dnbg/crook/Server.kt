package app.dnbg.crook

import java.io.IOException
import java.util.concurrent.TimeUnit
import kotlin.coroutines.resume
import kotlin.coroutines.resumeWithException
import kotlinx.coroutines.suspendCancellableCoroutine
import kotlinx.serialization.SerializationException
import okhttp3.Call
import okhttp3.Callback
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

    /** Asks for the machine's events. Throws [IOException] unless the server took it. */
    suspend fun register(request: RegisterRequest)

    /** Ends them. Throws [IOException] unless the server took it. */
    suspend fun unregister(request: UnregisterRequest)
}

/** The port install.sh publishes the server at. */
const val SERVER_PORT = 8738

class HttpServer(private val base: HttpUrl, client: OkHttpClient = OkHttpClient()) : Server {
    // A connection keeps the ping interval of the client that opened it, and
    // the two below share theirs. The ping finds a dead one long before a
    // press's timeout does.
    private val pinging = client.newBuilder().pingInterval(10, TimeUnit.SECONDS).build()

    // The shorter connect time leaves room for its own error, which tells a
    // sleeping machine from a wrong name.
    private val listClient = pinging.newBuilder()
        .connectTimeout(5, TimeUnit.SECONDS)
        .callTimeout(10, TimeUnit.SECONDS)
        .build()

    // Merge waits on GitHub before it answers.
    private val pressClient = pinging.newBuilder()
        .readTimeout(PRESS_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .callTimeout(PRESS_TIMEOUT_SECONDS, TimeUnit.SECONDS)
        .build()

    override suspend fun cards(fresh: Boolean): ItemList {
        val (status, body) = listClient.newCall(request("v2/cards", fresh).build()).answer()
        if (status != 200) throw NotServing(errorMessage(status, body))
        return try {
            parseItemList(body)
        } catch (e: SerializationException) {
            throw NotServing("Unreadable answer: ${e.message}", e)
        }
    }

    override suspend fun press(request: ActRequest): Outcome {
        val body = OnceBody(wire.encodeToString(ActRequest.serializer(), request))
        val (status, answer) = try {
            pressClient.newCall(request("v2/act").post(body).build()).answer()
        } catch (e: IOException) {
            return Outcome.Lost(e.text())
        }
        // Tailscale answers for a server it can't reach, and its answer does
        // not say whether the press ran.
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

    override suspend fun register(request: RegisterRequest) {
        val (status, body) = post("v2/register", wire.encodeToString(RegisterRequest.serializer(), request))
        if (status != 200) throw IOException(errorMessage(status, body))
    }

    // A server too old to know the request never had the phone.
    override suspend fun unregister(request: UnregisterRequest) {
        val (status, body) = post("v2/unregister", wire.encodeToString(UnregisterRequest.serializer(), request))
        if (status != 200 && status != 404) throw IOException(errorMessage(status, body))
    }

    private suspend fun post(path: String, json: String) =
        listClient.newCall(request(path).post(json.toRequestBody("application/json".toMediaType())).build()).answer()

    private fun request(path: String, fresh: Boolean = false) = Request.Builder()
        .url(base.newBuilder().addPathSegments(path).apply { if (fresh) addQueryParameter("fresh", null) }.build())
        .header("Crook-Client", "android")

    // An inbox of another version answers an error in its own version, which
    // says which side to update.
    private fun errorMessage(status: Int, body: String) = try {
        wire.decodeFromString<ActResult>(body).let { versionProblem(it.version) ?: it.message }
    } catch (_: SerializationException) {
        null
    } ?: "HTTP $status"

    companion object {
        private const val PRESS_TIMEOUT_SECONDS = 120L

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

/** The failure in words: some exceptions have no message. */
/**
 * The machine answered, so it is up, but not with its cards: Tailscale's own
 * error when the server is not running, or the server's when it can't read
 * Herdr, refuses the phone, or is of another version.
 */
class NotServing(message: String, cause: Throwable? = null) : IOException(message, cause)

fun IOException.text(): String = message ?: javaClass.simpleName

private suspend fun Call.answer(): Pair<Int, String> = suspendCancellableCoroutine { waiting ->
    waiting.invokeOnCancellation { cancel() }
    enqueue(object : Callback {
        override fun onFailure(call: Call, e: IOException) {
            waiting.resumeWithException(e)
        }

        override fun onResponse(call: Call, response: Response) {
            val answer = try {
                response.use { it.code to it.body.string() }
            } catch (e: IOException) {
                waiting.resumeWithException(e)
                return
            }
            waiting.resume(answer)
        }
    })
}
