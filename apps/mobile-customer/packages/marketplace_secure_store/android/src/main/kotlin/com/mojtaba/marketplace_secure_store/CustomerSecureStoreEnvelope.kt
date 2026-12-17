package com.mojtaba.marketplace_secure_store

import java.nio.charset.StandardCharsets
import javax.crypto.Cipher
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal data class CustomerEncryptedValue(
    val iv: ByteArray,
    val ciphertext: ByteArray
)

internal object CustomerSecureStoreEnvelope {
    private const val nonceBytes = 12

    fun seal(
        storageKey: String,
        plaintext: ByteArray,
        key: SecretKey,
        nonce: ByteArray? = null
    ): CustomerEncryptedValue {
        require(storageKey.isNotBlank()) { "A storage key is required." }
        require(nonce == null || nonce.size == nonceBytes) { "A 12-byte GCM nonce is required." }
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        if (nonce == null) {
            cipher.init(Cipher.ENCRYPT_MODE, key)
        } else {
            cipher.init(Cipher.ENCRYPT_MODE, key, GCMParameterSpec(128, nonce))
        }
        cipher.updateAAD(storageKey.toByteArray(StandardCharsets.UTF_8))
        return CustomerEncryptedValue(cipher.iv, cipher.doFinal(plaintext))
    }

    fun open(
        storageKey: String,
        iv: ByteArray,
        ciphertext: ByteArray,
        key: SecretKey
    ): ByteArray {
        require(storageKey.isNotBlank()) { "A storage key is required." }
        require(iv.size == nonceBytes) { "A 12-byte GCM nonce is required." }
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, iv))
        cipher.updateAAD(storageKey.toByteArray(StandardCharsets.UTF_8))
        return cipher.doFinal(ciphertext)
    }
}
