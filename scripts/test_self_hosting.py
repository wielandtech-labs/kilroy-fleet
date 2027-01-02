#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Runs the commands in docs/SELF_HOSTING.md on this computer, and checks that no record gets lost.

`restore` installs this version, adds the sample fleet, backs it up, destroys the server, restores the
backup and compares. `upgrade` installs the previous release first, and compares after the upgrade.

It needs Docker, and ports 80 and 443. The containers must be able to reach ports 2525 and 2526 of this
computer, where the test gets the emails and the sign of life. It deletes the containers and volumes of the Compose project
"kilroy", so it refuses to start if there are any. DOCKER_BUILD_FLAGS can hold options for the build.
"""

import email.message
import email.policy
import hashlib
import http.server
import io
import json
import os
import re
import shlex
import socketserver
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
GUIDE = ROOT / "docs/SELF_HOSTING.md"
IMAGE = "ghcr.io/wielandtech-labs/kilroy-fleet"
OLD, NEW = "0.0.1-test", "0.0.2-test"
FILES = ("compose.yaml", "backup.sh", "alerts.yaml", "alertmanager.sh")  # what the guide downloads
PHOTO = ROOT / "server/internal/photos/testdata/gps.jpg"


def run(*command: str, **options) -> str:
    """Returns what the command prints. Its errors go to the log."""
    result = subprocess.run(command, stdout=subprocess.PIPE, text=True, **options)
    if result.returncode != 0:
        raise SystemExit(f"{shlex.join(command)} failed with status {result.returncode}:\n{result.stdout}")
    return result.stdout


def guide_blocks() -> dict[str, list[str]]:
    """The shell commands of the guide by name. Each block must say whether it is tested."""
    text = GUIDE.read_text()
    blocks: dict[str, list[str]] = {}
    marked = re.findall(r"^( *)<!-- (test|not tested): (.+?) -->\n\1```sh\n(.*?)^\1```$", text, re.M | re.S)
    if len(marked) != len(re.findall(r"^ *```sh$", text, re.M)):
        raise SystemExit(f"{GUIDE}: a block of commands does not say whether it is tested")
    for indent, kind, name, code in marked:
        if kind == "test":
            blocks.setdefault(name, []).append(re.sub(f"^{indent}", "", code, flags=re.M))
    return blocks


class Installation:
    """A server that is installed and used with the guide's own commands."""

    def __init__(self, folder: Path, versions: dict[str, str], sources: dict[str, Path]) -> None:
        self.folder = folder
        self.blocks = guide_blocks()
        self.used: set[str] = set()
        # What the guide says, and what stands for it here. Nothing else in the commands changes.
        self.replacements = {"kilroy.example.com": "localhost"}
        for number, version in versions.items():
            self.replacements[f"https://raw.githubusercontent.com/wielandtech-labs/kilroy-fleet/v{number}/deploy/"] = f"file://{sources[number]}/"
            self.replacements[number] = version

    def follow(self, name: str, **replacements: str) -> str:
        """Runs the blocks with this name, in one shell each. Returns what they print."""
        self.used.add(name)
        output = ""
        for code in self.blocks[name]:
            for old, new in {**self.replacements, **replacements}.items():
                code = code.replace(old, new)
            inside = self.folder / "kilroy"
            print(f"--- {name}\n{code}", end="", flush=True)
            output += run("sh", "-eu", "-c", code, cwd=inside if inside.exists() else self.folder)
        return output

    def compose(self, *arguments: str) -> str:
        return run("docker", "compose", *arguments, cwd=self.folder / "kilroy")

    def check_users(self, count: int) -> None:
        """No process in any container belongs to root, and none was started that way."""
        containers = self.compose("ps", "--all", "--quiet").split()
        if len(containers) != count:
            raise SystemExit(f"{len(containers)} containers instead of {count}")
        for container in containers:
            name, user, running = run("docker", "inspect", "--format", "{{.Name}} {{.Config.User}} {{.State.Running}}", container).split(" ")
            uids = run("docker", "top", container, "-eo", "uid,pid").split()[2::2] if running.strip() == "true" else []
            if user in ("", "0", "root") or "0" in uids:
                raise SystemExit(f"{name} runs as root: user {user!r}, processes of {uids}")
        print("No container runs as root", flush=True)

    def trust(self) -> None:
        """Makes this script trust the certificate that the proxy made for localhost."""
        certificate = self.compose("exec", "-T", "proxy", "cat", "/var/tmp/data/caddy/pki/authorities/local/root.crt")
        file = self.folder / "root.crt"
        file.write_text(certificate)
        os.environ["SSL_CERT_FILE"] = str(file)

    def add_sample_data(self) -> dict[str, str]:
        """Returns the photos that it added, by ID, with the hashes of what the server gives back."""
        import seed
        from kilroy_api import Api

        seed.add_sample_fleet()
        driver, content, photos = Api(seed.DRIVER_EMAIL), PHOTO.read_bytes(), {}
        for _ in range(3):
            photo = seed.new_id()
            driver.call("PUT", f"/photos/{photo}?sha256={hashlib.sha256(content).hexdigest()}", content, "image/jpeg")
            photos[photo] = hashlib.sha256(driver.call("GET", f"/photos/{photo}")).hexdigest()
        return photos

    def records(self, photos: dict[str, str]) -> dict[str, object]:
        """What the API answers for everything that was recorded."""
        from kilroy_api import ADMIN_EMAIL, Api

        api = Api(ADMIN_EMAIL)
        found: dict[str, object] = {}
        for path in ("/users", "/sites", "/vehicle-types", "/vehicles", "/template-drafts", "/template-versions", "/tags",
                     "/tag-assignments", "/schedules", "/inspections", "/defects"):
            found[path] = {item.get("id", str(index)): item for index, item in enumerate(api.everything(path))}
        for path in ("/inspections", "/defects", "/template-versions"):
            for item in list(found[path]):
                found[f"{path}/{item}"] = api.call("GET", f"{path}/{item}")
        for photo in photos:
            found[f"photo {photo}"] = hashlib.sha256(api.call("GET", f"/photos/{photo}")).hexdigest()
        if not found["/inspections"] or not found["/defects"] or not found["/tags"]:
            raise SystemExit("The sample data is not there")
        return found

    def fingerprint(self) -> dict[str, str]:
        """The number and hash of the rows of each table, apart from what a restore changes on purpose."""
        def query(sql: str) -> list[list[str]]:
            answer = self.compose("exec", "-T", "postgres", "psql", "--username=kilroy", "--no-align", "--tuples-only", "--command", sql)
            return [line.split("|") for line in answer.splitlines()]

        skipped = {"sessions", "password_resets"}
        tables = [name for [name] in query("SELECT tablename FROM pg_tables WHERE schemaname = 'public' ORDER BY 1")
                  if name not in skipped and not name.startswith("river_")]
        if len(tables) < 30:
            raise SystemExit(f"Only {len(tables)} tables")
        parts = [
            f"SELECT '{name}', count(*), md5(string_agg(row::text, '' ORDER BY row::text)) "
            f"FROM (SELECT to_jsonb(t) - 'sync_epoch' - 'restored_backup_at' AS row FROM {name} t) rows WHERE NOT coalesce(row ->> 'action' LIKE 'backup.%', false)"
            for name in tables
        ]
        return {name: f"{count} rows, {digest}" for name, count, digest in query(" UNION ALL ".join(parts))}


