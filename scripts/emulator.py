# SPDX-License-Identifier: AGPL-3.0-or-later
"""Drives the driver app on an Android emulator, for the tests that run there."""

import http.client
import http.server
import os
import re
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import xml.etree.ElementTree as ET
from collections.abc import Callable
from pathlib import Path

from kilroy_api import PASSWORD, SERVER

APP = "com.wielandtech.kilroy"
# How an emulator reaches this computer.
PHONE_HOST, PHONE_PORT = "10.0.2.2", 8443
# What a failed test leaves for whoever looks into it.
RESULTS = Path(os.environ.get("KILROY_TEST_RESULTS", "test-results"))


class Proxy(http.server.BaseHTTPRequestHandler):
    """Adds HTTPS, which the app insists on, and notes when the first sync starts."""

    protocol_version = "HTTP/1.1"
    sync_started: float | None = None
    sync_bytes = 0
    inspections_sent = 0

    def forward(self) -> None:
        syncing = self.path.startswith("/api/v1/sync/")
        if syncing and Proxy.sync_started is None:
            Proxy.sync_started = time.monotonic()
        body = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        connection = http.client.HTTPConnection(SERVER.netloc, timeout=60)
        connection.request(self.command, self.path, body, dict(self.headers))
        response = connection.getresponse()
        content = response.read()
        connection.close()
        if syncing:
            Proxy.sync_bytes += len(content)
        if self.command == "PUT" and self.path.startswith("/api/v1/inspections/"):
            Proxy.inspections_sent += 1
            if Proxy.inspections_sent == 1:
                # The server has saved it, but the phone never learns that.
                self.close_connection = True
                return
        self.send_response(response.status)
        for name, value in response.getheaders():
            if name.lower() not in ("content-length", "transfer-encoding", "connection", "date", "server"):
                self.send_header(name, value)
        if response.status != 204:
            self.send_header("Content-Length", str(len(content)))
        self.end_headers()
        self.wfile.write(content)

    do_GET = do_POST = do_PUT = do_DELETE = forward

    def log_message(self, *_: object) -> None:
        pass


def openssl(*args: str) -> str:
    return subprocess.run(["openssl", *args], check=True, capture_output=True, text=True).stdout


def start_proxy(folder: str) -> str:
    """Returns the file with the proxy's certificate."""
    certificate, key = os.path.join(folder, "certificate.pem"), os.path.join(folder, "key.pem")
    openssl("req", "-x509", "-newkey", "rsa:2048", "-nodes", "-keyout", key, "-out", certificate, "-days", "30",
            "-subj", "/CN=Kilroy test", "-addext", f"subjectAltName=IP:{PHONE_HOST}")
    server = http.server.ThreadingHTTPServer(("127.0.0.1", PHONE_PORT), Proxy)
    context = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    context.load_cert_chain(certificate, key)
    # Shakes hands in the thread of each connection, so that a slow one does not hold up the others.
    server.socket = context.wrap_socket(server.socket, server_side=True, do_handshake_on_connect=False)
    threading.Thread(target=server.serve_forever, daemon=True).start()
    return certificate


# The Android SDK is often not in PATH.
if "ANDROID_HOME" in os.environ:
    os.environ["PATH"] += os.pathsep + os.path.join(os.environ["ANDROID_HOME"], "platform-tools")


def adb(*args: str) -> str:
    return subprocess.run(["adb", *args], check=True, capture_output=True, text=True, timeout=120).stdout


def trust(certificate: str) -> None:
    """Adds a certificate to those that the emulator's system trusts, until it restarts."""
    name = openssl("x509", "-noout", "-subject_hash_old", "-in", certificate).strip() + ".0"
    adb("root")
    adb("wait-for-device")
    adb("push", certificate, "/data/local/tmp/" + name)
    trusted = "/system/etc/security/cacerts"
    adb("shell", f"""set -e
        mkdir -p /data/local/tmp/trusted
        cp {trusted}/* /data/local/tmp/trusted
        mount -t tmpfs tmpfs {trusted}
        cp /data/local/tmp/trusted/* /data/local/tmp/{name} {trusted}
        chmod 755 {trusted}
        chmod 644 {trusted}/*
        chcon u:object_r:system_file:s0 {trusted} {trusted}/*""")


def label(node: ET.Element) -> str:
    return node.get("text") or node.get("content-desc") or ""


def screen() -> list[ET.Element]:
    """What is on the screen. Empty while something on it still moves."""
    try:
        adb("shell", "rm -f /sdcard/ui.xml; uiautomator dump /sdcard/ui.xml")
        return list(ET.fromstring(adb("shell", "cat", "/sdcard/ui.xml")).iter("node"))
    except (subprocess.CalledProcessError, ET.ParseError):
        return []


