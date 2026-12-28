package com.fastcat.platform.fastcat

import android.app.AlertDialog
import android.content.Context
import java.util.Locale
import org.json.JSONObject

object InterfaceLanguage {
    private const val KEY = "interfaceLanguage"
    private val codes = listOf("system", "zh", "en")
    private val token = Regex("""\{([0-9]+)\}""")
    private var catalog = emptyMap<String, String>()
    var choice = "system"
        private set

    fun load(context: Context) {
        if (catalog.isEmpty()) {
            val data = context.assets.open("client.en.json").bufferedReader().use { it.readText() }
            val dictionary = JSONObject(data)
            catalog = dictionary.keys().asSequence().associateWith { dictionary.getString(it) }
        }
        choice = context.getSharedPreferences("interface", Context.MODE_PRIVATE)
            .getString(KEY, null)?.takeIf { it in codes } ?: "system"
    }

    fun translate(key: String, args: Array<out Any?>, mode: String = choice): String {
        val english = mode == "en" || (mode == "system" && Locale.getDefault().language == "en")
        val format = if (english) catalog[key] ?: key else key
        if (args.isEmpty()) return format
        return token.replace(format) { args[it.groupValues[1].toInt()].toString() }
    }

    fun select(owner: MainActivity, code: String) {
        require(code in codes)
        choice = code
        owner.getSharedPreferences("interface", Context.MODE_PRIVATE).edit().putString(KEY, code).apply()
    }

    fun choose(owner: MainActivity, refresh: () -> Unit) {
        AlertDialog.Builder(owner)
            .setTitle(tr("语言"))
            .setSingleChoiceItems(arrayOf(tr("跟随系统"), "简体中文", "English"), codes.indexOf(choice)) { dialog, index ->
                dialog.dismiss()
                if (codes[index] != choice) {
                    choice = codes[index]
                    owner.getSharedPreferences("interface", Context.MODE_PRIVATE)
                        .edit().putString(KEY, choice).apply()
                    refresh()
                }
            }
            .setNegativeButton(tr("取消"), null)
            .show()
    }
}

fun tr(key: String, vararg args: Any?) = InterfaceLanguage.translate(key, args)
