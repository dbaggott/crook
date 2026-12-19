package dev.dnbg.inbox

import java.security.GeneralSecurityException
import kotlin.io.encoding.Base64
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Assert.assertThrows
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder

class PhoneTest {
    @get:Rule
    val folder = TemporaryFolder()

    private val example = Json.parseToJsonElement(Examples.text("sealed/event.card.json")).jsonObject
    private fun bytes(key: String) = Base64.decode(example.getValue(key).jsonPrimitive.content)

    @Test
    fun `the app opens what the server sealed`() {
        val phone = Phone.of("phone", bytes("private_key"))
        assertEquals(parseEvent(Examples.text("event.card.json")), parseEvent(phone.open(bytes("sealed")).decodeToString()))
        val registered = wire.decodeFromString(RegisterRequest.serializer(), Examples.text("register-request.json"))
        assertEquals(registered.publicKey, Base64.encode(phone.publicKey))
    }

    @Test
    fun `another phone's key does not open it`() {
        val phone = Phone.load(folder.root.resolve("phone.json"))
        assertThrows(GeneralSecurityException::class.java) { phone.open(bytes("sealed")) }
    }

    @Test
    fun `the phone is the same at the next start`() {
        val file = folder.root.resolve("phone.json")
        val first = Phone.load(file)
        val next = Phone.load(file)
        assertEquals(first.id, next.id)
        assertArrayEquals(first.publicKey, next.publicKey)
    }
}
