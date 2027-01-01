package com.fastcat.platform.fastcat

import androidx.annotation.RequiresApi
import android.app.ActivityManager
import android.content.Context
import android.graphics.drawable.GradientDrawable
import android.os.Build
import android.os.PowerManager
import android.view.View
import android.view.Window
import android.view.WindowManager
import java.util.function.Consumer

internal fun sheetBlur(api: Int, supported: Boolean, lowRam: Boolean, saver: Boolean): Int =
    if (supported && glassGrade(api, true, lowRam, saver) != GlassGrade.Tint) 50 else 0

// Sheets are separate windows. Let the compositor sample the content behind
// the rounded background. Never take screenshots or blur the whole activity.
internal fun Window.sheetSurface(owner: Context) {
    val shape = owner.box(owner.card, 24, owner.line)
    setBackgroundDrawable(shape)
    if (Build.VERSION.SDK_INT >= 31) observeBlur(owner, shape)
}

@RequiresApi(31)
private fun Window.observeBlur(owner: Context, shape: GradientDrawable) {
    val manager = owner.getSystemService(WindowManager::class.java)
    val power = owner.getSystemService(PowerManager::class.java)
    val lowRam = owner.getSystemService(ActivityManager::class.java).isLowRamDevice
    val observer = Consumer<Boolean> { supported ->
        val radius = sheetBlur(Build.VERSION.SDK_INT, supported, lowRam, power.isPowerSaveMode)
        setBackgroundBlurRadius(radius)
        shape.alpha = if (radius > 0) 216 else 255
    }
    decorView.addOnAttachStateChangeListener(object : View.OnAttachStateChangeListener {
        override fun onViewAttachedToWindow(v: View) {
            manager.addCrossWindowBlurEnabledListener(observer)
        }
        override fun onViewDetachedFromWindow(v: View) {
            manager.removeCrossWindowBlurEnabledListener(observer)
        }
    })
}
