package app.dnbg.crook

import java.io.IOException
import java.io.InterruptedIOException
import java.net.ConnectException
import java.net.ServerSocket
import java.net.Socket
import java.net.SocketException
import java.net.SocketTimeoutException
import java.net.UnknownHostException
import java.util.concurrent.CopyOnWriteArrayList
import java.util.concurrent.TimeUnit
import kotlin.concurrent.thread
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import mockwebserver3.MockResponse
import mockwebserver3.MockWebServer
import mockwebserver3.SocketEffect
import okhttp3.HttpUrl.Companion.toHttpUrl
import okhttp3.OkHttpClient
import okhttp3.Protocol
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertThrows
import org.junit.Assert.assertTrue
import org.junit.Test

class ServerTest {
    private val web = MockWebServer().also { it.start() }

    private val server by lazy { HttpServer(web.url("/")) }
    private val request = ActRequest("t1:2:w3:k", "reply", text = "yes")

    @After
    fun close() = web.close()

    private fun answer(code: Int, body: String) = MockResponse.Builder().code(code).body(body).build()

    @Test
    fun `the cards are asked for with the app's header`() = runBlocking {
        web.enqueue(answer(200, Examples.text("item-list.json")))
        assertEquals(Examples.list("item-list.json"), server.cards())
        val sent = web.takeRequest()
        assertEquals("GET /v3/cards", "${sent.method} ${sent.url.encodedPath}")
        assertEquals(null, sent.url.queryParameterNames.singleOrNull())
        assertTrue(sent.headers["Crook-Client"] != null)
    }

    @Test
    fun `cards asked for fresh have their facts read again`() = runBlocking {
        web.enqueue(answer(200, Examples.text("item-list.json")))
        server.cards(fresh = true)
        assertEquals(setOf("fresh"), web.takeRequest().url.queryParameterNames)
    }

    @Test
    fun `a press is sent as JSON with the app's header`() = runBlocking {
        web.enqueue(answer(200, Examples.text("act-result.json")))
        assertEquals(Outcome.Done(null), server.press(request))
        val sent = web.takeRequest()
        assertEquals("POST /v3/act", "${sent.method} ${sent.url.encodedPath}")
        assertTrue(sent.headers["Crook-Client"] != null)
        assertTrue(sent.headers["Content-Type"]!!.startsWith("application/json"))
        assertEquals(Json.parseToJsonElement("""{"item": "t1:2:w3:k", "action": "reply", "text": "yes"}"""), Json.parseToJsonElement(sent.body!!.utf8()))
    }

    @Test
    fun `the assistant is read, changed by what the change names, and says what is wrong`() = runBlocking {
        val state = Examples.text("assistant-state.json")
        web.enqueue(answer(200, state))
        assertEquals(parseAssistantState(state), server.assistant())
        web.takeRequest().let { assertEquals("GET /v3/assistant", "${it.method} ${it.url.encodedPath}") }
        web.enqueue(answer(200, state))
        server.assistant(AssistantRequest(on = false))
        val sent = web.takeRequest()
        assertEquals("POST /v3/assistant", "${sent.method} ${sent.url.encodedPath}")
        assertTrue(sent.headers["Crook-Client"] != null)
        assertEquals("""{"on":false}""", sent.body!!.utf8())

        fun failure(answer: MockResponse) = web.enqueue(answer).let { assertThrows(IOException::class.java) { runBlocking { server.assistant(AssistantRequest(on = true)) } } }
        val refused = failure(answer(400, """{"protocolVersion": 7, "result": "failed", "message": "say what it may answer"}"""))
        assertTrue(refused is Refused)
        assertEquals("say what it may answer", refused.message)
        val old = failure(MockResponse.Builder().code(404).body("404 page not found").setHeader("Server", "crook/7.22.0").build())
        assertTrue(old.message!!, old.message!!.contains("crook self-upgrade"))
        assertEquals(Fault.SERVER, (failure(answer(502, "")) as NotServing).fault)
    }

