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

import re
import time
import xml.etree.ElementTree as ET

from emulator import (
    APP, Proxy, adb, bounds, connected, find, label, open_app, run, screen, scroll_to, sign_in, tap,
)
from kilroy_api import ADMIN_EMAIL, Api, first_admin, publish_all_drafts, tag_zones

VEHICLES = 500
LIMIT_SECONDS = 10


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
    api = first_admin()
    api.call("POST", "/sites", {"name": "North", "time_zone": "America/Chicago"})
    publish_all_drafts(api)
    add_short_checklist(api)
    rows = "A-0,Yard truck,North,,SN-A,,mi\n"
    rows += "".join(f"T-{n},Tractor,North,,SN-{n},,mi\n" for n in range(VEHICLES - 1))
    api.call("POST", "/vehicles/import", "unit_number,type,site,vin,serial_number,plate,meter_unit\n" + rows, "text/csv")

    count = tag_zones(api, [
        {"vehicle_id": vehicle["vehicle_id"], "zone_id": zone["zone_id"]}
        for vehicle in api.everything("/vehicle-zones") for zone in vehicle["zones"]
    ])
    print(f"Added {VEHICLES} vehicles and {count} tags")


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

    connected(True)
    find("^Signed and sent", wait=180)
    api = Api(ADMIN_EMAIL)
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


def test() -> None:
    sign_in(ADMIN_EMAIL)
    shown = f"^{VEHICLES} vehicles are on this phone"
    print(label(find(shown)))
    # Looking at the screen takes a moment too, so the sync itself was faster.
    seconds = time.monotonic() - (Proxy.sync_started or 0)
    print(f"First sync: {seconds:.1f} seconds, {Proxy.sync_bytes // 1024} KiB")
    if seconds >= LIMIT_SECONDS:
        raise SystemExit(f"The first sync has to finish in less than {LIMIT_SECONDS} seconds")

    check_tagging()
    connected(False)
    open_app()
    find("^No connection to the server")
    find(shown)
    print("The fleet is there without a connection")
    check_walkaround()
    check_sending()


if __name__ == "__main__":
    add_fleet()
    run(test)
