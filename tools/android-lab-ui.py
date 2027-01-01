"""Interact only with the isolated FCPLocal35 AVD and its platform prompt."""
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import time
from xml.etree import ElementTree


def adb(*args):
    return subprocess.check_output(["adb", *args], timeout=18, text=True).strip()


def verify():
    if not (re.fullmatch(r"emulator-\d+", os.environ["ANDROID_SERIAL"])
            and adb("shell", "getprop", "ro.kernel.qemu") == "1"
            and adb("emu", "avd", "name").splitlines()[0] == "FCPLocal35"):
        raise SystemExit("A dedicated FCPLocal35 emulator is required")


catalog = json.loads((Path(__file__).resolve().parents[1] / "design/i18n/client.en.json").read_text(encoding="utf-8"))


def matches(item, label):
    return item.get("content-desc") in (label, catalog[label])


def current_ui():
    # During a transition uiautomator may return success with a null root
    # and leave the previous XML in place. Never tap or verify that old tree.
    path = "/data/local/tmp/fcp-ui.xml"
    for _ in range(3):
        if os.getenv("FCP_OS_PROBE") == "1":
            screen = adb("shell", "am", "instrument", "-w", "com.fastcat.platform.osprobe/.LabScreen")
            tree = re.search(r"tree=(<node.*</node>)", screen, re.S)
            if tree:
                return ElementTree.fromstring(tree.group(1))
        if path in adb("shell", "uiautomator", "dump", path):
            return ElementTree.fromstring(adb("exec-out", "cat", path))
        time.sleep(0.35)
    raise SystemExit("Android did not expose a current UI tree")


def find(role, tap=False):
    for _ in range(6):
        tree = current_ui()
        for item in tree.iter("node"):
            if item.get("enabled") != "true" or item.get("clickable") != "true":
                continue
            pkg = item.get("package")
            if role != "allow" and pkg == "com.fastcat.app" and matches(item, role):
                pass
            elif (role == "allow" and pkg == "com.android.vpndialogs"
                  and item.get("resource-id") == "android:id/button1"):
                pass
            elif (role == "allow" and pkg == "com.fastcat.app"
                  and matches(item, "断开连接")):
                return  # already approved on this test AVD
            else:
                continue
            if tap:
                l, t, r, b = map(int, re.findall(r"\d+", item.get("bounds")))
                adb("shell", "input", "tap", str((l + r) // 2), str((t + b) // 2))
            return
        time.sleep(1)
    raise SystemExit("Missing Android UI element " + role)


def bounds(item):
    return tuple(map(int, re.findall(r"\d+", item.get("bounds"))))


def tap(item):
    l, t, r, b = bounds(item)
    adb("shell", "input", "tap", str((l + r) // 2), str((t + b) // 2))


def button(label):
    for _ in range(5):
        tree = current_ui()
        for row in tree.iter("node"):
            if (row.get("enabled") == "true" and row.get("clickable") == "true"
                    and row.get("package") == "com.fastcat.app"
                    and (matches(row, label) or any(d.get("text") in (label, catalog[label])
                                                   for d in row.iter("node")))):
                return tree, row
        time.sleep(0.5)
    raise SystemExit("Missing Android button " + label)


def check_routes(connected):
    tap(button("节点选择")[1])
    icon = os.environ.get("FCP_EXPECTED_CONFIG") == "candidate"
    for attempt in range(3):
        tree, retry = button("重新检测")
        texts = [row.get("text", "") for row in tree.iter("node")]
        def has_field(key):
            return any(s.startswith((key + " · ", catalog[key] + " · ")) for s in texts)
        assert has_field("选择方式"), "Missing saved choice"
        assert has_field("实际连接") == connected, "Actual route should reflect the live tunnel only"
        # The leading radio indicator is a drawable. Check semantic selection
        # and distinguish the trailing latency target from the group expander.
        selected = next(r for r in tree.iter("node")
                        if r.get("selected") == "true" and r.get("clickable") == "true"
                        and any(d.get("content-desc", "").endswith(("重新检测", catalog["重新检测"]))
                                for d in r.iter("node")))
        delay = next(d for d in selected.iter("node")
                     if d.get("content-desc", "").endswith(("重新检测", catalog["重新检测"])))
        name = next(d for d in selected.iter("node")
                    if d is not delay and any(c.isalnum() for c in d.get("text", "")))
        x1, y1, x2, y2 = bounds(name)
        left, top, right, bottom = bounds(delay)
        assert x1 < x2 <= left < right and max(y1, top) < min(y2, bottom)
        assert re.fullmatch(r"⚡" if icon else r"[1-9]\d* ms", delay.get("text"))
        if not attempt:
            position = bounds(name)
            identity = name.get("text")
            tap(retry)
        else:
            assert position == bounds(name), "Retest moved the selected route"
            assert identity == name.get("text"), "Latency tap changed selection"
            if attempt == 1:
                assert delay.get("clickable") == "true" and delay.get("enabled") == "true"
                tap(delay)
    output = "android-line-icon.png" if icon else (
        "android-line-live.png" if connected else "android-line-latency.png")
    (Path("build/ui") / output).write_bytes(subprocess.check_output(
        ["adb", "exec-out", "screencap", "-p"], timeout=18))
    tap(selected)
    print("PASS Android route selection, whole directory and isolated latency retest", connected)


verify()
if sys.argv[1] == "connect":
    find("点击连接", True)
    find("allow", True)
    find("断开连接")
elif sys.argv[1] == "disconnect":
    find("断开连接", True)
    find("点击连接")
elif sys.argv[1] == "modes":
    for label in ("全局代理", "智能分流"):
        tap(button(label)[1])
        find("断开连接")
        # Native RadioButton conveys the current mode through checked.
        assert button(label)[1].get("checked") == "true", label
    print("PASS Android live global and rule mode")
elif sys.argv[1] in ("lines", "lines-connected"):
    check_routes(sys.argv[1] == "lines-connected")
elif sys.argv[1] != "verify":
    raise SystemExit("Expected verify, connect, lines, lines-connected, modes or disconnect")