def dismiss_system_dialog(nodes: list[ET.Element]) -> list[ET.Element]:
    """On a busy computer, the emulator's own status bar can hang and cover the app. A dialog about the app stays."""
    if not any(label(node) == "System UI isn't responding" for node in nodes):
        return nodes
    print("The emulator's System UI was slow")
    for node in nodes:
        if label(node) == "Wait":
            tap(node)
    return []


def find(pattern: str, wait: float = 60, kind: str = "") -> ET.Element:
    end = time.monotonic() + wait
    while True:
        nodes = dismiss_system_dialog(screen())
        for node in nodes:
            if re.search(pattern, label(node)) and (node.get("class") or "").endswith(kind):
                return node
        if time.monotonic() > end:
            print("On the screen:", [label(node) for node in nodes if label(node)])
            print(adb("logcat", "-d", "-t", "100", "*:W"))
            raise SystemExit(f"{pattern!r} did not appear")
        time.sleep(0.2)


def tap(node: ET.Element) -> None:
    x1, y1, x2, y2 = map(int, re.findall(r"\d+", node.get("bounds") or ""))
    adb("shell", "input", "tap", str((x1 + x2) // 2), str((y1 + y2) // 2))


def fill(position: int, value: str) -> None:
    """Types into one of the fields on the screen."""
    find("", kind="EditText")
    tap([node for node in screen() if (node.get("class") or "").endswith("EditText")][position])
    time.sleep(1)
    adb("shell", "input", "text", value)


def press_enter() -> None:
    adb("shell", "input", "keyevent", "KEYCODE_ENTER")


def open_app() -> None:
    adb("shell", "am", "force-stop", APP)
    adb("shell", "monkey", "-p", APP, "1")


def bounds(node: ET.Element) -> list[int]:
    return list(map(int, re.findall(r"\d+", node.get("bounds") or "")))


def scroll_to(pattern: str) -> ET.Element:
    """Moves the page up until something is in its middle part, where it can be pressed."""
    width, height = map(int, re.findall(r"\d+", adb("shell", "wm", "size"))[-2:])
    for _ in range(25):
        for node in dismiss_system_dialog(screen()):
            if re.search(pattern, label(node)) and height * 0.12 < sum(bounds(node)[1::2]) / 2 < height * 0.88:
                return node
        adb("shell", "input", "swipe", *map(str, (width // 2, height * 2 // 3, width // 2, height * 2 // 5, 600)))
    return find(pattern, wait=0)


def connected(on: bool) -> None:
    adb("shell", "cmd", "connectivity", "airplane-mode", "disable" if on else "enable")


def sign_in(email: str) -> None:
    """Connects the app to the server and signs in, on a phone where the app was never opened."""
    open_app()
    find("Connect to your fleet", wait=120)
    fill(0, f"{PHONE_HOST}:{PHONE_PORT}")
    press_enter()
    tap(find("Yes, connect"))
    find("Forgot your password")
    fill(0, email)
    fill(1, PASSWORD)
    press_enter()


def save_screenshot(name: str) -> None:
    RESULTS.mkdir(parents=True, exist_ok=True)
    picture = subprocess.run(["adb", "exec-out", "screencap", "-p"], check=True, capture_output=True, timeout=60).stdout
    (RESULTS / f"{name}.png").write_bytes(picture)


def save_failure() -> None:
    """Saves the screen and the phone's log. Whatever goes wrong here must not hide the failure itself."""
    for save in (
        lambda: save_screenshot("failure"),
        lambda: (RESULTS / "failure.xml").write_text(adb("exec-out", "uiautomator", "dump", "/dev/tty")),
        lambda: (RESULTS / "phone.log").write_text(adb("logcat", "-d")),
    ):
        try:
            save()
        except (OSError, subprocess.SubprocessError) as error:
            print("Could not save everything about the failure:", error)
    print(f"Screenshots and logs are in {RESULTS.resolve()}")
    log = Path(os.environ.get("KILROY_SERVER_LOG", ""))
    if log.is_file():
        print("The end of the server's log:", *log.read_text().splitlines()[-40:], sep="\n")


def run(test: Callable[[], None]) -> None:
    """Installs the app that is named on the command line, and runs a test with it."""
    with tempfile.TemporaryDirectory() as folder:
        try:
            trust(start_proxy(folder))
            adb("install", "-r", sys.argv[1])
            adb("shell", "pm", "clear", APP)
            adb("shell", "pm", "grant", APP, "android.permission.CAMERA")
            connected(True)
            test()
        except BaseException:
            save_failure()
            raise
