package com.fastcat.platform.fastcat

import androidx.annotation.RequiresApi
import android.app.ActivityManager
import android.content.BroadcastReceiver
import android.content.Context
import android.content.Intent
import android.content.IntentFilter
import android.graphics.*
import android.os.Build
import android.os.PowerManager
import android.view.View
import android.widget.FrameLayout
import kotlin.math.min

// The first child is the only sampling source. It is recorded once for display
// and shared by every lens. Buttons, fades, glyphs and badges never feed back.
internal abstract class GlassFrame(context: Context, private val backdrop: Int = context.surface) : FrameLayout(context) {
    private val lowRam = context.getSystemService(ActivityManager::class.java).isLowRamDevice
    private val power = context.getSystemService(PowerManager::class.java)
    private var grade = GlassGrade.Tint
    private var scene: RecordedScene? = null
    private var plain: RecordedScene? = null
    private val panels = ArrayList<GlassPanel>()
    private var frost: TitleBlur? = null
    private val dstIn = PorterDuffXfermode(PorterDuff.Mode.DST_IN)

    private val powerChange = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) = checkGrade()
    }

    protected fun panelGlass(tint: Int = context.card, scale: Int = 2) =
        GlassPanel(context, tint, scale).also { panels.add(it) }

    protected open fun needsPanelSample(area: Rect) = true

    // Keep the same rim, refraction and opacity over empty margins, without
    // replaying the scrolling list for a lens that can only see the backdrop.
    internal fun panelSource(source: RecordedScene?, area: Rect): RecordedScene? {
        if (source == null || Build.VERSION.SDK_INT < 31 || outgoingContent != null || needsPanelSample(area))
            return source
        val blank = plain ?: RecordedScene().also { plain = it }
        if (!blank.node.hasDisplayList() || blank.node.width != width || blank.node.height != height) {
            val canvas = blank.begin(width, height)
            try { canvas.drawColor(backdrop) } finally { blank.finish() }
        }
        return blank
    }

    override fun onAttachedToWindow() {
        super.onAttachedToWindow()
        val filter = IntentFilter(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED)
        if (Build.VERSION.SDK_INT >= 33) context.registerReceiver(powerChange, filter, Context.RECEIVER_NOT_EXPORTED)
        else context.registerReceiver(powerChange, filter)
        checkGrade()
    }

    override fun onWindowFocusChanged(hasWindowFocus: Boolean) {
        super.onWindowFocusChanged(hasWindowFocus)
        if (hasWindowFocus) checkGrade()
    }

    private fun checkGrade() {
        val next = glassGrade(Build.VERSION.SDK_INT, isHardwareAccelerated, lowRam, power.isPowerSaveMode)
        if (grade == next) return
        releaseScene()
        grade = next
        invalidate()
    }

    private fun releaseScene() {
        if (Build.VERSION.SDK_INT >= 31) scene?.release()
        scene = null
        if (Build.VERSION.SDK_INT >= 31) plain?.release()
        plain = null
        if (Build.VERSION.SDK_INT >= 31) frost?.release()
        frost = null
        panels.forEach { it.release() }
    }

    override fun onDetachedFromWindow() {
        context.unregisterReceiver(powerChange)
        releaseScene()
        super.onDetachedFromWindow()
    }

    override fun onDescendantInvalidated(child: View, target: View) {
        super.onDescendantInvalidated(child, target)
        // Framework fast-path invalidation of a scrolling child normally
        // reuses the parent display list. The lenses also need the new frame.
        if (grade != GlassGrade.Tint && child === getChildAt(0)) invalidate()
    }

    // Draw both pages into the SAME background during a tab transition,
    // before the fixed controls. Neither page becomes a touchable overlay.
    protected var outgoingContent: View? = null

    private fun drawPages(canvas: Canvas, child: View, time: Long): Boolean {
        val more = super.drawChild(canvas, child, time)
        val old = outgoingContent ?: return more
        return super.drawChild(canvas, old, time) || more
    }

    override fun drawChild(canvas: Canvas, child: View, drawingTime: Long): Boolean {
        if (child === outgoingContent) return false
        if (child !== getChildAt(0)) return super.drawChild(canvas, child, drawingTime)
        val active = if (Build.VERSION.SDK_INT >= 31 && canvas.isHardwareAccelerated && grade != GlassGrade.Tint)
            scene ?: RecordedScene().also { scene = it } else null
        val more = if (Build.VERSION.SDK_INT >= 31 && active != null) {
            val recording = active.begin(width, height)
            val animated = try {
                recording.drawColor(backdrop)
                drawPages(recording, child, drawingTime)
            } finally {
                active.finish()
            }
            active.show(canvas)
            animated
        } else drawPages(canvas, child, drawingTime)
        drawProtection(canvas, active)
        for (panel in panels) panel.draw(canvas, this, active, grade)
        return more
    }

    protected open fun drawProtection(canvas: Canvas, source: RecordedScene?) {}

    // Blur is masked first. The longer tint ramp is then composited over it,
    // with one opacity for the whole transition. No layer on the fallback path.
    protected fun drawFadedFrost(
        canvas: Canvas, source: RecordedScene?, area: Rect, alpha: Int,
        mask: Paint, overlay: Paint, fallback: Paint,
    ) {
        if (area.isEmpty || alpha == 0) return
        if (source == null || Build.VERSION.SDK_INT < 31) {
            fallback.alpha = alpha
            canvas.drawRect(area, fallback)
            return
        }
        val band = frost ?: TitleBlur(context).also { frost = it }
        val layer = canvas.saveLayerAlpha(area.left.toFloat(), area.top.toFloat(),
            area.right.toFloat(), area.bottom.toFloat(), alpha)
        canvas.clipRect(area)
        val content = canvas.save()
        band.draw(canvas, source, area, getChildAt(0).scrollY)
        canvas.restoreToCount(content)
        mask.xfermode = dstIn
        canvas.drawRect(area, mask)
        mask.xfermode = null
        canvas.drawRect(area, overlay)
        canvas.restoreToCount(layer)
    }
}

