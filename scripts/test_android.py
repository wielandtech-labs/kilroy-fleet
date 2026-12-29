#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Tries the built Android app on an emulator against a real server with 500 vehicles.

Run it with `make test-android`. It fails if the first sync takes 10 seconds or more, or if the
fleet is not there when the app opens again without a connection. As an admin, it looks at the tags
of a vehicle. Then it walks to a zone, takes a photo and answers, and stops the app at each step: it
has to open at the same place. It also checks the size of every button, with normal and with double
text size and in dark mode. At last it signs an inspection without a connection. The answer to the
first attempt to send it is lost, and still the server has to have it once, with its photos.
"""

import concurrent.futures
import http.client
import http.server
import json
import os
import re
import ssl
import subprocess
import sys
import tempfile
import threading
import time
import urllib.parse
import xml.etree.ElementTree as ET

VEHICLES = 500
LIMIT_SECONDS = 10
APP = "com.wielandtech.kilroy"
EMAIL, PASSWORD = "dana@example.com", "correct-horse-battery"
SERVER = urllib.parse.urlsplit("http://" + os.environ["KILROY_LISTEN_ADDR"])
# How an emulator reaches this computer.
PHONE_HOST, PHONE_PORT = "10.0.2.2", 8443


class Api:
    """The server's API, as the admin."""

    def __init__(self) -> None:
        self.headers = {"Content-Type": "application/json"}

    def call(self, method: str, path: str, body: object = None, content_type: str = "application/json"):
        data = body if isinstance(body, str) else json.dumps(body)
        connection = http.client.HTTPConnection(SERVER.netloc, timeout=60)
        connection.request(method, "/api/v1" + path, data, {**self.headers, "Content-Type": content_type})
        response = connection.getresponse()
        content = response.read()
        connection.close()
        if response.status >= 300:
            raise SystemExit(f"{method} {path}: {response.status} {content.decode()}")
        if response.getheader("Content-Type", "").startswith("image/"):
            return content
        return json.loads(content) if content else None

    def sign_in(self) -> None:
        session = self.call("POST", "/app-session", {"email": EMAIL, "password": PASSWORD, "device_name": "Test"})
        self.headers["Authorization"] = "Bearer " + session["access_token"]


def add_short_checklist(api: Api) -> None:
    """Adds a vehicle type with one zone and one component, so that an inspection is quick to finish."""
    kind = api.call("POST", "/vehicle-types", {"name": "Yard truck", "inspection_types": ["pre_trip"], "rule_set": "none"})
    draft = api.call("POST", "/template-drafts", {"vehicle_type_id": kind["id"], "inspection_type": "pre_trip"})
    component = {
        "name": "Lights", "instructions": "", "allowed_answers": ["ok", "defect"],
        "defect_needs_photo": True, "default_severity": "safety",
    }
    zones = [{"name": "Yard", "requires_scan": True, "components": [component]}]
    draft = api.call("PUT", f"/template-drafts/{draft['id']}", {"revision": draft["revision"], "zones": zones})
    api.call("POST", f"/template-drafts/{draft['id']}/publish", {"revision": draft["revision"], "confirmed_uncovered_items": []})