    @Test
    fun `a registration is refused or taken, and its end needs the server's ok or an older server's 404`() = runBlocking {
        val registration = wire.decodeFromString(RegisterRequest.serializer(), Examples.text("register-request.json"))
        web.enqueue(answer(200, Examples.text("register-result.json")))
        val result = wire.decodeFromString(RegisterResult.serializer(), Examples.text("register-result.json"))
        assertEquals(Identity(result.id!!, result.publicKey!!), server.register(registration))
        val sent = web.takeRequest()
        assertEquals("POST /v3/register", "${sent.method} ${sent.url.encodedPath}")
        assertEquals(Json.parseToJsonElement(Examples.text("register-request.json")), Json.parseToJsonElement(sent.body!!.utf8()))
        // An older server answers without its identity.
        web.enqueue(answer(200, Examples.text("act-result.json")))
        assertEquals(null, server.register(registration))
        web.takeRequest()
        web.enqueue(answer(500, Examples.text("act-result.error.json")))
        assertThrows(IOException::class.java) { runBlocking { server.register(registration) } }

        val end = UnregisterRequest(registration.phone)
        web.enqueue(answer(404, Examples.text("act-result.error.json")))
        server.unregister(end)
        web.takeRequest()
        assertEquals("/v3/unregister", web.takeRequest().url.encodedPath)
        web.enqueue(answer(502, "Tailscale could not reach the server"))
        assertThrows(IOException::class.java) { runBlocking { server.unregister(end) } }
        web.enqueue(answer(500, Examples.text("act-result.error.json")))
        assertThrows(IOException::class.java) { runBlocking { server.unregister(end) } }
        Unit
    }

    @Test
    fun `each act result is its outcome`() = runBlocking {
        web.enqueue(answer(200, Examples.text("act-result.stale.json")))
        assertEquals(Outcome.Stale, server.press(request))
        web.enqueue(answer(500, Examples.text("act-result.error.json")))
        assertEquals(Outcome.Failed("Reply needs an answer"), server.press(request))
    }

    @Test
    fun `a list that can't be read says why`() {
        fun reason(response: MockResponse): String? {
            web.enqueue(response)
            return assertThrows(IOException::class.java) { runBlocking { server.cards() } }.message
        }
        assertEquals("refused: not the operator's Tailscale login", reason(answer(403, """{"protocolVersion":7,"result":"error","message":"refused: not the operator's Tailscale login"}""")))
        assertTrue(reason(answer(404, """{"protocolVersion":4,"result":"error","message":"no request GET /v3/cards"}"""))!!.contains("Update crook"))
        assertTrue(reason(answer(200, """{"protocolVersion":8,"items":[]}"""))!!.contains("Update the app"))
        assertEquals("HTTP 502", reason(answer(502, "")))
        assertTrue(reason(answer(200, "<html>"))!!.startsWith("Unreadable answer"))
    }

    @Test
    fun `a list that can't be read says where it broke`() {
        fun fault(response: MockResponse?): Fault {
            if (response == null) web.close() else web.enqueue(response)
            return assertThrows(IOException::class.java) { runBlocking { server.cards() } }.fault
        }
        assertEquals(Fault.SERVER, fault(answer(502, "")))
        assertEquals(Fault.CARDS, fault(answer(503, """{"protocolVersion":7,"result":"error","message":"could not read its records"}""")))
        assertEquals(Fault.REFUSED, fault(answer(403, """{"protocolVersion":7,"result":"error","message":"refused: not the operator's Tailscale login"}""")))
        assertEquals(Fault.VERSION, fault(answer(404, """{"protocolVersion":4,"result":"error","message":"no request GET /v3/cards"}""")))
        assertEquals(Fault.VERSION, fault(answer(200, """{"protocolVersion":8,"crookVersion":"8.0.0","lists":[]}""")))
        assertEquals(Fault.STRANGER, fault(answer(200, "<html>")))
        assertEquals(Fault.STRANGER, fault(answer(404, "not found")))
        assertEquals(Fault.UNPUBLISHED, fault(null))
    }

    @Test
    fun `a list asked for on a connection that gets no answer in time is the server's fault, not the machine's`() {
        web.enqueue(MockResponse.Builder().body("{}").headersDelay(15, TimeUnit.SECONDS).build())
        val failure = assertThrows(IOException::class.java) { runBlocking { server.cards() } }
        assertEquals(Fault.STUCK, failure.fault)
    }