// A panel is positioned by its control, even if it is inside a nested row.
// Keep drawing here, behind the actual native View and its accessibility node.
internal class GlassPanel(
    private val context: Context,
    private val base: Int = context.card,
    private val scale: Int = 2,
) {
    private val density = context.resources.displayMetrics.density
    private val dark = context.dark
    private val fill = Paint(Paint.ANTI_ALIAS_FLAG)
    private val rim = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        style = Paint.Style.STROKE
        strokeWidth = 0.4f * density
    }
    private val shadow = Paint(Paint.ANTI_ALIAS_FLAG).apply {
        color = base
        setShadowLayer(2.667f * density, 0f, 0.85f * density, if (dark) 0x04ffffff else 0x20000000)
    }
    private val path = Path()
    private val bounds = RectF()
    private val position = Rect()
    private var target: View? = null
    private var inset = 0
    private var lens: Lens? = null
    private var radius = 0f
    private var cap = Float.MAX_VALUE

    fun follow(view: View, insetPx: Int = 0, cornerPx: Int = Int.MAX_VALUE) {
        target = view
        inset = insetPx
        cap = cornerPx.toFloat()
        bounds.setEmpty()
    }

    fun release() {
        if (Build.VERSION.SDK_INT >= 31) lens?.release()
        lens = null
    }

    fun draw(canvas: Canvas, parent: GlassFrame, scene: RecordedScene?, grade: GlassGrade) {
        val view = target ?: return
        if (!view.isShown || view.width <= 2 * inset || view.height <= 2 * inset) return
        position.set(0, 0, view.width, view.height)
        parent.offsetDescendantRectToMyCoords(view, position)
        position.inset(inset, inset)
        paintPanel(canvas, parent.panelSource(scene, position), grade)
    }

    // Secondary pages lay out their controls outside the scroller. Their
    // solid backdrop needs the same outline but no extra recording pass.
    fun drawControl(canvas: Canvas, width: Int, height: Int, margin: Int) {
        position.set(margin, margin, width - margin, height - margin)
        if (!position.isEmpty) paintPanel(canvas, null, GlassGrade.Tint)
    }

    private fun paintPanel(canvas: Canvas, scene: RecordedScene?, grade: GlassGrade) {
        if (bounds.left != position.left.toFloat() || bounds.top != position.top.toFloat() ||
            bounds.right != position.right.toFloat() || bounds.bottom != position.bottom.toFloat()) {
            bounds.set(position)
            radius = min(cap, min(bounds.width(), bounds.height()) / 2f)
            path.rewind()
            path.addRoundRect(bounds, radius, radius, Path.Direction.CW)
            rim.shader = LinearGradient(0f, bounds.top, 0f, bounds.bottom,
                if (dark) 0x06ffffff else 0x11000000, if (dark) 0x11ffffff else 0x20000000, Shader.TileMode.CLAMP)
        }
        val outside = canvas.save()
        canvas.clipOutPath(path)
        canvas.drawRoundRect(bounds, radius, radius, shadow)
        canvas.restoreToCount(outside)
        val alpha = if (Build.VERSION.SDK_INT >= 31 && scene != null) {
            val sample = lens ?: Lens(context, grade, scale).also { lens = it }
            val save = canvas.save()
            canvas.clipPath(path)
            sample.draw(canvas, scene, position, radius)
            canvas.restoreToCount(save)
            if (sample.liquid) 217 else 194
        } else 244
        fill.color = base
        fill.alpha = alpha
        canvas.drawRoundRect(bounds, radius, radius, fill)
        canvas.drawRoundRect(bounds, radius, radius, rim)
    }
}

