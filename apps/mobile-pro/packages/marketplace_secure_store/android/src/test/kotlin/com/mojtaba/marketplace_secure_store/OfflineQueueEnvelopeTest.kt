package com.mojtaba.marketplace_secure_store

import android.util.Base64
import java.nio.charset.StandardCharsets
import javax.crypto.spec.SecretKeySpec
import org.junit.Assert.assertArrayEquals
import org.junit.Assert.assertEquals
import org.junit.Test

class OfflineQueueEnvelopeTest {
    private val key = SecretKeySpec(
        Base64.decode("AAECAwQFBgcICQoLDA0ODxAREhMUFRYXGBkaGxwdHh8=", Base64.DEFAULT),
        "AES"
    )
    private val nonce = Base64.decode("AAECAwQFBgcICQoL", Base64.DEFAULT)
    private val plaintext = """[{"idempotency_key":"AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA","order_id":"order-1","assignment_id":"assignment-1","offer_id":"offer-1","kind":"note","created_at":"2026-12-16T08:00:00Z","sequence":1,"note":"Work started."}]"""

    @Test
    fun matchesProtocolV1GoldenVector() {
        val envelope = OfflineQueueEnvelope.seal(
            plaintext.toByteArray(StandardCharsets.UTF_8),
            key,
            nonce
        )
        val encoded = Base64.encodeToString(envelope, Base64.NO_WRAP)
        assertEquals(
            "UE9RAQABAgMEBQYHCAkKCxx59HKhgK9r4jXy5dKQJwbmr6UO0joePXkmpMRcKEHzQFHvve6AU9k15T6sycZpea8YIcwbl+KbftZrWFmitK/SEOQVobVDE0M9zkzVrWGaXO+7T0dBf0qcju2lH57U6KWMBo/AY/I4/29N2y8bTBrUE0+awekH9SuZMr/djwosgXBvoNKyuX45w2SDVrMiphTOwVtaZfZooH2LBZ+znYv3yP9hy8XuTJdR69fusquKq5r6GrGbQ4ZV75rlXefElmI575RuuPTzBnrxiNU1vKbbXK8ZT2uaggXw6LMkLKHYPn7wivkzybFcXBXiqqbzdw3S",
            encoded
        )
        assertArrayEquals(
            plaintext.toByteArray(StandardCharsets.UTF_8),
            OfflineQueueEnvelope.open(envelope, key)
        )
    }

    @Test(expected = Exception::class)
    fun rejectsTamperedEnvelope() {
        val envelope = OfflineQueueEnvelope.seal(
            plaintext.toByteArray(StandardCharsets.UTF_8),
            key,
            nonce
        )
        envelope[envelope.lastIndex] = (envelope.last().toInt() xor 1).toByte()
        OfflineQueueEnvelope.open(envelope, key)
    }
}
