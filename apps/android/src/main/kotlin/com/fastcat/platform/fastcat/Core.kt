package com.fastcat.platform.fastcat

import android.content.Context
import android.os.Handler
import android.os.Looper
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.AtomicFile
import java.io.File
import java.security.KeyStore
import java.util.UUID
import java.util.concurrent.Executors
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec
import org.json.JSONArray
import org.json.JSONException
import org.json.JSONObject
import org.json.JSONTokener
import terminal.Engine
import terminal.Terminal

fun obj(vararg entries: Pair<String, Any>): JSONObject =
    JSONObject().apply { entries.forEach { put(it.first, it.second) } }

fun JSONObject.part(key: String): JSONObject = optJSONObject(key) ?: JSONObject()

fun JSONObject.list(key: String = "items"): List<JSONObject> =
    optJSONArray(key)?.let { a -> (0 until a.length()).mapNotNull(a::optJSONObject) } ?: emptyList()

fun key() = UUID.randomUUID().toString()

class Failure(val code: String) : Exception(code)

// No device key or private API response leaves the process. Only the encrypted
// session and the separately signed remote envelope survive process death.
private class Vault(ctx: Context) {
    private val directory = ctx.noBackupFilesDir
    private val key: SecretKey by lazy {
        val alias = "FastCat.Session.v1"
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        store.getKey(alias, null) as? SecretKey
            ?: KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
                .apply {
                    init(
                        KeyGenParameterSpec.Builder(
                                alias,
                                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
                            )
                            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                            .setKeySize(256)
                            .build()
                    )
                }
                .generateKey()
    }

    private fun file(name: String) = AtomicFile(File(directory, name))

    fun read(name: String): String {
        val f = file(name)
        val data =
            try {
                f.readFully()
            } catch (_: java.io.FileNotFoundException) {
                return ""
            }
        require(data.size in 28..524288)
        return Cipher.getInstance("AES/GCM/NoPadding").run {
            init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, data, 0, 12))
            updateAAD(name.toByteArray())
            doFinal(data, 12, data.size - 12).toString(Charsets.UTF_8)
        }
    }

    fun save(name: String, value: String) {
        val f = file(name)
        if (value.isEmpty()) {
            f.delete()
            return
        }
        val bytes =
            Cipher.getInstance("AES/GCM/NoPadding").run {
                init(Cipher.ENCRYPT_MODE, key)
                updateAAD(name.toByteArray())
                require(iv.size == 12)
                iv + doFinal(value.toByteArray())
            }
        val out = f.startWrite()
        try {
            out.write(bytes)
            f.finishWrite(out)
        } catch (e: Exception) {
            f.failWrite(out)
            throw e
        }
    }
}

object Core {
    @Volatile var tunnelFailure: String? = null
    val worker = Executors.newSingleThreadExecutor()
    val main = Handler(Looper.getMainLooper())
    @Volatile
    var engine: Engine? = null
        private set

    @Volatile
    var lab = false
        private set

    @Volatile var pending: ((String) -> Unit)? = null
    const val unavailable = """{"error":"unavailable"}"""
    private lateinit var vault: Vault
    private var cache = ""
    private var storedRevision = 0L
    private var profiles = ""
    private var session = ""
    var offered = 0L
    var offeredAt = 0L

    fun start(ctx: Context): JSONObject {
        if (engine == null) {
            val input =
                JSONObject(ctx.assets.open("client.json").bufferedReader().use { it.readText() })
            input.put("rule_dir", java.io.File(ctx.noBackupFilesDir, "rules").absolutePath)
            input.put("update_dir", java.io.File(ctx.cacheDir, "updates").absolutePath)
            lab = input.has("test_target")
            if (
                !input.has("oss") ||
                    !BuildConfig.DEBUG && (lab || input.has("root") || input.has("base"))
            )
                throw Failure("configuration")
            vault = Vault(ctx)
            profiles = vault.read("tool-profiles")
            input.put("preferences", profiles)
            session = vault.read("session")
            cache = vault.read("remote")
            input.put(
                "target",
                obj(
                    "platform" to "android",
                    "version" to BuildConfig.VERSION_NAME,
                    "build" to BuildConfig.VERSION_CODE,
                ),
            )
            input.put("name", "Android").put("remote_cache", cache)
            engine =
                try {
                    Terminal.new_(input.toString(), Identity(), session)
                } catch (_: Exception) {
                    throw Failure("configuration")
                }
        }
        return call("status")
    }

    fun read(message: String): JSONObject = checked(JSONTokener(message).nextValue())

    private fun checked(value: Any?): JSONObject {
        if (value is JSONObject && value.has("error")) throw Failure(value.optString("error"))
        return when (value) {
            is JSONObject -> value
            is JSONArray -> obj("items" to value)
            else -> obj()
        }
    }

    fun call(op: String, args: JSONObject = obj()): JSONObject =
        dispatch(op, args.toString()) { message, health ->
            if (health != null) checked(health) else read(message)
        }

    fun invoke(op: String, body: String): String = dispatch(op, body) { message, _ -> message }

    private fun <T> dispatch(op: String, body: String, result: (String, JSONObject?) -> T): T {
        val core = engine ?: throw Failure("configuration")
        // Capture before calling the engine. A check started before the watchdog
        // was queued cannot cover it. Any intervening operation invalidates the
        // result, except for the foreground poll's read-only unread count.
        val owner = Tunnel.current
        val ticket = owner?.pendingHeartbeat
        if (op != "supportStatus") ticket?.covered = false
        val message = core.invoke(op, body)
        val prefs = core.savedTools()
        if (prefs.isNotEmpty() && profiles != prefs) {
            vault.save("tool-profiles", prefs)
            profiles = prefs
        }
        val saved = core.savedSession()
        val health =
            if (op == "health") {
                try {
                    JSONObject(message)
                } catch (_: JSONException) {
                    obj("error" to "unavailable")
                }
            } else null
        val failed = health?.has("error") == true
        if (failed) tunnelFailure = health?.optString("error")
        if (saved.isEmpty() || op == "disconnect" || failed) owner?.shutdown()
        val sessionChanged = session != saved
        if (sessionChanged) {
            ticket?.covered = false
            vault.save("session", saved)
            session = saved
        }
        val revision = core.remoteRevision()
        if (revision > 0L && revision != storedRevision) {
            val raw = core.savedRemote()
            if (raw.isNotEmpty() && raw != cache) {
                vault.save("remote", raw)
                cache = raw
            }
            storedRevision = revision
        }
        val value = result(message, health)
        if (ticket != null && health?.optBoolean("connected") == true && !failed &&
            !sessionChanged && saved.isNotEmpty() && owner === Tunnel.current) {
            ticket.covered = true
        }
        return value
    }
}