def add_fleet() -> None:
    """Adds tractors with a tag in every zone, for both inspections of the starter template, and one yard truck."""
    api = Api()
    for _ in range(60):
        try:
            api.call("GET", "/meta")
            break
        except OSError:
            time.sleep(0.5)
    token = urllib.parse.urlsplit(os.environ["KILROY_RESET_LINK"]).fragment.removeprefix("token=")
    api.call("POST", "/password/reset", {"token": token, "new_password": PASSWORD})
    api.sign_in()

    api.call("POST", "/sites", {"name": "North", "time_zone": "America/Chicago"})
    for draft in api.call("GET", "/template-drafts?limit=200")["items"]:
        api.call("POST", f"/template-drafts/{draft['id']}/publish", {
            "revision": draft["revision"],
            "confirmed_uncovered_items": api.call("GET", f"/template-drafts/{draft['id']}/coverage")["uncovered_items"],
        })
    add_short_checklist(api)
    rows = "A-0,Yard truck,North,,SN-A,,mi\n"
    rows += "".join(f"T-{n},Tractor,North,,SN-{n},,mi\n" for n in range(VEHICLES - 1))
    api.call("POST", "/vehicles/import", "unit_number,type,site,vin,serial_number,plate,meter_unit\n" + rows, "text/csv")

    places, cursor = [], ""
    while cursor is not None:
        page = api.call("GET", f"/vehicle-zones?limit=200{cursor and '&cursor=' + cursor}")
        places += [{"vehicle_id": v["vehicle_id"], "zone_id": z["zone_id"]} for v in page["items"] for z in v["zones"]]
        cursor = page["next_cursor"]
    tags = []
    while len(tags) < len(places):
        tags += api.call("POST", "/tags", {"count": min(200, len(places) - len(tags))})["items"]
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        for done in [pool.submit(api.call, "POST", f"/tags/{tag['id']}/assign", place) for tag, place in zip(tags, places)]:
            done.result()
    print(f"Added {VEHICLES} vehicles and {len(tags)} tags")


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


def check_targets(where: str) -> None:
    """Everything that can be pressed has to be at least 48 pixels wide and high, whatever the screen's density."""
    density = int(re.findall(r"\d+", adb("shell", "wm", "density"))[-1])
    nodes = screen()
    edges = {y for node in nodes if (node.get("class") or "").endswith("ScrollView") for y in bounds(node)[1::2]}
    checked = 0
    for node in nodes:
        if node.get("clickable") != "true" or node.get("package") != APP or not label(node):
            continue
        x1, y1, x2, y2 = bounds(node)
        # What the edge of the page cuts off is larger than it looks here.
        if y1 in edges or y2 in edges:
            continue
        checked += 1
        size = [side * 160 / density for side in (x2 - x1, y2 - y1)]
        if min(size) < 47.5:  # rounded to whole dots
            raise SystemExit(f"{where}: {label(node)!r} is only {size[0]:.0f} x {size[1]:.0f}")
    if checked == 0:
        raise SystemExit(f"{where}: found nothing to press")
    print(f"{where}: {checked} targets are large enough")


def check_tagging() -> None:
    """With a connection, an admin sees the zones of a vehicle and their tags."""
    tap(scroll_to("^Assign tags$"))
    tap(find("^T-0, "))
    print("T-0:", label(find(r"^(\d+) of \1 zones have a tag")))
    find("^Front: tag ")
    check_targets("Assigning tags")


def check_walkaround() -> None:
    """Without a connection, stops the app at each step of an inspection."""
    adb("shell", "pm", "grant", APP, "android.permission.CAMERA")
    tap(find("^Start an inspection$"))
    find("^T-0, ")
    check_targets("Choosing a vehicle")
    open_app()
    tap(find("^T-0, "))
    find("^Start Pre-trip$")
    open_app()
    tap(find("^Start Pre-trip$"))
    find("^Start the inspection$")
    check_targets("Last report")
    open_app()
    tap(find("^Start the inspection$"))
    find("^Front, Not done$")
    check_targets("Zones")
    open_app()
    tap(find("^Front, Not done$"))
    find("^Can't scan$")
    open_app()
    tap(find("^Can't scan$"))
    tap(find("^The tag is missing$"))
    find("^Take the photo$")
    open_app()
    tap(scroll_to("^Take the photo$"))
    find("^Photo 1 of the tag's place$")
    open_app()
    find("^Photo 1 of the tag's place$")
    answer = scroll_to(": OK$")
    name = label(answer)
    tap(answer)
    time.sleep(1)

    adb("shell", "settings", "put", "system", "font_scale", "2.0")
    adb("shell", "cmd", "uimode", "night", "yes")
    open_app()
    find("^Not scanned: The tag is missing")
    check_targets("Zone with double text size")
    saved = scroll_to(f"^{re.escape(name)}$")
    if saved.get("checked") != "true":
        raise SystemExit(f"{name!r} was lost: {ET.tostring(saved, encoding='unicode')}")
    check_targets("Checklist with double text size")
    print("The app opened at the same place after each step, with the photo and the answer")


