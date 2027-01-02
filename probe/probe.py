# Temporary, for issue #108.
import sys, time, collections
sys.path.insert(0, "scripts")
import test_android as t
from emulator import adb, find, label, open_app, run, screen, scroll_to, sign_in, tap, connected
from kilroy_api import ADMIN_EMAIL

t.VEHICLES = 20
big = False
def change(size=True, dark=True):
    global big
    big = not big
    if size: adb("shell", "settings", "put", "system", "font_scale", "2.0" if big else "1.0")
    if dark: adb("shell", "cmd", "uimode", "night", "yes" if big else "no")

def to_zone():
    tap(find("^Continue Pre-trip: T-0$")); tap(find("^Front, Not done$")); find("Not scanned: The tag is missing|^Can't scan$")
    time.sleep(1)

def where():
    return "home" if label(find("^Front$|^Start an inspection$")) != "Front" else "zone"

def test():
    sign_in(ADMIN_EMAIL)
    find("^20 vehicles are on this phone", wait=60)
    connected(False)
    tap(find("^Start an inspection$")); tap(find("^T-0, ")); tap(find("^Start Pre-trip$")); tap(find("^Start the inspection$"))
    tap(find("^Front, Not done$")); find("^Can't scan$"); time.sleep(1)
    counts = collections.Counter(); shown = collections.Counter()
    kinds = [("both", d / 10) for d in range(3, 13)] + [("stay", 0)]
    averted = 0
    end = time.time() + 15 * 60
    while time.time() < end:
        for kind, delay in kinds:
            adb("logcat", "-c")
            if kind != "none": change(kind != "dark", kind != "size")
            time.sleep(delay)
            if kind != "stay": open_app()
            else: time.sleep(6)
            time.sleep(1)
            try: got = where()
            except SystemExit: got = "other"
            averted += 'NOT SAVED' in adb('logcat', '-d', '-s', 'ReactNativeJS:*')
            counts[kind, delay, got] += 1; shown[kind, delay, got] += 1
            if got != "zone" or shown[kind, delay, got] <= 2:
                print("==", kind, delay, got, flush=True)
                print(adb("logcat", "-d", "-v", "time", "-s", "ReactNativeJS:*", "ActivityTaskManager:I", "ActivityManager:I"), flush=True)
            if got == "other": open_app(); got = where()
            if got == "home": to_zone()
    print('COUNT rounds where the early save was skipped', averted, flush=True)
    for key, n in sorted(counts.items(), key=str): print("COUNT", *key, n, flush=True)

t.add_fleet()
run(test)