def compare(before: object, after: object, exact: bool, where: str = "") -> list[str]:
    """The differences. An upgrade may add fields, unless the comparison is exact."""
    if isinstance(before, dict) and isinstance(after, dict):
        names = before.keys() | after.keys() if exact else before.keys()
        return [line for name in sorted(names) for line in (
            compare(before[name], after[name], exact, f"{where} {name}") if name in before and name in after
            else [f"{where} {name}: {'is new' if name in after else 'is gone'}"])]
    if isinstance(before, list) and isinstance(after, list) and len(before) == len(after):
        return [line for index, pair in enumerate(zip(before, after)) for line in compare(*pair, exact, f"{where} [{index}]")]
    return [] if before == after else [f"{where}: {json.dumps(before)} became {json.dumps(after)}"]


def must_match(before: dict, after: dict, exact: bool, what: str) -> None:
    if differences := compare(before, after, exact):
        raise SystemExit(f"{what} differ:\n" + "\n".join(differences[:40]))
    print(f"{what}: {len(before)} compared, no difference", flush=True)


def install(server: Installation) -> dict[str, str]:
    output = server.follow("install")
    server.check_users(4)
    server.trust()
    os.environ["KILROY_SERVER_URL"] = "https://localhost"
    os.environ["KILROY_RESET_LINK"] = next(line for line in output.splitlines() if line.startswith("https://"))
    return server.add_sample_data()


