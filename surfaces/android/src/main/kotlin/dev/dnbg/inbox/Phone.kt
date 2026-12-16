package dev.dnbg.inbox

import com.google.crypto.tink.HybridDecrypt
import com.google.crypto.tink.InsecureSecretKeyAccess
import com.google.crypto.tink.KeysetHandle
import com.google.crypto.tink.RegistryConfiguration
import com.google.crypto.tink.TinkProtoKeysetFormat
import com.google.crypto.tink.hybrid.HybridConfig
import com.google.crypto.tink.hybrid.PredefinedHybridParameters
import java.io.File
import java.util.UUID
import kotlin.io.encoding.Base64
import kotlinx.serialization.Serializable

/**
 * Who this phone is to the machines: the id it registers under, and the key
 * pair their pushes are sealed for.
 */
class Phone private constructor(val id: String, private val keys: KeysetHandle) {
    /** The public key, as it goes to a machine. */
    val publicKey: ByteArray by lazy { TinkProtoKeysetFormat.serializeKeysetWithoutSecret(keys.publicKeysetHandle) }

    private val decrypt by lazy { keys.getPrimitive(RegistryConfiguration.get(), HybridDecrypt::class.java) }

    /** What [sealed] holds. Throws GeneralSecurityException when it was not sealed for this phone. */
    fun open(sealed: ByteArray): ByteArray = decrypt.decrypt(sealed, SEAL_CONTEXT)

    @Serializable
    private data class Stored(val id: String, val privateKey: String)

    companion object {
        /** Ties a push to its use. The server seals with the same. */
        private val SEAL_CONTEXT = "dnbg-inbox push".encodeToByteArray()

        init {
            HybridConfig.register()
        }

        /** The phone kept in [file], made there at the app's first start. */
        fun load(file: File): Phone {
            if (file.exists()) {
                val stored = wire.decodeFromString(Stored.serializer(), file.readText())
                return of(stored.id, Base64.decode(stored.privateKey))
            }
            val phone = Phone(UUID.randomUUID().toString(), KeysetHandle.generateNew(PredefinedHybridParameters.HPKE_X25519_HKDF_SHA256_AES_128_GCM))
            val privateKey = TinkProtoKeysetFormat.serializeKeyset(phone.keys, InsecureSecretKeyAccess.get())
            file.replace(wire.encodeToString(Stored.serializer(), Stored(phone.id, Base64.encode(privateKey))))
            return phone
        }

        fun of(id: String, privateKey: ByteArray) =
            Phone(id, TinkProtoKeysetFormat.parseKeyset(privateKey, InsecureSecretKeyAccess.get()))
    }
}
