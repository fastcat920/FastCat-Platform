package com.fastcat.platform.fastcat

import android.Manifest
import android.annotation.SuppressLint
import android.app.Activity
import android.content.Intent
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.graphics.Color
import android.graphics.ImageFormat
import android.hardware.camera2.*
import android.media.ImageReader
import android.os.Bundle
import android.os.Handler
import android.os.HandlerThread
import android.view.SurfaceHolder
import android.view.SurfaceView
import android.widget.ImageView
import com.google.zxing.*
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import com.google.zxing.qrcode.QRCodeWriter
import java.util.concurrent.atomic.AtomicBoolean
import kotlin.math.abs

fun qrBitmap(text: String): Bitmap {
    val matrix = QRCodeWriter().encode(text, BarcodeFormat.QR_CODE, 580, 580)
    return Bitmap.createBitmap(matrix.width, matrix.height, Bitmap.Config.ARGB_8888).apply {
        val pixels =
            IntArray(width * height) {
                if (matrix[it % width, it / width]) Color.BLACK else Color.WHITE
            }
        setPixels(pixels, 0, width, 0, 0, width, height)
    }
}

fun MainActivity.loginCode() {
    call("qr") { qr ->
        val id = qr.optString("id")
        val d =
            sheet(tr("扫码登录")) {
                txt(tr("在已登录的手机上打开「我的」→「设备管理」→「扫码登录」，核对码一致后确认。"), 15, hint, 16)
                slot(
                    ImageView(context).apply {
                        setImageBitmap(qrBitmap("fastcat://login/$id"))
                        contentDescription = tr("一次性登录二维码")
                    },
                    FILL,
                    dp(228),
                    top = 16,
                )
                txt(tr("核对码  {0}", qr.optString("check")), 19, ink, 10, true, true)
                btn(tr("重新生成")) { loginCode() }
            }
        val poll =
            object : Runnable {
                override fun run() {
                    if (!d.isShowing || logged || isDestroyed) return
                    if (!foreground || busy) {
                        Core.main.postDelayed(this, 1800)
                        return
                    }
                    work(
                        { Core.call("claim", obj("id" to id)) },
                        error = { code ->
                            if (code == "pending") Core.main.postDelayed(this, 1800) else fail(code)
                        },
                    ) {
                        state = it
                        d.dismiss()
                        render()
                        refresh()
                    }
                }
            }
        Core.main.postDelayed(poll, 1800)
    }
}

fun MainActivity.inspect(code: String) {
    if (!code.matches(Regex("fastcat://login/[a-f0-9]{48}"))) {
        notice(tr("请扫描快猫的登录二维码"))
        return
    }
    val id = code.takeLast(48)
    call("inspect", obj("id" to id)) {
        val check = it.optString("check")
        confirm(tr("允许 {0} 登录？", it.optString("name")), tr("核对码  {0}\n仅在你发起登录且核对码一致时确认。", check), tr("确认登录")) {
            call("approve", obj("id" to id, "check" to check)) {
                modal?.dismiss()
                success(tr("已确认登录"))
                refresh()
            }
        }
    }
}

// The camera never sends frames over the network. Only a matching single-use
// challenge ID is returned to the account screen, where approval is explicit.
class ScanActivity : Activity(), SurfaceHolder.Callback {
    override fun attachBaseContext(base: android.content.Context) = super.attachBaseContext(base.clientAppearance())

    private val thread = HandlerThread("FastCat QR")
    private lateinit var handler: Handler
    private lateinit var preview: SurfaceView
    private val done = AtomicBoolean()
    private var camera: CameraDevice? = null
    private var reader: ImageReader? = null
    private var session: CameraCaptureSession? = null
    private var generation = 0
    private var opening = false
    private var resumed = false

    override fun onCreate(state: Bundle?) {
        super.onCreate(state)
        thread.start()
        handler = Handler(thread.looper)
        preview = SurfaceView(this)
        preview.holder.addCallback(this)
        setContentView(
            stack().apply {
                setBackgroundColor(Color.BLACK)
                txt(tr("扫一扫"), 22, Color.WHITE, 48, true, true)
                slot(preview, FILL, 0, 1f, top = 16)
                btn(tr("返回")) { finish() }
                    .apply {
                        (layoutParams as android.widget.LinearLayout.LayoutParams).bottomMargin =
                            dp(54)
                    }
            }
        )
        if (checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED)
            requestPermissions(arrayOf(Manifest.permission.CAMERA), 2)
    }

    override fun onRequestPermissionsResult(
        code: Int,
        permissions: Array<out String>,
        results: IntArray,
    ) {
        super.onRequestPermissionsResult(code, permissions, results)
        if (results.firstOrNull() == PackageManager.PERMISSION_GRANTED) open() else problem()
    }

