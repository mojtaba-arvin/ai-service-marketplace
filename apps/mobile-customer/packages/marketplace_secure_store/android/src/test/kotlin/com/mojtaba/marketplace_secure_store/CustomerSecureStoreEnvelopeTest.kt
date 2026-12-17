package com.mojtaba.marketplace_secure_store

import java.nio.charset.StandardCharsets
import javax.crypto.AEADBadTagException
import javax.crypto.spec.SecretKeySpec
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertNotEquals
import org.junit.Test

class CustomerSecureStoreEnvelopeTest {
    private val key = SecretKeySpec(ByteArray(32) { it.toByte() }, "AES")
    private val nonce = ByteArray(12) { (it + 1).toByte() }
    private val storageKey = "session:customer-1"
    private val plaintext = "opaque-session-payload".toByteArray(StandardCharsets.UTF_8)

    @Test
    fun roundTripsWithStorageKeyAuthentication() {
        val encrypted = CustomerSecureStoreEnvelope.seal(
            storageKey, plaintext, key, nonce
        )
        assertArrayEquals(plaintext, CustomerSecureStoreEnvelope.open(
            storageKey, encrypted.iv, encrypted.ciphertext, key
        ))
        assertNotEquals(plaintext.toList(), encrypted.ciphertext.toList())
    }

    @Test(expected = AEADBadTagException::class)
    fun rejectsDifferentStorageKey() {
        val encrypted = CustomerSecureStoreEnvelope.seal(
            storageKey, plaintext, key, nonce
        )
        CustomerSecureStoreEnvelope.open(
            "session:another-customer", encrypted.iv, encrypted.ciphertext, key
        )
    }

    @Test(expected = AEADBadTagException::class)
    fun rejectsTamperedCiphertext() {
        val encrypted = CustomerSecureStoreEnvelope.seal(
            storageKey, plaintext, key, nonce
        )
        encrypted.ciphertext[0] = (encrypted.ciphertext[0].toInt() xor 1).toByte()
        CustomerSecureStoreEnvelope.open(
            storageKey, encrypted.iv, encrypted.ciphertext, key
        )
    }
}