class Receiver:
    """Stands for the mail server of the operator, and for the service that waits for a sign of life."""

    MAIL_PORT, HEARTBEAT_PORT = 2525, 2526

    def __init__(self) -> None:
        receiver = self
        self.emails: list[email.message.EmailMessage] = []
        self.signs_of_life = 0

        class Mail(socketserver.StreamRequestHandler):
            def handle(self) -> None:
                self.wfile.write(b"220 test\r\n")
                while line := self.rfile.readline():
                    command = line.split(b":")[0].strip().upper()
                    if command == b"DATA":
                        self.wfile.write(b"354 go on\r\n")
                        lines = iter(self.rfile.readline, b".\r\n")
                        receiver.emails.append(email.message_from_bytes(b"".join(lines), policy=email.policy.default))
                    self.wfile.write(b"221 bye\r\n" if command == b"QUIT" else b"250 ok\r\n")
                    if command == b"QUIT":
                        return

        class Heartbeat(http.server.BaseHTTPRequestHandler):
            def do_POST(self) -> None:
                self.rfile.read(int(self.headers["Content-Length"]))
                receiver.signs_of_life += self.path == "/sign-of-life"
                self.send_response(200)
                self.end_headers()

            def log_message(self, *_: object) -> None:
                pass

        socketserver.ThreadingTCPServer.allow_reuse_address = True
        for port, handler in ((self.MAIL_PORT, Mail), (self.HEARTBEAT_PORT, Heartbeat)):
            listener = socketserver.ThreadingTCPServer(("0.0.0.0", port), handler)
            listener.daemon_threads = True
            threading.Thread(target=listener.serve_forever, daemon=True).start()

    def settings(self, address: str) -> str:
        return (f"KILROY_SMTP_ADDR={address}:{self.MAIL_PORT}\nKILROY_SMTP_FROM=Kilroy Fleet <kilroy@example.com>\n"
                f"KILROY_SMTP_SECURITY=none\nKILROY_HEARTBEAT_URL=http://{address}:{self.HEARTBEAT_PORT}/sign-of-life\n")

    def wait_for_email(self, subject: str) -> str:
        """Returns the text of the email with this in its subject."""
        for _ in range(180):
            for message in self.emails:
                if subject in message["Subject"]:
                    if message["To"] != "dana@example.com":
                        raise SystemExit(f"The alert went to {message['To']}")
                    content = message.get_body(("plain",)).get_content()
                    print(f"--- {message['Subject']}\n{content}", flush=True)
                    return content
            time.sleep(1)
        raise SystemExit(f"No email about {subject!r}, only {[message['Subject'] for message in self.emails]}")


def check_alerts(server: Installation) -> None:
    """A test alert, a real one and a sign of life arrive, and nobody outside can reach the new containers."""
    receiver = Receiver()
    [front] = json.loads(run("docker", "network", "inspect", "kilroy_front"))
    with (server.folder / "kilroy/.env").open("a") as settings:
        settings.write(receiver.settings(front["IPAM"]["Config"][0]["Gateway"]))
    server.follow("monitoring")
    server.check_users(6)
    for name in ("prometheus", "alertmanager"):
        if published := server.compose("ps", "--format", "{{.Ports}}", name).strip():
            if "->" in published:
                raise SystemExit(f"{name} can be reached from outside: {published}")
    server.follow("test-alert")
    receiver.wait_for_email("This is only a test")
    # No backup was made yet, and the email says what to do.
    if "Run backup.sh" not in receiver.wait_for_email("There is no recent backup"):
        raise SystemExit("The email does not say what to do")
    for _ in range(60):
        if receiver.signs_of_life:
            break
        time.sleep(1)
    else:
        raise SystemExit("There was no sign of life")
    if others := [subject for message in receiver.emails if "only a test" not in (subject := message["Subject"]) and "recent backup" not in subject]:
        raise SystemExit(f"Alerts without a reason: {others}")
    print("The alerts and a sign of life arrived", flush=True)


