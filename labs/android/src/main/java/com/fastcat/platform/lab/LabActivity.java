package com.fastcat.platform.lab;

import android.app.Activity;
import android.os.Bundle;
import android.util.Log;
import android.widget.*;
import java.io.BufferedReader;
import java.io.InputStreamReader;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import probe.Probe;

public final class LabActivity extends Activity {
    private final ExecutorService executor = Executors.newSingleThreadExecutor();
    private TextView result;
    private Button retry;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        ScrollView scroller = new ScrollView(this);
        LinearLayout root = new LinearLayout(this);
        root.setOrientation(LinearLayout.VERTICAL);
        int inset = Math.round(24 * getResources().getDisplayMetrics().density);
        root.setPadding(inset, 3 * inset, inset, inset);
        root.setBackgroundColor(0xfff5f7fc);
        root.addView(text("FastCat Lab", 25, 0xff153769));
        root.addView(text("设备密钥与加密传输验证", 18, 0xff223958));
        root.addView(text("仅收发随机测试数据，不接管系统网络。", 15, 0xff536685));
        result = text("", 16, 0xff294f72);
        result.setTextIsSelectable(true);
        root.addView(result);
        retry = new Button(this);
        retry.setText("重新检测");
        retry.setOnClickListener(v -> runChecks());
        root.addView(retry);
        scroller.addView(root);
        setContentView(scroller);
        runChecks();
    }

    private TextView text(String value, int size, int color) {
        TextView label = new TextView(this);
        label.setText(value);
        label.setTextColor(color);
        label.setTextSize(size);
        label.setPadding(0, 14, 0, 22);
        return label;
    }

    private void runChecks() {
        result.setText("正在检查系统密钥和连接…");
        retry.setEnabled(false);
        executor.execute(() -> {
            StringBuilder report = new StringBuilder();
            try {
                PlatformKey key = new PlatformKey();
                report.append(Probe.run("", key)).append("\n");
                try (BufferedReader reader = new BufferedReader(new InputStreamReader(
                        getAssets().open("endpoint.txt"), java.nio.charset.StandardCharsets.US_ASCII))) {
                    String config = reader.readLine();
                    if (config == null || config.isEmpty()) throw new IllegalStateException();
                    report.append(config.startsWith("PAIR.") ? Probe.pair(config, "Android", key) : Probe.run(config, key));
                }
            } catch (Exception problem) {
                report.append("FAIL ").append(problem.getClass().getSimpleName());
            }
            Log.i("FCPLab", report.toString());
            runOnUiThread(() -> {
                if (isDestroyed()) return;
                result.setText(report.toString());
                result.setTextColor(report.indexOf("FAIL") >= 0 ? 0xffb22a30 : 0xff106845);
                retry.setEnabled(true);
            });
        });
    }

    @Override protected void onDestroy() {
        executor.shutdownNow();
        super.onDestroy();
    }
}
