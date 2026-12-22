package com.mojtaba.marketplace_secure_store

import android.content.Context
import android.os.Build
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import io.flutter.embedding.engine.plugins.FlutterPlugin
import io.flutter.plugin.common.MethodCall
import io.flutter.plugin.common.MethodChannel
import java.nio.charset.StandardCharsets
import java.security.KeyStore
import java.security.SecureRandom
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

class MarketplaceSecureStorePlugin : FlutterPlugin, MethodChannel.MethodCallHandler {
    private lateinit var channel: MethodChannel
    private lateinit var preferences: android.content.SharedPreferences

    override fun onAttachedToEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        preferences = binding.applicationContext.getSharedPreferences(
            "marketplace_professional_encrypted_store",
            Context.MODE_PRIVATE
        )
        channel = MethodChannel(
            binding.binaryMessenger,
            "ai_service_marketplace/professional_secure_store"
        )
        channel.setMethodCallHandler(this)
    }

    override fun onMethodCall(call: MethodCall, result: MethodChannel.Result) {
        try {
            when (call.method) {
                "sealQueue" -> {
                    val plaintext = call.argument<String>("plaintext")
                    if (plaintext == null) {
                        result.error("invalid_value", "A queue payload is required.", null)
                        return
                    }
                    result.success(sealQueue(plaintext))
                }
                "openQueue" -> {
                    val envelope = call.argument<String>("envelope")
                    if (envelope == null) {
                        result.error("invalid_value", "A queue envelope is required.", null)
                        return
                    }
                    result.success(openQueue(envelope))
                }
                "readQueueEnvelope" -> result.success(preferences.getString(QUEUE_ENVELOPE_STORAGE_KEY, null))
                "writeQueueEnvelope" -> {
                    val envelope = call.argument<String>("envelope")
                    if (envelope.isNullOrEmpty()) {
                        result.error("invalid_value", "A queue envelope is required.", null)
                        return
                    }
                    openQueue(envelope)
                    if (!preferences.edit().putString(QUEUE_ENVELOPE_STORAGE_KEY, envelope).commit()) {
                        throw IllegalStateException("Encrypted queue envelope could not be stored.")
                    }
                    result.success(null)
                }
                "deleteQueueEnvelope" -> {
                    if (!preferences.edit().remove(QUEUE_ENVELOPE_STORAGE_KEY).commit()) {
                        throw IllegalStateException("Encrypted queue envelope could not be deleted.")
                    }
                    result.success(null)
                }
                else -> {
                    val key = call.argument<String>("key")?.trim()
                    if (key.isNullOrEmpty() || key.length > 128) {
                        result.error("invalid_key", "A storage key of 1 to 128 characters is required.", null)
                        return
                    }
                    when (call.method) {
                        "readEncrypted" -> result.success(readEncrypted(key))
                        "writeEncrypted" -> {
                            val value = call.argument<String>("value")
                            if (value == null) {
                                result.error("invalid_value", "A string value is required.", null)
                                return
                            }
                            writeEncrypted(key, value)
                            result.success(null)
                        }
                        "deleteEncrypted" -> {
                            if (!preferences.edit().remove(key).commit()) {
                                throw IllegalStateException("Encrypted value could not be deleted.")
                            }
                            result.success(null)
                        }
                        else -> result.notImplemented()
                    }
                }
            }
        } catch (_: Exception) {
            // Do not expose plaintext, ciphertext, key material, or provider details.
            result.error("secure_store_error", "The encrypted storage operation failed.", null)
        }
    }

    private fun sealQueue(plaintext: String): String {
        val bytes = plaintext.toByteArray(StandardCharsets.UTF_8)
        val nonce = ByteArray(12)
        SecureRandom().nextBytes(nonce)
        val envelope = OfflineQueueEnvelope.seal(bytes, queueEncryptionKey(), nonce)
        return Base64.encodeToString(envelope, Base64.NO_WRAP)
    }

    private fun openQueue(encodedEnvelope: String): String {
        val envelope = Base64.decode(encodedEnvelope, Base64.NO_WRAP)
        val plaintext = OfflineQueueEnvelope.open(envelope, queueEncryptionKey())
        return String(plaintext, StandardCharsets.UTF_8)
    }

    private fun queueEncryptionKey(): SecretKey {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
            throw IllegalStateException("Android Keystore AES-GCM requires API 23 or newer.")
        }
        val keyStore = KeyStore.getInstance("AndroidKeyStore")
        keyStore.load(null)
        val existing = keyStore.getKey(QUEUE_KEY_ALIAS, null)
        if (existing is SecretKey) return existing

        val generator = KeyGenerator.getInstance(
            KeyProperties.KEY_ALGORITHM_AES,
            "AndroidKeyStore"
        )
        generator.init(
            KeyGenParameterSpec.Builder(
                QUEUE_KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
            )
                .setKeySize(256)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setRandomizedEncryptionRequired(false)
                .setUserAuthenticationRequired(false)
                .build()
        )
        return generator.generateKey()
    }

    private fun readEncrypted(storageKey: String): String? {
        val stored = preferences.getString(storageKey, null) ?: return null
        val parts = stored.split(":", limit = 2)
        if (parts.size != 2) throw IllegalStateException("Invalid encrypted value.")
        val iv = Base64.decode(parts[0], Base64.NO_WRAP)
        val ciphertext = Base64.decode(parts[1], Base64.NO_WRAP)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, encryptionKey(), GCMParameterSpec(128, iv))
        cipher.updateAAD(storageKey.toByteArray(StandardCharsets.UTF_8))
        return String(cipher.doFinal(ciphertext), StandardCharsets.UTF_8)
    }

    private fun writeEncrypted(storageKey: String, value: String) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, encryptionKey())
        cipher.updateAAD(storageKey.toByteArray(StandardCharsets.UTF_8))
        val iv = cipher.iv
        val ciphertext = cipher.doFinal(value.toByteArray(StandardCharsets.UTF_8))
        val encoded = Base64.encodeToString(iv, Base64.NO_WRAP) + ":" +
            Base64.encodeToString(ciphertext, Base64.NO_WRAP)
        if (!preferences.edit().putString(storageKey, encoded).commit()) {
            throw IllegalStateException("Encrypted value could not be persisted.")
        }
    }

    private fun encryptionKey(): SecretKey {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.M) {
            throw IllegalStateException("Android Keystore AES-GCM requires API 23 or newer.")
        }
        val keyStore = KeyStore.getInstance("AndroidKeyStore")
        keyStore.load(null)
        val existing = keyStore.getKey(KEY_ALIAS, null)
        if (existing is SecretKey) return existing

        val generator = KeyGenerator.getInstance(
            KeyProperties.KEY_ALGORITHM_AES,
            "AndroidKeyStore"
        )
        generator.init(
            KeyGenParameterSpec.Builder(
                KEY_ALIAS,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setRandomizedEncryptionRequired(true)
                .setUserAuthenticationRequired(false)
                .build()
        )
        return generator.generateKey()
    }

    override fun onDetachedFromEngine(binding: FlutterPlugin.FlutterPluginBinding) {
        channel.setMethodCallHandler(null)
    }

    private companion object {
        const val KEY_ALIAS = "marketplace.professional.secure-store.v1"
        const val QUEUE_KEY_ALIAS = "marketplace.professional.offline-queue.v1"
        const val QUEUE_ENVELOPE_STORAGE_KEY = "professional-offline-queue-envelope-v1"
    }
}
