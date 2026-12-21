package app.dnbg.crook

import java.io.IOException
import java.util.concurrent.CopyOnWriteArrayList
import kotlin.time.Duration.Companion.seconds
import kotlinx.coroutines.CompletableDeferred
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

/** The identities the machines answer, and the rosters the phone sends them. */
class RosterTest {
    /** A server that answers a registration with [identity], once [answer] is complete, and records each roster it takes. */
    private class FakeMachine(@Volatile var identity: Identity?) : Server {
        val rosters = CopyOnWriteArrayList<List<Peer>>()
        val registrations = CopyOnWriteArrayList<RegisterRequest>()
        @Volatile var answer = CompletableDeferred(Unit)
        @Volatile var refuseRosters = false

        override suspend fun cards(fresh: Boolean) = ItemList(PROTOCOL_VERSION, "dev", items = emptyList(), observedAtMs = 1)
        override suspend fun press(request: ActRequest): Outcome = Outcome.Stale
        override suspend fun register(request: RegisterRequest): Identity? {
            registrations += request
            answer.await()
            return identity
        }
        override suspend fun unregister(request: UnregisterRequest) = Unit
        override suspend fun roster(request: RosterRequest) {
            assertEquals(PHONE, request.phone)
            if (refuseRosters) throw IOException("refused")
            rosters += request.peers
        }
    }

    @get:Rule
    val folder = TemporaryFolder()

    private val file by lazy { folder.root.resolve("inbox.json") }
    private val machines = mutableMapOf<String, FakeMachine>()

    private fun machine(host: String) = machines.getOrPut(host) { FakeMachine(identityOf(host)) }

    private val pushes = object : Pushes {
        override val phone = PHONE
        override suspend fun registration() = RegisterRequest(PHONE, "token", "key")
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

    /** Waits until [host] has last taken the roster of [peers], each at its own host. */
    private suspend fun rosterIs(host: String, vararg peers: String) {
        val want = peers.map { Peer(identityOf(it).id, identityOf(it).publicKey, it) }
        eventually { machine(host).rosters.lastOrNull() == want }
    }

    /** Lets every send that a change started end, and returns how many rosters each machine has taken. */
    private suspend fun settled(): Map<String, Int> {
        delay(300)
        return machines.mapValues { it.value.rosters.size }
    }

    @Test
    fun `a machine's identity is kept and saved, and an answer without one leaves it with none`() {
        following("enoki", "cremini") { inbox ->
            eventually { inbox.machines.value.all { it.identity != null } }
            assertEquals(identityOf("enoki"), inbox.machines.value.first { it.host == "enoki" }.identity)
            eventually { Store(file).load().machines.all { it.identity != null } }
        }
        val closed = Job()
        val reopened = Inbox(Store(file), CoroutineScope(closed)) { machine(it) }
        assertEquals(listOf(identityOf("enoki"), identityOf("cremini")), reopened.machines.value.map { it.identity })
        closed.cancel()

        // cremini's server goes back to a version without identities.
        machine("cremini").identity = null
        following { inbox ->
            eventually { inbox.machines.value.first { it.host == "cremini" }.identity == null }
            assertEquals(identityOf("enoki"), inbox.machines.value.first { it.host == "enoki" }.identity)
            rosterIs("enoki")
        }
    }

    @Test
    fun `after registering, each machine is sent every other machine with a known identity`() = following("enoki", "cremini", "shiitake") { _ ->
        machine("shiitake").identity = null
        rosterIs("enoki", "cremini")
        rosterIs("cremini", "enoki")
        // shiitake is too old to answer an identity, so it is in no roster, but it has one.
        rosterIs("shiitake", "enoki", "cremini")
    }

    @Test
    fun `adding, removing and replacing a machine sends the affected servers their new roster, and nothing to the others`() = following("enoki", "cremini") { inbox ->
        rosterIs("enoki", "cremini")
        rosterIs("cremini", "enoki")
        var before = settled()

        inbox.add("shiitake")
        rosterIs("enoki", "cremini", "shiitake")
        rosterIs("cremini", "enoki", "shiitake")
        rosterIs("shiitake", "enoki", "cremini")
        before = settled()

        // A machine with no identity changes no roster.
        machine("morel").identity = null
        inbox.add("morel")
        rosterIs("morel", "enoki", "cremini", "shiitake")
        assertEquals(before - "morel", settled() - "morel")

        inbox.remove("shiitake")
        rosterIs("enoki", "cremini")
        rosterIs("cremini", "enoki")
        rosterIs("morel", "enoki", "cremini")
        val removed = settled()
        assertEquals("shiitake is sent nothing once removed", before["shiitake"], removed["shiitake"])
        before = removed

        inbox.replace("cremini", "portobello")
        rosterIs("enoki", "portobello")
        rosterIs("portobello", "enoki")
        val after = settled()
        assertEquals("cremini is sent nothing once replaced", before["cremini"], after["cremini"])
    }

    @Test
    fun `a machine whose identity a later registration answers, or that answers a new one, is sent to the others`() = following("enoki", "cremini", "shiitake") { inbox ->
        rosterIs("enoki", "cremini", "shiitake")

        // cremini lost its identity and made another; its next registration answers it.
        machine("cremini").identity = Identity("new-cremini", "new-key")
        inbox.register()
        val renewed = Peer("new-cremini", "new-key", "cremini")
        eventually { machine("enoki").rosters.lastOrNull() == listOf(renewed, peer("shiitake")) }
        eventually { machine("shiitake").rosters.lastOrNull() == listOf(peer("enoki"), renewed) }
        rosterIs("cremini", "enoki", "shiitake")
    }

    @Test
    fun `a registration that answers later changes the others' rosters`() = runBlocking {
        machine("cremini").answer = CompletableDeferred()
        following("enoki", "cremini") {
            rosterIs("enoki")
            machine("cremini").answer.complete(Unit)
            rosterIs("enoki", "cremini")
            rosterIs("cremini", "enoki")
        }
    }

    @Test
    fun `a roster that was refused is sent again at the next change`() = following("enoki", "cremini") { inbox ->
        rosterIs("enoki", "cremini")
        machine("enoki").refuseRosters = true
        inbox.add("shiitake")
        rosterIs("cremini", "enoki", "shiitake")
        machine("enoki").refuseRosters = false
        inbox.remove("cremini")
        rosterIs("enoki", "shiitake")
    }

    private fun peer(host: String) = Peer(identityOf(host).id, identityOf(host).publicKey, host)

    companion object {
        const val PHONE = "phone"

        fun identityOf(host: String) = Identity("id-$host", "key-$host")
    }
}
