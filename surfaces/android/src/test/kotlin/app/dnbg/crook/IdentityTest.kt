package app.dnbg.crook

import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

/** The identity each machine answers the phone's registration with. */
class IdentityTest {
    /** A server that answers a registration with [identity]. */
    private class FakeMachine(@Volatile var identity: Identity?) : Server {
        override suspend fun cards(fresh: Boolean) = ItemList(PROTOCOL_VERSION, "dev", items = emptyList(), observedAtMs = 1)
        override suspend fun press(request: ActRequest): Outcome = Outcome.Stale
        override suspend fun react(request: ReactRequest): Outcome = Outcome.Done(null)
        override suspend fun register(request: RegisterRequest): Identity? = identity
        override suspend fun unregister(request: UnregisterRequest) = Unit
    }

    @get:Rule
    val folder = TemporaryFolder()

    private val file by lazy { folder.root.resolve("inbox.json") }
    private val machines = mutableMapOf<String, FakeMachine>()

    private fun machine(host: String) = machines.getOrPut(host) { FakeMachine(identityOf(host)) }

    private val pushes = object : Pushes {
        override val phone = "phone"
        override suspend fun registration() = RegisterRequest("phone", "token", "key")
        override fun undone(host: String, card: Item, listed: Item?, time: Long, action: Action, outcome: Outcome) = Unit
        override fun listed(host: String, list: ItemList) = Unit
        override fun removed(host: String) = Unit
    }

    /** Runs [body] with an inbox in front that has [hosts]. */
    private fun following(vararg hosts: String, body: suspend CoroutineScope.(Inbox) -> Unit) = runBlocking {
        val running = Job(coroutineContext[Job])
        val scope = CoroutineScope(coroutineContext + running)
        val inbox = Inbox(Store(file), scope, pushes = pushes) { machine(it) }
        hosts.forEach(inbox::add)
        scope.launch { inbox.follow() }
        body(inbox)
        running.cancelAndJoin()
    }

    private suspend fun eventually(what: () -> Boolean) = withTimeout(5.seconds) { while (!what()) delay(10) }

    private fun Inbox.identity(host: String) = machines.value.first { it.host == host }.identity

    @Test
    fun `a machine's identity is kept and saved, and an answer without one leaves it with none`() {
        following("enoki", "cremini") { inbox ->
            eventually { inbox.machines.value.all { it.identity != null } }
            assertEquals(identityOf("enoki"), inbox.identity("enoki"))
            eventually { Store(file).load().machines.mapNotNull { it.identity } == listOf(identityOf("enoki"), identityOf("cremini")) }
        }
        val closed = Job()
        val reopened = Inbox(Store(file), CoroutineScope(closed)) { machine(it) }
        assertEquals(listOf(identityOf("enoki"), identityOf("cremini")), reopened.machines.value.map { it.identity })
        closed.cancel()

        // cremini's server goes back to a version without identities.
        machine("cremini").identity = null
        following { inbox ->
            eventually { inbox.identity("cremini") == null }
            assertEquals(identityOf("enoki"), inbox.identity("enoki"))
        }
    }

    private companion object {
        fun identityOf(host: String) = Identity("id-$host", "key-$host")
    }
}
