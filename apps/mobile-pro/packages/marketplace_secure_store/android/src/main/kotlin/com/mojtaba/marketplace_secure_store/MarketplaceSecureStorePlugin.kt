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
        val key = call.argument<String>("key")?.trim()
        if (key.isNullOrEmpty() || key.length > 128) {
            result.error("invalid_key", "A storage key of 1 to 128 characters is required.", null)
            return
        }
        try {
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
        } catch (_: Exception) {
            // Do not expose plaintext, ciphertext, key material, or provider details.
            result.error("secure_store_error", "The encrypted storage operation failed.", null)
        }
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
    }
}
