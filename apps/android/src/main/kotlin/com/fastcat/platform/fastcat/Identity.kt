package com.fastcat.platform.fastcat

import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import java.security.KeyPairGenerator
import java.security.KeyStore
import java.security.PrivateKey
import java.security.Signature
import java.security.spec.ECGenParameterSpec
import terminal.DeviceKey

// Public material and DER signatures are the only values exposed by this object.
class Identity : DeviceKey {
    private val alias = "FastCat.Device.v1"
    private val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }

    init {
        if (!store.containsAlias(alias)) {
            val generator =
                KeyPairGenerator.getInstance(KeyProperties.KEY_ALGORITHM_EC, "AndroidKeyStore")
            generator.initialize(
                KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_SIGN)
                    .setAlgorithmParameterSpec(ECGenParameterSpec("secp256r1"))
                    .setDigests(KeyProperties.DIGEST_SHA256)
                    .build()
            )
            generator.generateKeyPair()
        }
    }

    override fun publicDER(): ByteArray? =
        runCatching { store.getCertificate(alias).publicKey.encoded }.getOrNull()

    override fun signMessage(message: ByteArray): ByteArray? =
        runCatching {
                Signature.getInstance("SHA256withECDSA").run {
                    initSign(store.getKey(alias, null) as PrivateKey)
                    update(message)
                    sign()
                }
            }
            .getOrNull()
}
