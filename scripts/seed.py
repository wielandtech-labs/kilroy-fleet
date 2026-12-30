#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Adds a sample fleet to a new server: people, sites, vehicles with tags, inspections, defects and a hold.

`make seed` runs it for development. The end-to-end test of a walkaround starts with the same fleet.
"""

import csv
import io
import os
import time
import urllib.parse
import uuid
from datetime import UTC, datetime

from kilroy_api import ADMIN_EMAIL, PASSWORD, SERVER, Api, choose_password, first_admin, publish_all_drafts, tag_zones

PEOPLE = [
    ("Morgan Ellis", "morgan@example.com", ["manager"], []),
    ("Alex Novak", "alex@example.com", ["mechanic"], ["certify_repairs"]),
    ("Jamie Park", "jamie@example.com", ["mechanic"], []),
    ("Sam Ortiz", "sam@example.com", ["driver"], []),
    ("Robin Clarke", "robin@example.com", ["driver"], []),
    ("Taylor Brooks", "taylor@example.com", ["driver"], []),
]
DRIVER_EMAIL = "sam@example.com"
SITES = [("Chicago yard", "America/Chicago"), ("Denver terminal", "America/Denver")]
WEEKDAYS = ["monday", "tuesday", "wednesday", "thursday", "friday"]
STATEMENT = "I did this pre-trip inspection of {}. The answers, defects and notes in it are what I found."


def vehicles() -> list[dict]:
    """The rows of the CSV import. The serial numbers are made up, and no VIN looks like a real one."""
    fleet = [("Tractor", f"T-{number}") for number in range(101, 109)]
    fleet += [("Trailer", f"TR-{number}") for number in range(201, 213)]
    fleet += [("Straight truck", f"S-{number}") for number in range(301, 305)]
    fleet += [("Bus", f"B-{number}") for number in range(401, 403)]
    return [
        {
            "unit_number": unit, "type": kind, "site": SITES[index % 2][0], "vin": "", "serial_number": f"SAMPLE-{unit}",
            "plate": f"SMP {1000 + index}", "meter_unit": "mi",
        }
        for index, (kind, unit) in enumerate(fleet)
    ]


# These stay without tags, so that the list of missing tags is not empty.
UNTAGGED = {"TR-212", "S-304"}

# Who inspects which vehicles together, and the problems that they find: the unit, a component without a
# photo, and the note. The others have no inspection yet. The end-to-end test uses T-101 and TR-201.
WALKAROUNDS = [
    ("sam@example.com", ["T-102", "TR-202"], {("T-102", "Headlights and front signals"): "The left low beam is out"}),
    ("robin@example.com", ["T-103", "TR-203"], {("TR-203", "Mud flaps"): "The right mud flap is torn"}),
    ("robin@example.com", ["T-104"], {("T-104", "Wipers and washers"): "The washers do not spray"}),
    ("taylor@example.com", ["T-105", "TR-205"], {}),
    ("taylor@example.com", ["S-301"], {("S-301", "Horn"): "The horn sticks now and then"}),
]


def new_id() -> str:
    """A UUIDv7, as the driver app makes them."""
    value = (int(time.time() * 1000) << 80) | (0x7 << 76) | (int.from_bytes(os.urandom(10)) & ~(0xF << 76))
    return str(uuid.UUID(int=(value & ~(0x3 << 62)) | (0x2 << 62)))


def now() -> str:
    return datetime.now(UTC).isoformat()


def tag_address(meta: dict, tag: dict) -> str:
    """The text in the QR code of a tag."""
    return f"{meta['public_url']}/t/{tag['public_id']}"


def add_people(admin: Api) -> None:
    for name, email, roles, permissions in PEOPLE:
        user = admin.call("POST", "/users", {"name": name, "email": email, "roles": roles, "permissions": permissions})
        choose_password(admin.call("POST", f"/users/{user['id']}/password-reset")["url"])


def add_vehicles(admin: Api) -> dict[str, dict]:
    """Adds the sites with their schedules, and the vehicles with their tags. Returns the vehicles by unit number."""
    for name, time_zone in SITES:
        site = admin.call("POST", "/sites", {"name": name, "time_zone": time_zone})
        admin.call("PUT", f"/sites/{site['id']}/schedule", {"weekdays": WEEKDAYS, "inspections": [
            {"inspection_type": "pre_trip", "deadline": "08:00", "grace_minutes": 60},
            {"inspection_type": "post_trip", "deadline": "19:00", "grace_minutes": 120},
        ]})
    rows = vehicles()
    table = io.StringIO()
    writer = csv.DictWriter(table, rows[0].keys())
    writer.writeheader()
    writer.writerows(rows)
    admin.call("POST", "/vehicles/import", table.getvalue(), "text/csv")

    added = {vehicle["unit_number"]: vehicle for vehicle in admin.everything("/vehicles")}
    untagged = {added[unit]["id"] for unit in UNTAGGED}
    tag_zones(admin, [
        {"vehicle_id": vehicle["vehicle_id"], "zone_id": zone["zone_id"]}
        for vehicle in admin.everything("/vehicle-zones") if vehicle["vehicle_id"] not in untagged
        for zone in vehicle["zones"]
    ])
    return added


def add_inspections(admin: Api, fleet: dict[str, dict]) -> None:
    """Submits the walkarounds as the phones of their drivers would."""
    meta = admin.call("GET", "/meta")
    zones = {vehicle["vehicle_id"]: vehicle["zones"] for vehicle in admin.everything("/vehicle-zones")}
    checklists = {
        version["vehicle_type_id"]: admin.call("GET", f"/template-versions/{version['id']}")
        for version in admin.everything("/template-versions") if version["inspection_type"] == "pre_trip"
    }
    for email, units, problems in WALKAROUNDS:
        driver, walkaround = Api(email), new_id()
        left = dict(problems)
        for unit in units:
            vehicle = fleet[unit]
            checklist = checklists[vehicle["type_id"]]
            answers = []
            for component in (component for zone in checklist["zones"] for component in zone["components"]):
                answer = {"id": new_id(), "component_id": component["id"], "result": "ok"}
                note = left.pop((unit, component["name"]), None)
                if note is not None:
                    answer |= {"result": "defect", "defect": {"id": new_id(), "note": note, "photo_ids": []}}
                answers.append(answer)
            tags = {zone["zone_id"]: zone["tag"] for zone in zones[vehicle["id"]]}
            scans = [
                {"id": new_id(), "zone_id": zone["id"], "method": "qr", "raw": tag_address(meta, tags[zone["id"]]),
                 "phone_time": now(), "photo_ids": []}
                for zone in checklist["zones"]
            ]
            record = {
                "id": new_id(), "walkaround_id": walkaround, "vehicle_id": vehicle["id"],
                "template_version_id": checklist["id"], "scans": scans, "answers": answers,
                "signature": {
                    "id": new_id(), "signer_id": driver.user_id, "signed_at": now(),
                    "statement": STATEMENT.format(", ".join(units)),
                },
            }
            driver.call("PUT", f"/inspections/{record['id']}", {"record": record, "phone_time_at_sync": now()})
        if left:
            raise SystemExit(f"The checklists have no such component: {list(left)}")


def add_repairs(fleet: dict[str, dict]) -> None:
    """One defect is being repaired, one is certified, and the others are open. A manager holds one vehicle."""
    mechanic = Api("alex@example.com")
    defects = {defect["vehicle_id"]: defect for defect in mechanic.everything("/defects")}
    started = defects[fleet["T-102"]["id"]]
    mechanic.call("POST", f"/defects/{started['id']}/status", {"revision": started["revision"], "status": "in_progress"})
    repaired = defects[fleet["T-104"]["id"]]
    statements = mechanic.call("GET", "/certification-statements")["statements"]
    mechanic.call("POST", f"/defects/{repaired['id']}/certifications", {
        "revision": repaired["revision"], "kind": "repaired",
        "statement_version": next(statement["version"] for statement in statements if statement["kind"] == "repaired"),
    })
    Api("morgan@example.com").call("POST", f"/vehicles/{fleet['T-108']['id']}/holds", {"reason": "Waiting for its annual inspection"})


def add_sample_fleet() -> Api:
    """Returns the API as the admin."""
    admin = first_admin()
    publish_all_drafts(admin)
    add_people(admin)
    fleet = add_vehicles(admin)
    add_inspections(admin, fleet)
    add_repairs(fleet)
    return admin


if __name__ == "__main__":
    add_sample_fleet()
    print(f"Added {len(vehicles())} vehicles to the server at {urllib.parse.urlunsplit(SERVER)}")
    print(f"Everyone has the password {PASSWORD}:")
    for name, email, roles in [("Dana Reyes", ADMIN_EMAIL, ["admin"]), *(person[:3] for person in PEOPLE)]:
        print(f"  {email:<20} {name}, {roles[0]}")
