# SPDX-License-Identifier: AGPL-3.0-or-later
"""The server's API, for scripts that set up a fleet or check what the server has."""

import concurrent.futures
import http.client
import json
import os
import time
import urllib.parse

# The server that the scripts talk to, and the first admin that they expect there.
SERVER = urllib.parse.urlsplit(os.environ.get("KILROY_SERVER_URL") or "http://" + os.environ.get("KILROY_LISTEN_ADDR", "127.0.0.1:8080"))
CONNECTION = http.client.HTTPSConnection if SERVER.scheme == "https" else http.client.HTTPConnection
ADMIN_EMAIL = "dana@example.com"
# Of every user that the scripts add. It is public, so it is only for tests and development.
PASSWORD = "correct-horse-battery"


class Api:
    """Calls the server as one user. Without an email address it is not signed in."""

    def __init__(self, email: str | None = None) -> None:
        self.headers = {"Content-Type": "application/json"}
        if email is not None:
            session = self.call("POST", "/app-session", {"email": email, "password": PASSWORD, "device_name": "Script"})
            self.headers["Authorization"] = "Bearer " + session["access_token"]
            self.user_id = session["user"]["id"]

    def call(self, method: str, path: str, body: object = None, content_type: str = "application/json"):
        data = body if isinstance(body, str | bytes) else json.dumps(body)
        connection = CONNECTION(SERVER.netloc, timeout=60)
        connection.request(method, "/api/v1" + path, data, {**self.headers, "Content-Type": content_type})
        response = connection.getresponse()
        content = response.read()
        connection.close()
        if response.status >= 300:
            raise SystemExit(f"{method} {path}: {response.status} {content.decode()}")
        if response.getheader("Content-Type", "").startswith("image/"):
            return content
        return json.loads(content) if content else None

    def everything(self, path: str) -> list:
        """All pages of a list."""
        items, cursor = [], ""
        while cursor is not None:
            page = self.call("GET", f"{path}{'&' if '?' in path else '?'}limit=200{cursor and '&cursor=' + cursor}")
            items += page["items"]
            cursor = page["next_cursor"]
        return items


def choose_password(link: str) -> None:
    """Follows a link for choosing a password."""
    token = urllib.parse.urlsplit(link).fragment.removeprefix("token=")
    Api().call("POST", "/password/reset", {"token": token, "new_password": PASSWORD})


def first_admin() -> Api:
    """Waits until the server answers, and signs in as its first admin with KILROY_RESET_LINK."""
    for _ in range(60):
        try:
            Api().call("GET", "/meta")
            break
        except OSError:
            time.sleep(0.5)
    choose_password(os.environ["KILROY_RESET_LINK"])
    return Api(ADMIN_EMAIL)


def publish(api: Api, draft: dict) -> dict:
    """Publishes a draft, whether or not it covers every FMCSA item. Returns the new version."""
    return api.call("POST", f"/template-drafts/{draft['id']}/publish", {
        "revision": draft["revision"],
        "confirmed_uncovered_items": api.call("GET", f"/template-drafts/{draft['id']}/coverage")["uncovered_items"],
    })


def publish_all_drafts(api: Api) -> None:
    for draft in api.everything("/template-drafts"):
        publish(api, draft)


def tag_zones(api: Api, places: list[dict]) -> int:
    """Puts a new tag in each zone. A place has a `vehicle_id` and a `zone_id`. Returns how many there are."""
    tags = []
    while len(tags) < len(places):
        tags += api.call("POST", "/tags", {"count": min(200, len(places) - len(tags))})["items"]
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        for done in [pool.submit(api.call, "POST", f"/tags/{tag['id']}/assign", place) for tag, place in zip(tags, places)]:
            done.result()
    return len(tags)