    private fun problem() {
        runOnUiThread {
            if (!isFinishing && !isDestroyed && done.compareAndSet(false, true)) {
                android.widget.Toast.makeText(
                        this,
                        tr("无法访问相机，请检查权限"),
                        android.widget.Toast.LENGTH_SHORT,
                    )
                    .show()
                finish()
            }
        }
    }

    @SuppressLint("MissingPermission")
    private fun open() {
        if (
            !resumed ||
                opening ||
                !preview.holder.surface.isValid ||
                checkSelfPermission(Manifest.permission.CAMERA) != PackageManager.PERMISSION_GRANTED
        )
            return
        opening = true
        val token = ++generation
        try {
            val service = getSystemService(CameraManager::class.java)
            val id =
                service.cameraIdList.first {
                    service.getCameraCharacteristics(it).get(CameraCharacteristics.LENS_FACING) ==
                        CameraCharacteristics.LENS_FACING_BACK
                }
            val caps =
                service
                    .getCameraCharacteristics(id)
                    .get(CameraCharacteristics.SCALER_STREAM_CONFIGURATION_MAP)!!
            val size =
                caps
                    .getOutputSizes(ImageFormat.YUV_420_888)
                    .filter { it.width <= 1920 }
                    .minBy { abs(it.width - 1280) }
            preview.holder.setFixedSize(size.width, size.height)
            val active =
                ImageReader.newInstance(size.width, size.height, ImageFormat.YUV_420_888, 2)
            reader = active
            val decoder = QRCodeReader()
            active.setOnImageAvailableListener(
                { source ->
                    val frame =
                        runCatching { source.acquireLatestImage() }.getOrNull()
                            ?: return@setOnImageAvailableListener
                    frame.use {
                        if (done.get()) return@use
                        val plane = it.planes[0]
                        val stride = plane.rowStride
                        val bytes = ByteArray(plane.buffer.remaining())
                        plane.buffer.get(bytes)
                        val code =
                            runCatching {
                                    val y =
                                        PlanarYUVLuminanceSource(
                                            bytes,
                                            stride,
                                            it.height,
                                            0,
                                            0,
                                            it.width,
                                            it.height,
                                            false,
                                        )
                                    decoder.decode(BinaryBitmap(HybridBinarizer(y))).text
                                }
                                .getOrNull()
                        if (code != null && code.matches(Regex("fastcat://login/[a-f0-9]{48}"))) {
                            runOnUiThread {
                                if (token == generation && done.compareAndSet(false, true)) {
                                    setResult(RESULT_OK, Intent().putExtra("code", code))
                                    finish()
                                }
                            }
                        }
                    }
                },
                handler,
            )
            service.openCamera(
                id,
                object : CameraDevice.StateCallback() {
                    override fun onOpened(device: CameraDevice) {
                        if (token != generation) {
                            device.close()
                            return
                        }
                        camera = device
                        val surfaces = listOf(preview.holder.surface, active.surface)
                        try {
                            @Suppress("DEPRECATION")
                            device.createCaptureSession(
                                surfaces,
                                object : CameraCaptureSession.StateCallback() {
                                    override fun onConfigured(s: CameraCaptureSession) {
                                        if (token != generation) {
                                            s.close()
                                            return
                                        }
                                        session = s
                                        runCatching {
                                                val req =
                                                    device.createCaptureRequest(
                                                        CameraDevice.TEMPLATE_PREVIEW
                                                    )
                                                surfaces.forEach(req::addTarget)
                                                s.setRepeatingRequest(req.build(), null, handler)
                                            }
                                            .onFailure { problem() }
                                    }

                                    override fun onConfigureFailed(s: CameraCaptureSession) {
                                        if (token == generation) problem()
                                    }
                                },
                                Core.main,
                            )
                        } catch (_: Exception) {
                            problem()
                        }
                    }

                    override fun onDisconnected(c: CameraDevice) {
                        c.close()
                        if (token == generation) problem()
                    }

                    override fun onError(c: CameraDevice, code: Int) {
                        c.close()
                        if (token == generation) problem()
                    }
                },
                Core.main,
            )
        } catch (_: Exception) {
            problem()
        }
    }

    private fun close() {
        generation++
        opening = false
        session?.close()
        session = null
        camera?.close()
        camera = null
        reader?.close()
        reader = null
    }

    override fun onPause() {
        resumed = false
        close()
        super.onPause()
    }

    override fun onResume() {
        super.onResume()
        resumed = true
        open()
    }

    override fun onDestroy() {
        close()
        thread.quitSafely()
        super.onDestroy()
    }

    override fun surfaceCreated(holder: SurfaceHolder) = open()

    override fun surfaceChanged(holder: SurfaceHolder, format: Int, w: Int, h: Int) = open()

    override fun surfaceDestroyed(holder: SurfaceHolder) = close()
}