    @Test
    fun `a failure with no answer says whether the name resolved and whether anything answered in time`() {
        fun failed(cause: Exception) = IOException("failed", cause)
        assertEquals(Fault.NAME, failed(UnknownHostException("nope.ts.net")).fault)
        assertEquals(Fault.SILENT, SocketTimeoutException("connect timed out").fault)
        assertEquals(Fault.SILENT, InterruptedIOException("timeout").fault)
        assertEquals(Fault.UNPUBLISHED, failed(ConnectException("Connection refused")).fault)
        assertEquals(Fault.UNKNOWN, failed(ConnectException("Network is unreachable")).fault)
        assertEquals(Fault.UNKNOWN, IOException("closed").fault)
    }

    // OkHttp would repeat the request after each of these by itself.
    @Test
    fun `a press whose answer is lost is sent exactly once`() = runBlocking {
        val losses = listOf(
            MockResponse.Builder().onRequestBody(SocketEffect.CloseSocket()).build(),
            MockResponse.Builder().onResponseStart(SocketEffect.CloseSocket()).build(),
            MockResponse.Builder().code(503).addHeader("Retry-After", "0").build(),
            MockResponse.Builder().code(408).build(),
            MockResponse.Builder().code(307).addHeader("Location", "/v3/act").build(),
        )
        for ((i, loss) in losses.withIndex()) {
            web.enqueue(loss)
            // What a second request would get.
            web.enqueue(answer(200, Examples.text("act-result.json")))
            val outcome = server.press(request)
            assertTrue("$i: $outcome", outcome is Outcome.Lost)
            assertTrue("$i", web.takeRequest(1, TimeUnit.SECONDS) != null)
            assertNull("$i", web.takeRequest(200, TimeUnit.MILLISECONDS))
            // Takes the answer no request took.
            server.cardsOrNull()
            web.takeRequest(1, TimeUnit.SECONDS)
        }
    }

    private suspend fun Server.cardsOrNull() = try {
        cards()
    } catch (_: IOException) {
        null
    }

    /** Passes bytes between a client and [to] until [frozen], as a phone's network does until it goes. */
    private class Network(private val to: Int) : AutoCloseable {
        private val listening = ServerSocket(0)
        private val sockets = CopyOnWriteArrayList<Socket>()
        val port get() = listening.localPort

        @Volatile var frozen = false

        init {
            thread(isDaemon = true) {
                try {
                    while (true) {
                        val client = listening.accept().also(sockets::add)
                        val server = Socket("localhost", to).also(sockets::add)
                        pass(client, server)
                        pass(server, client)
                    }
                } catch (_: SocketException) {
                    // Closed.
                }
            }
        }

        private fun pass(from: Socket, to: Socket) = thread(isDaemon = true) {
            try {
                val bytes = ByteArray(8192)
                while (true) {
                    val n = from.getInputStream().read(bytes)
                    if (n < 0) break
                    if (!frozen) to.getOutputStream().write(bytes, 0, n)
                }
            } catch (_: SocketException) {
                // Closed.
            }
        }

        override fun close() {
            listening.close()
            sockets.forEach(Socket::close)
        }
    }

    @Test
    fun `a press on a connection that died is lost long before its time limit`() = runBlocking {
        val http2 = listOf(Protocol.H2_PRIOR_KNOWLEDGE)
        web.protocols = http2
        Network(web.port).use { network ->
            val server = HttpServer("http://localhost:${network.port}/".toHttpUrl(), OkHttpClient.Builder().protocols(http2).build())
            web.enqueue(answer(200, Examples.text("item-list.json")))
            server.cards()
            network.frozen = true
            val lost = withTimeout(30.seconds) { server.press(request) }
            assertTrue("$lost", lost is Outcome.Lost)
        }
    }

    @Test
    fun `a press answered after 30 seconds is not lost`() = runBlocking {
        web.enqueue(MockResponse.Builder().body(Examples.text("act-result.json")).headersDelay(30, TimeUnit.SECONDS).build())
        assertEquals(Outcome.Done(null), server.press(request))
    }
}
