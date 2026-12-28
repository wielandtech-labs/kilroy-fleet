# SPDX-License-Identifier: AGPL-3.0-or-later
import base64
import io
import re
import subprocess
import time
import xml.etree.ElementTree as ET


def adb(*args):
    return subprocess.run(["adb", "shell", *args], capture_output=True, text=True).stdout


def nodes():
    for _ in range(5):
        adb("uiautomator", "dump", "/sdcard/ui.xml")
        try:
            return list(ET.fromstring(adb("cat", "/sdcard/ui.xml")).iter("node"))
        except ET.ParseError:
            time.sleep(1)
    return []


def picture(name):
    from PIL import Image

    raw = subprocess.run(["adb", "exec-out", "screencap", "-p"], capture_output=True).stdout
    out = io.BytesIO()
    image = Image.open(io.BytesIO(raw)).convert("RGB")
    image.resize((image.width // 2, image.height // 2)).save(out, "JPEG", quality=60)
    print("IMAGE", name, base64.b64encode(out.getvalue()).decode(), flush=True)


def label(node):
    return node.get("text") or node.get("content-desc") or ""


def find(match, wait=60):
    end = time.time() + wait
    while time.time() < end:
        for node in nodes():
            if match(node):
                return node
        time.sleep(1)
    print("ON SCREEN", [label(n) for n in nodes()])
    print(adb("logcat", "-d", "-t", "80", "*:E"))
    raise SystemExit("not found")


def tap(node):
    x1, y1, x2, y2 = map(int, re.findall(r"\d+", node.get("bounds")))
    adb("input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))


adb("monkey", "-p", "com.wielandtech.kilroy", "1")
find(lambda n: label(n) == "Connect to your fleet", 120)
is_field = lambda n: n.get("class") == "android.widget.EditText"
for host in ["expired.badssl.com", "self-signed.badssl.com", "wrong.host.badssl.com", "no-such-host.wielandtech.com", "example.com"]:
    tap(find(is_field))
    time.sleep(2)
    adb("input", "keycombination", "113", "29")  # Ctrl+A
    adb("input", "text", host)
    time.sleep(1)
    print("KEYBOARD", re.findall(r"mInputShown=\w+", adb("dumpsys", "input_method"))[:1], adb("wm", "size").strip())
    print("LAYOUT", [(label(n), n.get("bounds")) for n in nodes() if label(n)])
    picture(host + "-keyboard")
    adb("input", "keyevent", "66")
    time.sleep(15)
    picture(host)
    print("RESULT", host, [label(n) for n in nodes() if len(label(n)) > 60])
