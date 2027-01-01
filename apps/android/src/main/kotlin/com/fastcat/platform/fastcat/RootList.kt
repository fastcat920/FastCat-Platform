package com.fastcat.platform.fastcat

import android.widget.LinearLayout
import org.json.JSONArray
import org.json.JSONObject

// The SDK returns fresh JSON instances even when prices and rules did not
// change. Compare only a section's inputs, without serializing the overview.
internal fun sameTabValue(a: Any?, b: Any?): Boolean = when {
    a === b -> true
    a is JSONObject && b is JSONObject -> a.length() == b.length() &&
        a.keys().asSequence().all { key -> b.has(key) && sameTabValue(a.opt(key), b.opt(key)) }
    a is JSONArray && b is JSONArray -> a.length() == b.length() &&
        (0 until a.length()).all { sameTabValue(a.opt(it), b.opt(it)) }
    else -> a == b
}

internal class RootList(owner: MainActivity, title: String) {
    val shortcuts = owner.stack(true).apply { clipChildren = false }
    val header = RootHeader(owner, title, false, shortcuts)
    var coupons: Int? = null
    private lateinit var column: LinearLayout
    val scroll = owner.rootScroll(fill = false) { column = this }

    // Within a tab and a loading state, sections are declared in fixed order.
    // Empty sections (e.g. a dismissed store banner) keep their slot.
    private class Section(val body: LinearLayout, var inputs: Array<out Any?>)
    private val sections = mutableListOf<Section>()
    private var cursor = 0
    private var state: OverviewState? = null
    private var language = InterfaceLanguage.choice

    fun begin(phase: OverviewState, title: String) {
        cursor = 0
        if (state == phase && language == InterfaceLanguage.choice) return
        state = phase
        language = InterfaceLanguage.choice
        if (header.heading.text != title) header.heading.text = title
        coupons = null
        sections.clear()
        column.removeAllViews()
    }

    fun section(vararg inputs: Any?, build: LinearLayout.() -> Unit) {
        val item = sections.getOrNull(cursor++)
        if (item == null) {
            val body = column.slot(column.context.stack())
            sections.add(Section(body, inputs))
            body.build()
        } else if (item.inputs.size != inputs.size ||
            inputs.indices.any { !sameTabValue(item.inputs[it], inputs[it]) }) {
            item.inputs = inputs
            item.body.removeAllViews()
            item.body.build()
        }
    }
}
