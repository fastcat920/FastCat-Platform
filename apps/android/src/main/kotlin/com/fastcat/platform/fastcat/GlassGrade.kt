package com.fastcat.platform.fastcat

internal enum class GlassGrade { Tint, Frost, Refraction }

// No offscreen surface on the software path, low-memory devices or in battery saver.
internal fun glassGrade(api: Int, hardware: Boolean, lowRam: Boolean, powerSave: Boolean) = when {
    !hardware || api < 31 || lowRam || powerSave -> GlassGrade.Tint
    api < 33 -> GlassGrade.Frost
    else -> GlassGrade.Refraction
}


// High-density root controls keep at least one sample per dp. Use the same
// grid during motion and at rest to avoid a visible quality switch on UP.
internal fun rootLensScale(density: Float) = if (density >= 3f) 3 else 2

internal fun samplePixels(size: Int, scale: Int) = (size + scale - 1) / scale

// Sample the live list whenever even its shadow can reach a control.
// During a slide the other page may still occupy any part of the band.
internal fun overlapsPanel(first: Int, last: Int, top: Int, bottom: Int, guard: Int): Boolean =
    first < bottom + guard && last > top - guard