@RequiresApi(31)
internal class RecordedScene {
    val node = RenderNode("FastCat content")
    fun begin(width: Int, height: Int): Canvas {
        node.setPosition(0, 0, width, height)
        return node.beginRecording()
    }
    fun finish() = node.endRecording()
    fun show(canvas: Canvas) = canvas.drawRenderNode(node)
    fun release() = node.discardDisplayList()
}

// Record a reference to the live content node, never a screenshot. The
// crop's display list is constant across scroll frames until its bounds,
// sampling offset or source change. The scene itself is updated each frame.
@RequiresApi(31)
private class SceneCrop(name: String, private val scale: Float, private val backdrop: Int? = null) {
    val node = RenderNode(name)
    private var source: RecordedScene? = null
    private var x = 0
    private var y = 0

    fun draw(canvas: Canvas, scene: RecordedScene, left: Int, top: Int, width: Int, height: Int) {
        if (source !== scene || x != left || y != top ||
            node.width != width || node.height != height || !node.hasDisplayList()) {
            node.setPosition(0, 0, width, height)
            val recording = node.beginRecording()
            try {
                if (backdrop != null) recording.drawColor(backdrop)
                recording.scale(1f / scale, 1f / scale)
                recording.translate(-left.toFloat(), -top.toFloat())
                recording.drawRenderNode(scene.node)
            } finally {
                node.endRecording()
            }
            x = left
            y = top
            source = scene
        }
        canvas.translate(left.toFloat(), top.toFloat())
        canvas.scale(scale, scale)
        canvas.drawRenderNode(node)
    }

    fun release() {
        node.discardDisplayList()
        source = null
    }
}

// The wide header uses a smaller sample than the refracting buttons. Allow
// for the kernel below the gradient instead of clamping to its last scanline.
@RequiresApi(31)
private class TitleBlur(context: Context) {
    private val radius = titleSampleRadius(context.resources.displayMetrics.density)
    private val padding = kotlin.math.ceil(3 * (.57735f * radius + .5f)).toInt() + 1
    private val crop = SceneCrop("FastCat title", TITLE_SAMPLE.toFloat(), context.surface).apply {
        node.setRenderEffect(RenderEffect.createBlurEffect(radius, radius, Shader.TileMode.CLAMP))
    }

    fun draw(canvas: Canvas, scene: RecordedScene, area: Rect, scrollY: Int) {
        val top = area.top + titleSampleOffset(scrollY) - TITLE_SAMPLE
        val width = (area.width() + TITLE_SAMPLE - 1) / TITLE_SAMPLE
        val height = (area.height() + TITLE_SAMPLE - 1) / TITLE_SAMPLE + padding + 2
        crop.draw(canvas, scene, area.left, top, width, height)
    }

    fun release() = crop.release()
}

@RequiresApi(31)
private class Lens(context: Context, grade: GlassGrade, private val scale: Int) {
    private val crop = SceneCrop("FastCat lens", scale.toFloat())
    private val density = context.resources.displayMetrics.density
    private var shader = if (Build.VERSION.SDK_INT >= 33 && grade == GlassGrade.Refraction)
        try { Refraction(context) } catch (_: IllegalArgumentException) { null } else null
    val liquid get() = shader != null
    private var lastRadius = -1f
    private var lastWidth = 0
    private var lastHeight = 0

    fun draw(canvas: Canvas, scene: RecordedScene, at: Rect, radius: Float) {
        val width = samplePixels(at.width(), scale)
        val height = samplePixels(at.height(), scale)
        if (width != lastWidth || height != lastHeight || radius != lastRadius) {
            lastWidth = width
            lastHeight = height
            lastRadius = radius
            // Express the original 4/10 dp blur and 8 dp edge in sample pixels.
            val sampleDensity = density / scale
            val blur = sampleDensity * (if (liquid) 4f else 10f)
            val frost = RenderEffect.createBlurEffect(blur, blur, Shader.TileMode.CLAMP)
            val effect = if (Build.VERSION.SDK_INT >= 33) try {
                shader?.effect(width, height, radius / scale, sampleDensity)
            } catch (_: IllegalArgumentException) {
                shader = null
                null
            } else null
            crop.node.setRenderEffect(if (effect == null) frost else RenderEffect.createChainEffect(effect, frost))
        }
        crop.draw(canvas, scene, at.left, at.top, width, height)
    }

    fun release() = crop.release()
}

@RequiresApi(33)
private class Refraction(context: Context) {
    private val program = RuntimeShader(context.resources.openRawResource(R.raw.fc_glass)
        .bufferedReader().use { it.readText() })

    fun effect(width: Int, height: Int, radius: Float, density: Float): RenderEffect {
        program.setFloatUniform("halfSize", width / 2f, height / 2f)
        program.setFloatUniform("radius", radius)
        program.setFloatUniform("edge", min(radius, density * 8f))
        return RenderEffect.createRuntimeShaderEffect(program, "scene")
    }
}