def version_that_runs() -> str:
    from kilroy_api import Api

    return Api().call("GET", "/meta")["server_version"]


def backup_time(metrics: str) -> float:
    return float(re.search(r"^kilroy_backup_last_saved_timestamp_seconds (.+)$", metrics, re.M)[1])


def test_restore(folder: Path) -> None:
    build(ROOT, NEW)
    server = Installation(folder, {"0.1.0": NEW}, {"0.1.0": ROOT / "deploy"})
    home = folder / "kilroy"
    photos = install(server)
    records = server.records(photos)
    check_alerts(server)

    # The server works in the background, so a backup counts if nothing changed around it.
    for _ in range(10):
        before = server.fingerprint()
        backup = server.follow("backup").strip()
        if server.fingerprint() == before:
            break
        time.sleep(2)
    else:
        raise SystemExit("The database never stood still")
    if (home / backup).stat().st_mode & 0o077:
        raise SystemExit("Others can read the backup")
    settings = (home / ".env").read_text()
    key = re.search(r"^KILROY_TAG_KEYS=(.+)$", settings, re.M)[1]

    # The master key is only in a backup whose owner asked for it.
    time.sleep(1)  # the time is the name of the file
    with_keys = server.follow("backup-with-keys").strip()
    for name, expected in ((backup, False), (with_keys, True)):
        with tarfile.open(home / name) as file:
            if ("tag-keys" in file.getnames()) != expected:
                raise SystemExit(f"{name}: the master key is {'missing' if expected else 'in it'}")
    example = "backups/kilroy-2026-12-30T031500Z.tar"
    if server.follow("read-keys", **{example: with_keys}).strip() != key:
        raise SystemExit("The master key in the backup is another one")
    server.follow("count-keys")
    metrics = server.follow("metrics")
    saved = backup_time(metrics)
    if abs(time.time() - saved) > 120:
        raise SystemExit(f"The metrics say that the last backup was saved at {saved}")
    for folder in ("photos", "temporary"):
        if f'kilroy_disk_free_bytes{{folder="{folder}"}}' not in metrics:
            raise SystemExit(f"The metrics lack the disk of {folder}")

    # A file that cannot be written is no backup, even if the server has sent all of it.
    time.sleep(1)
    command = "docker compose exec -T server kilroy backup --file - >/dev/full"
    if subprocess.run(["sh", "-c", command], cwd=home, capture_output=True).returncode == 0:
        raise SystemExit("A backup worked on a full disk")
    if backup_time(server.follow("metrics")) != saved:
        raise SystemExit("A backup counts that was never saved")

    print("--- the server is lost, apart from .env and the backup", flush=True)
    content = (home / backup).read_bytes()
    server.compose("down", "--volumes")
    run("rm", "-r", str(home))
    if run("docker", "volume", "ls", "--quiet", "--filter", "label=com.docker.compose.project=kilroy"):
        raise SystemExit("There are volumes left")
    (home / "backups").mkdir(parents=True)
    run("cp", *(str(ROOT / "deploy" / name) for name in FILES), str(home))
    (home / ".env").write_text(settings)
    (home / backup).write_bytes(content)

    # The mistake that the guide mentions: a server that was started first.
    server.follow("restore-start")
    restore = "server restore --file -".split()
    refused = subprocess.run(["docker", "compose", "run", "--rm", "--no-deps", "-T", *restore], cwd=home, input=content, capture_output=True)
    if refused.returncode == 0 or b"not empty" not in refused.stderr:
        raise SystemExit(f"A restore over another database: {refused}")
    server.follow("start-over")

    print(server.follow("restore", **{example: backup}))
    must_match(before, server.fingerprint(), True, "Tables of the restored database")
    server.follow("restore-start")
    server.trust()
    must_match(records, server.records(photos), True, "Records from the restored server")
    if left := server.blocks.keys() - server.used - {"upgrade"}:
        raise SystemExit(f"The guide has commands that were not run: {left}")


