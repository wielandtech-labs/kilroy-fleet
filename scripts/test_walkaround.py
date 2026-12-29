#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""The M1 completion test: an offline walkaround of a tractor and its trailer reaches the server once.

Run it with `make test-walkaround`. It loads the sample fleet, publishes a short template for each of the
two types, and syncs a phone. Without a connection, a driver scans, answers, takes photos and signs, and the
app is stopped on the way. The answer to the first attempt to send is lost. In the end the server must have
exactly one inspection of each vehicle, with every scan, answer, note and photo as it was entered.
"""

import copy
import re
import time
import xml.etree.ElementTree as ET
from collections.abc import Callable

from emulator import (
    Proxy, adb, connected, fill, find, label, open_app, press_enter, run, save_screenshot, screen, scroll_to, sign_in, tap,
)
from kilroy_api import Api, publish
from seed import DRIVER_EMAIL, add_sample_fleet, tag_address

TRACTOR, TRAILER = "T-101", "TR-201"

# The zones and components of the starter templates that stay in the short ones.
SHORT = {
    "Tractor": {
        "Cab": ["Horn", "Wipers and washers"],
        "Front": ["Headlights and front signals", "Engine compartment and leaks"],
    },
    "Trailer": {
        "Nose and connections": ["Trailer parking brake", "Front lights and reflectors"],
        "Rear": ["Rear lights and reflectors", "Mud flaps"],
    },
}
LEAK, FLAP = "Oil leak below the engine", "Left one is missing"


def shorten_templates(admin: Api) -> None:
    """Publishes a new version of both pre-trip templates. Zones keep their IDs, and so their tags."""
    types = {kind["id"]: kind["name"] for kind in admin.everything("/vehicle-types")}
    for version in admin.everything("/template-versions"):
        name = types[version["vehicle_type_id"]]
        if name not in SHORT or version["inspection_type"] != "pre_trip":
            continue
        draft = admin.call("POST", "/template-drafts", {
            "vehicle_type_id": version["vehicle_type_id"], "inspection_type": "pre_trip", "from_version_id": version["id"],
        })
        zones = [
            zone | {"components": [part for part in zone["components"] if part["name"] in SHORT[name][zone["name"]]]}
            for zone in draft["zones"] if zone["name"] in SHORT[name]
        ]
        if {zone["name"]: [part["name"] for part in zone["components"]] for zone in zones} != SHORT[name]:
            raise SystemExit(f"The starter template of {name} has changed: {zones}")
        content = {"revision": draft["revision"], "zones": zones}
        if "not_applicable_items" in draft:
            content["not_applicable_items"] = draft["not_applicable_items"]
        if publish(admin, admin.call("PUT", f"/template-drafts/{draft['id']}", content))["number"] != 2:
            raise SystemExit(f"The new template of {name} is not version 2")


def tag_texts(admin: Api) -> dict[tuple[str, str], str]:
    """What a phone reads from the tag of each zone of the two vehicles."""
    meta = admin.call("GET", "/meta")
    units = {vehicle["id"]: vehicle["unit_number"] for vehicle in admin.everything("/vehicles")}
    return {
        (units[vehicle["vehicle_id"]], zone["name"]): tag_address(meta, zone["tag"])
        for vehicle in admin.everything("/vehicle-zones") if units[vehicle["vehicle_id"]] in (TRACTOR, TRAILER)
        for zone in vehicle["zones"]
    }


def expected_records(tags: dict[tuple[str, str], str]) -> dict[str, dict]:
    """What the driver enters below. A scan is its zone, method, text or reason, and number of photos. An answer
    is its result, and for a defect also the note and the number of photos."""
    return {
        TRACTOR: {
            "scans": [("Cab", "qr", tags[TRACTOR, "Cab"], 0), ("Front", "qr", tags[TRACTOR, "Front"], 0)],
            "answers": {
                "Horn": ("ok",), "Wipers and washers": ("ok",),
                "Headlights and front signals": ("ok",), "Engine compartment and leaks": ("defect", LEAK, 1),
            },
            "level": "basic",
        },
        TRAILER: {
            "scans": [("Nose and connections", "none", "tag_missing", 1), ("Rear", "qr", tags[TRAILER, "Rear"], 0)],
            "answers": {
                "Trailer parking brake": ("not_applicable",), "Front lights and reflectors": ("ok",),
                "Rear lights and reflectors": ("ok",), "Mud flaps": ("defect", FLAP, 0),
            },
            "level": "unverified",
        },
    }


def server_records(api: Api, known: set[str]) -> list[dict]:
    """Every inspection that is new since `known`, in the form of `expected_records`. Reads its photos too."""
    units = {vehicle["id"]: vehicle["unit_number"] for vehicle in api.everything("/vehicles")}
    found = []
    for summary in api.everything("/inspections"):
        if summary["id"] in known:
            continue
        inspection = api.call("GET", f"/inspections/{summary['id']}")
        record = inspection["record"]
        version = api.call("GET", f"/template-versions/{record['template_version_id']}")
        zones = {zone["id"]: zone["name"] for zone in version["zones"]}
        parts = {part["id"]: part["name"] for zone in version["zones"] for part in zone["components"]}
        answers = {}
        for answer in record["answers"]:
            defect = answer.get("defect")
            answers[parts[answer["component_id"]]] = (
                (answer["result"],) if defect is None else (answer["result"], defect["note"], len(defect["photo_ids"]))
            )
        for owner in [*record["scans"], *(answer["defect"] for answer in record["answers"] if "defect" in answer)]:
            for photo in owner["photo_ids"]:
                if not api.call("GET", f"/photos/{photo}").startswith(b"\xff\xd8"):
                    raise SystemExit(f"The photo {photo} is not a JPEG")
        found.append({
            "unit": units[record["vehicle_id"]],
            "walkaround": record["walkaround_id"],
            "driver": record["signature"]["signer_id"],
            "version": version["number"],
            "scans": sorted(
                (zones[scan["zone_id"]], scan["method"], scan.get("raw", scan.get("reason")), len(scan["photo_ids"]))
                for scan in record["scans"]
            ),
            "answers": answers,
            "level": inspection["verification_level"],
        })
    return found


def compare(expected: dict[str, dict], found: list[dict], driver: str) -> list[str]:
    """What is wrong with the inspections on the server: one is lost, doubled or changed."""
    problems = []
    for unit, wanted in expected.items():
        count = sum(record["unit"] == unit for record in found)
        if count != 1:
            problems.append(f"The server has {count} inspections of {unit}")
        for record in found:
            if record["unit"] != unit:
                continue
            for part, value in (wanted | {"driver": driver, "version": 2}).items():
                if record[part] != value:
                    problems.append(f"{unit}: {part} should be {value}, but is {record[part]}")
    problems += [f"Nobody inspected {record['unit']}" for record in found if record["unit"] not in expected]
    if len({record["walkaround"] for record in found}) > 1:
        problems.append("The inspections belong to different walkarounds")
    return problems


def check_comparison(expected: dict[str, dict], found: list[dict], driver: str) -> None:
    """Spoils copies of what the server has, to show that this test would notice."""
    def change(spoil: Callable[[dict], object]) -> list[dict]:
        copies = copy.deepcopy(found)
        spoil(next(record for record in copies if record["unit"] == TRACTOR))
        return copies

    for name, spoiled in {
        "lost": found[1:],
        "doubled": [*found, found[0]],
        "with another answer": change(lambda record: record["answers"].update({"Horn": ("defect", "Quiet", 0)})),
        "without an answer": change(lambda record: record["answers"].pop("Horn")),
        "with another note": change(lambda record: record["answers"].update({"Engine compartment and leaks": ("defect", "Oil", 1)})),
        "without a photo": change(lambda record: record["answers"].update({"Engine compartment and leaks": ("defect", LEAK, 0)})),
        "without a scan": change(lambda record: record["scans"].pop()),
    }.items():
        if not compare(expected, spoiled, driver):
            raise SystemExit(f"This test does not notice an inspection that is {name}")


steps = 0


def step(name: str) -> None:
    """Says how far the test got, and keeps a picture of the screen for the case that it fails later."""
    global steps
    steps += 1
    print(f"{steps}. {name}", flush=True)
    save_screenshot(f"{steps:02}-{re.sub(r'[^a-z0-9]+', '-', name.lower()).strip('-')}")


def exactly(text: str) -> str:
    return f"^{re.escape(text)}$"


def scan(text: str) -> None:
    """Types the text of a tag into the fake scanner."""
    fill(0, text)
    press_enter()


def choose(component: str, answer: str) -> None:
    wanted = exactly(f"{component}: {answer}")
    tap(scroll_to(wanted))
    end = time.monotonic() + 20
    while time.monotonic() < end:
        if any(re.search(wanted, label(node)) and node.get("checked") == "true" for node in screen()):
            return
    raise SystemExit(f"{component}: {answer} was not chosen")


def write_note(component: str, note: str) -> None:
    def field() -> ET.Element:
        scroll_to(exactly(f"What is wrong with {component}?"))
        return next(node for node in screen() if (node.get("class") or "").endswith("EditText"))

    tap(field())
    time.sleep(1)
    adb("shell", "input", "text", note.replace(" ", "%s"))
    time.sleep(1)
    # Closes the keyboard, which covers a part of the page, and shows that the note is saved.
    open_app()
    if label(field()) != note:
        raise SystemExit(f"The note was lost when the app stopped: {label(field())!r}")


def finish_zone(name: str) -> None:
    tap(scroll_to("^Back to the zones$"))
    find(f"^{re.escape(name)}, Done")


def inspect_tractor(tags: dict[tuple[str, str], str]) -> None:
    tap(find("^Start an inspection$"))
    tap(find("^Scan a tag on the vehicle$"))
    scan(tags[TRACTOR, "Cab"])
    find(f"Tag read: {TRACTOR}$")
    step("Found the tractor by its tag")
    tap(scroll_to("^Start Pre-trip$"))
    tap(scroll_to("^Start the inspection$"))

    tap(find("^Cab, Not done$"))
    find("Tag read: Cab$")
    choose("Horn", "OK")
    choose("Wipers and washers", "OK")
    finish_zone("Cab")

    tap(find("^Front, Not done$"))
    scan(tags[TRAILER, "Rear"])
    find(f"^That tag belongs to {TRAILER}, Rear")
    step("Refused the tag of another vehicle")
    tap(find("^Scan again$"))
    scan(tags[TRACTOR, "Front"])
    find("Tag read: Front$")
    choose("Headlights and front signals", "OK")
    choose("Engine compartment and leaks", "Defect")
    write_note("Engine compartment and leaks", LEAK)
    tap(scroll_to("^Take a photo of Engine compartment and leaks$"))
    tap(scroll_to("^Take the photo$"))
    find("Photo 1 of Engine compartment and leaks$")
    step("Reported a defect with a photo")
    finish_zone("Front")


def inspect_trailer(tags: dict[tuple[str, str], str]) -> None:
    tap(scroll_to("^Add a trailer$"))
    tap(find("^Scan a tag on the trailer$"))
    scan(tags[TRAILER, "Rear"])
    find(f"Tag read: {TRAILER}$")
    tap(scroll_to("^Add to this walkaround$"))
    tap(scroll_to("^Add the trailer$"))
    find("^Pre-trip$")
    # Goes back to the top of the page.
    open_app()
    find("^Cab, Done$")
    step("Added the trailer")

    tap(scroll_to("^Nose and connections, Not done$"))
    tap(scroll_to("^Can't scan$"))
    tap(find("^The tag is missing$"))
    tap(scroll_to("^Take the photo$"))
    find("^Photo 1 of the tag's place$")
    step("Continued without a scan")
    choose("Trailer parking brake", "Not applicable")
    choose("Front lights and reflectors", "OK")
    finish_zone("Nose and connections")

    tap(scroll_to("^Rear, Not done$"))
    find("Tag read: Rear$")
    choose("Rear lights and reflectors", "OK")
    choose("Mud flaps", "Defect")
    write_note("Mud flaps", FLAP)
    step("Reported a defect without a photo")
    finish_zone("Rear")


def sign() -> None:
    tap(scroll_to("^Review and sign$"))
    scroll_to(re.escape(LEAK))
    scroll_to(re.escape(FLAP))
    tap(scroll_to("^Sign and submit$"))
    find("^Signed and saved on this phone")
    step("Signed without a connection")
    open_app()
    find("^Signed and saved on this phone")


def test(admin: Api) -> None:
    known = {inspection["id"] for inspection in admin.everything("/inspections")}
    vehicles = len(admin.everything("/vehicles"))
    tags = tag_texts(admin)

    sign_in(DRIVER_EMAIL)
    find(f"^{vehicles} vehicles are on this phone")
    step("Synced the phone")
    connected(False)
    open_app()
    find("^No connection to the server")
    step("Went offline")
    inspect_tractor(tags)
    inspect_trailer(tags)
    sign()
    if Proxy.inspections_sent != 0 or server_records(admin, known):
        raise SystemExit("Something was sent without a connection")

    connected(True)
    find("^Signed and sent", wait=180)
    step("Sent everything")
    # Two inspections, and the one whose first answer was lost.
    if Proxy.inspections_sent != 3:
        raise SystemExit(f"The phone needed {Proxy.inspections_sent} attempts instead of 3")
    # The app looks for unsent work when it opens, and must not find any.
    open_app()
    find("^Signed and sent")
    find("^Back to the first screen$")
    time.sleep(5)

    driver = Api(DRIVER_EMAIL).user_id
    expected, found = expected_records(tags), server_records(admin, known)
    problems = compare(expected, found, driver)
    if problems or Proxy.inspections_sent != 3:
        raise SystemExit("\n".join(["The server does not have what the driver signed:", *problems]))
    check_comparison(expected, found, driver)
    print("The server has both inspections once, as the driver entered them, although the first answer was lost")


if __name__ == "__main__":
    dana = add_sample_fleet()
    shorten_templates(dana)
    run(lambda: test(dana))
