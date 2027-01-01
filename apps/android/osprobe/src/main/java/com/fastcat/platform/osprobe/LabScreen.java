package com.fastcat.platform.osprobe;

import android.app.Instrumentation;
import android.graphics.Rect;
import android.os.Bundle;
import android.util.Xml;
import android.view.accessibility.AccessibilityNodeInfo;
import java.io.IOException;
import java.io.StringWriter;
import org.xmlpull.v1.XmlSerializer;

// Test APK only. A live Chronometer may prevent uiautomator dump from ever seeing idle.
public final class LabScreen extends Instrumentation {
    private static final String LAB = "com.fastcat.platform.fastcat.local";
    @Override public void onCreate(Bundle args) { start(); }
    @Override public void onStart() {
        Bundle result = new Bundle();
        // Attaching UiAutomation can land in the middle of a window transition.
        // Await just the live app tree, not an idle clock on a connected screen.
        android.app.UiAutomation ui = getUiAutomation();
        AccessibilityNodeInfo root = ui.getRootInActiveWindow();
        for (int i = 0; root == null && i < 10; i++) {
            android.os.SystemClock.sleep(70);
            root = ui.getRootInActiveWindow();
        }
        if (root != null && LAB.contentEquals(root.getPackageName())) {
            try {
                StringWriter out = new StringWriter();
                XmlSerializer x = Xml.newSerializer();
                x.setOutput(out);
                walk(x, root);
                x.flush();
                result.putString("tree", out.toString());
            } catch (IOException e) { finish(0, result); return; }
        }
        finish(-1, result);
    }
    private static void walk(XmlSerializer x, AccessibilityNodeInfo n) throws IOException {
        if (!LAB.equals(String.valueOf(n.getPackageName())) || n.isPassword() || n.isEditable()) return;
        Rect r = new Rect();
        n.getBoundsInScreen(r);
        x.startTag(null, "node");
        x.attribute(null,"package",LAB);
        x.attribute(null,"bounds",r.toShortString());
        x.attribute(null,"enabled",String.valueOf(n.isEnabled()));
        x.attribute(null,"selected",String.valueOf(n.isSelected()));
        x.attribute(null,"checked",String.valueOf(n.isChecked()));
        x.attribute(null,"clickable",String.valueOf(n.isClickable()));
        x.attribute(null,"text",n.getText()==null?"":n.getText().toString());
        x.attribute(null,"content-desc",String.valueOf(n.getContentDescription()));
        for (int i=0;i<n.getChildCount();i++) {
            AccessibilityNodeInfo child=n.getChild(i);
            if(child!=null) walk(x,child);
        }
        x.endTag(null, "node");
    }
}