def test_upgrade(folder: Path) -> None:
    source = folder / "previous"
    source.mkdir()
    previous = previous_version()
    archive = subprocess.run(["git", "archive", previous], cwd=ROOT, stdout=subprocess.PIPE, check=True).stdout
    with tarfile.open(fileobj=io.BytesIO(archive)) as files:
        files.extractall(source, filter="data")
    if not (source / "deploy/Dockerfile").exists():
        # From before there was an image. Its server is the old one all the same.
        run("cp", *(str(ROOT / "deploy" / name) for name in ("Dockerfile", *FILES)), str(source / "deploy"))
        run("cp", str(ROOT / ".dockerignore"), str(source))
        can_back_up = False
    else:
        can_back_up = True
    if not (source / "deploy/alerts.yaml").exists():
        # From before the alerts, which the guide of today gets too.
        run("cp", *(str(ROOT / "deploy" / name) for name in ("alerts.yaml", "alertmanager.sh")), str(source / "deploy"))
    build(source, OLD)
    build(ROOT, NEW)
    server = Installation(folder, {"0.1.0": OLD, "0.2.0": NEW}, {"0.1.0": source / "deploy", "0.2.0": ROOT / "deploy"})
    photos = install(server)
    if version_that_runs() != OLD:
        raise SystemExit("This is not the previous version")
    records = server.records(photos)
    # A server without `kilroy backup` cannot do the first step.
    server.follow("upgrade", **({} if can_back_up else {"./backup.sh\n": ""}))
    if version_that_runs() != NEW:
        raise SystemExit("The old version still runs")
    server.check_users(4)
    must_match(records, server.records(photos), False, "Records after the upgrade")


def previous_version() -> str:
    """The latest release before this commit, or the commit before it until there is one."""
    tags = run("git", "tag", "--list", "v*", "--sort=-version:refname", "--merged", "HEAD", "--no-contains", "HEAD", cwd=ROOT).split()
    previous = next((tag for tag in tags if re.fullmatch(r"v\d+\.\d+\.\d+", tag)), "HEAD^1")
    print(f"The previous version is {previous}: {run('git', 'log', '-1', '--format=%h %s', previous, cwd=ROOT)}", flush=True)
    return previous


def build(source: Path, version: str) -> None:
    print(f"--- build {version}", flush=True)
    run("docker", "build", "--quiet", *shlex.split(os.environ.get("DOCKER_BUILD_FLAGS", "")), "--file", str(source / "deploy/Dockerfile"),
        "--build-arg", f"VERSION={version}", "--tag", f"{IMAGE}:{version}", str(source))


def main() -> None:
    tests = {"restore": test_restore, "upgrade": test_upgrade}
    if len(sys.argv) != 2 or sys.argv[1] not in tests:
        raise SystemExit(f"usage: test_self_hosting.py {'|'.join(tests)}")
    label = "label=com.docker.compose.project=kilroy"
    if run("docker", "ps", "--all", "--quiet", "--filter", label) or run("docker", "volume", "ls", "--quiet", "--filter", label):
        raise SystemExit("This computer already has a Compose project named kilroy, which this test would delete")
    with tempfile.TemporaryDirectory(prefix="kilroy-test-") as name:
        folder = Path(name)
        done = False
        try:
            tests[sys.argv[1]](folder)
            done = True
        finally:
            if (folder / "kilroy/.env").exists():
                if not done:
                    subprocess.run(["docker", "compose", "logs", "--tail", "40"], cwd=folder / "kilroy", stdout=sys.stderr)
                subprocess.run(["docker", "compose", "down", "--volumes"], cwd=folder / "kilroy", capture_output=True)
    print(f"The {sys.argv[1]} test passed")


if __name__ == "__main__":
    main()