def check_sending() -> None:
    """Signs an inspection without a connection, stops the app, and lets it send later."""
    adb("shell", "settings", "put", "system", "font_scale", "1.0")
    adb("shell", "cmd", "uimode", "night", "no")
    open_app()
    find("^Not scanned: The tag is missing")
    for wanted in ("^Front, Not done", "^Start an inspection$"):
        adb("shell", "input", "keyevent", "KEYCODE_BACK")
        find(wanted)
    tap(find("^Start an inspection$"))
    tap(find("^A-0, "))
    tap(find("^Start Pre-trip$"))
    tap(find("^Start the inspection$"))
    tap(find("^Yard, Not done$"))
    tap(find("^Can't scan$"))
    tap(find("^The tag is missing$"))
    tap(scroll_to("^Take the photo$"))
    find("^Photo 1 of the tag's place$")
    tap(scroll_to("^Lights: Defect$"))
    scroll_to("^What is wrong with Lights")
    tap(next(node for node in screen() if (node.get("class") or "").endswith("EditText")))
    time.sleep(1)
    adb("shell", "input", "text", "Broken")
    time.sleep(1)
    # Also closes the keyboard, which can cover the buttons, and goes back to the top of the page.
    open_app()
    tap(scroll_to("^Take a photo of Lights$"))
    tap(scroll_to("^Take the photo$"))
    find("Photo 1 of Lights$")
    open_app()
    tap(scroll_to("^Back to the zones$"))
    tap(scroll_to("^Review and sign$"))
    scroll_to("Yard, Lights: Broken")
    check_targets("Review")
    tap(scroll_to("^Sign and submit$"))
    find("^Signed and saved on this phone")
    find("^Waiting to be sent$")
    check_targets("Signed inspections")
    open_app()
    find("^Signed and saved on this phone")
    if Proxy.inspections_sent != 0:
        raise SystemExit("Something was sent without a connection")

    adb("shell", "cmd", "connectivity", "airplane-mode", "disable")
    find("^Signed and sent", wait=180)
    api = Api()
    api.sign_in()
    listed = api.call("GET", "/inspections")["items"]
    if len(listed) != 1 or Proxy.inspections_sent != 2:
        raise SystemExit(f"The server has {len(listed)} inspections after {Proxy.inspections_sent} attempts")
    record = api.call("GET", f"/inspections/{listed[0]['id']}")["record"]
    [answer], [scan] = record["answers"], record["scans"]
    photos = answer["defect"]["photo_ids"] + scan["photo_ids"]
    if answer["defect"]["note"] != "Broken" or len(photos) != 2:
        raise SystemExit(f"The record is not what was signed: {record}")
    for photo in photos:
        if not api.call("GET", f"/photos/{photo}"):
            raise SystemExit(f"The photo {photo} is empty")
    print("An inspection that was signed offline arrived once, with its photos, although the first answer was lost")


def main() -> None:
    add_fleet()
    with tempfile.TemporaryDirectory() as folder:
        trust(start_proxy(folder))
        adb("install", "-r", sys.argv[1])
        adb("shell", "pm", "clear", APP)

        open_app()
        find("Connect to your fleet", wait=120)
        fill(0, f"{PHONE_HOST}:{PHONE_PORT}")
        press_enter()
        tap(find("Yes, connect"))
        find("Forgot your password")
        fill(0, EMAIL)
        fill(1, PASSWORD)
        press_enter()
        shown = f"^{VEHICLES} vehicles are on this phone"
        print(label(find(shown)))
        # Looking at the screen takes a moment too, so the sync itself was faster.
        seconds = time.monotonic() - (Proxy.sync_started or 0)
        print(f"First sync: {seconds:.1f} seconds, {Proxy.sync_bytes // 1024} KiB")
        if seconds >= LIMIT_SECONDS:
            raise SystemExit(f"The first sync has to finish in less than {LIMIT_SECONDS} seconds")

        check_tagging()
        adb("shell", "cmd", "connectivity", "airplane-mode", "enable")
        open_app()
        find("^No connection to the server")
        find(shown)
        print("The fleet is there without a connection")
        check_walkaround()
        check_sending()


if __name__ == "__main__":
    main()
