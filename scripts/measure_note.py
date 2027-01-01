# SPDX-License-Identifier: AGPL-3.0-or-later
"""Temporary, for issue 122: compares how far the old and the new way to save a note fall behind the typing."""
import re
import statistics
import subprocess
import time

from emulator import adb, connected, find, label, open_app, run, screen, scroll_to, sign_in, tap
from kilroy_api import Api
from seed import DRIVER_EMAIL, add_sample_fleet
from test_walkaround import TRACTOR, choose, exactly, scan, shorten_templates, tag_texts

PART = "Engine compartment and leaks"


def field():
    scroll_to(exactly(f"What is wrong with {PART}?"))
    return next(node for node in screen() if (node.get("class") or "").endswith("EditText"))


def clear() -> None:
    tap(field())
    time.sleep(1)
    adb("shell", "input", "keyevent", *["67"] * 30)
    adb("shell", "input", "keyevent", *["112"] * 30)
    time.sleep(6)


def round_(note: str, stop: bool) -> dict:
    clear()
    adb("logcat", "-c")
    out = adb("shell", f"date +%s%3N; input text {note.replace(' ', '%s')}; date +%s%3N")
    begin, end = map(int, out.split())
    time.sleep(1)
    if stop:
        open_app()
        got = label(field())
        return {"stop": True, "lost": len(note) - len(got), "saved": got}
    time.sleep(12)
    log = adb("logcat", "-d", "-s", "ReactNativeJS:*")
    events = [(k, int(t), int(n)) for k, t, n in re.findall(r"KN (typed|saving|saved) (\d+) (\d+)", log)]
    parts = [tuple(map(int, p)) for p in re.findall(r"KN parts (\d+) (\d+) (\d+)", log)]
    typed = [t for k, t, _ in events if k == "typed"]
    saved = [(t, n) for k, t, n in events if k == "saved"]
    kept = max([n for t, n in saved if t <= end + 1000], default=0)
    return {
        "stop": False, "input_ms": end - begin, "typed": len(typed), "typing_ms": typed[-1] - typed[0],
        "last_typed_after_input": typed[-1] - end, "saves": len(saved), "last_saved_after_last_typed": saved[-1][0] - typed[-1],
        "letters_unsaved_1s_after_input": len(note) - kept,
        "connect/transaction/close_ms": [statistics.median(x) for x in zip(*parts)] if parts else None,
    }


def measure(admin: Api) -> None:
    tags = tag_texts(admin)
    sign_in(DRIVER_EMAIL)
    find("vehicles are on this phone")
    connected(False)
    open_app()
    tap(find("^Start an inspection$"))
    tap(find("^Scan a tag on the vehicle$"))
    scan(tags[TRACTOR, "Front"])
    tap(scroll_to("^Start Pre-trip$"))
    tap(scroll_to("^Start the inspection$"))
    tap(find("^Front, Not done$"))
    choose(PART, "Defect")
    print("cores", adb("shell", "nproc").strip(), flush=True)
    for busy in (0, 4):
        load = [subprocess.Popen(["adb", "shell", "timeout 400 sh -c 'while :; do :; done'"]) for _ in range(busy)]
        for stop in (False, False, True, True):
            for way, note in (("old", "Oil leak below the engine"), ("new", "New leak below the engine")):
                try:
                    print(f"RESULT busy={busy} {way}", round_(note, stop), flush=True)
                except (Exception, SystemExit) as error:
                    print(f"RESULT busy={busy} {way} failed: {error!r}", flush=True)
        for process in load:
            process.terminate()


if __name__ == "__main__":
    dana = add_sample_fleet()
    shorten_templates(dana)
    run(lambda: measure(dana))
