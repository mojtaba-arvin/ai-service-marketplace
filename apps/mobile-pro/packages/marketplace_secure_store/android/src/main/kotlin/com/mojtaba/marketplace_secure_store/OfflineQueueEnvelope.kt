package com.mojtaba.marketplace_secure_store

import java.nio.charset.StandardCharsets
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal object OfflineQueueEnvelope {
    private val magic = byteArrayOf(0x50, 0x4f, 0x51, 0x01)
    private val aad = "ai-service-marketplace/pro-offline-queue/v1".toByteArray(StandardCharsets.UTF_8)
    private const val nonceBytes = 12
    private const val tagBytes = 16
    const val maxQueueBytes = 256 * 1024

    fun seal(plaintext: ByteArray, key: SecretKey, nonce: ByteArray): ByteArray {
        require(plaintext.isNotEmpty() && plaintext.size <= maxQueueBytes) {
            "The offline queue payload is empty or too large."
        }
        require(nonce.size == nonceBytes) { "A 12-byte GCM nonce is required." }
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key, GCMParameterSpec(128, nonce))
        cipher.updateAAD(aad)
        return magic + nonce + cipher.doFinal(plaintext)
    }

    fun open(envelope: ByteArray, key: SecretKey): ByteArray {
        val minimum = magic.size + nonceBytes + tagBytes
        val maximum = minimum + maxQueueBytes
        require(envelope.size in minimum..maximum) { "The offline queue envelope size is invalid." }
        require(envelope.copyOfRange(0, magic.size).contentEquals(magic)) {
            "The offline queue envelope version is unsupported."
        }
        val nonceStart = magic.size
        val ciphertextStart = nonceStart + nonceBytes
        val nonce = envelope.copyOfRange(nonceStart, ciphertextStart)
        val ciphertext = envelope.copyOfRange(ciphertextStart, envelope.size)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, nonce))
        cipher.updateAAD(aad)
        val plaintext = cipher.doFinal(ciphertext)
        require(plaintext.isNotEmpty() && plaintext.size <= maxQueueBytes) {
            "The offline queue payload is empty or too large."
        }
        return plaintext
    }
}
