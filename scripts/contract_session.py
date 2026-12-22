"""The contract check's API session (scripts/contract-check.sh builds the images, starts the containers and runs this, a
mode at a time). Standard library only.

  hub      runs until it is stopped: a stand-in for the family hub, which both backends ask over HTTP
  first    the same session against each backend, each on its own data folder (the same files of an install from before
           the hub to start with); compares every answer and, after every request, every file of the two folders
  swapped  each backend goes on with the other's folder
  fresh    a first start on empty folders
  link     link_user.py and `fitness link-user` on the same copies of a data folder
  coverage every route and every refusal must have been answered by both

Compared are the status, all headers but IGNORED_HEADERS and the body (JSON by its values in their order, 20 is not 20.0
and 0 is not false); of the data folders the names of all files and folders but *.lock, and every file's text. A time
written during the check is replaced by <time> (its format is what is left to compare).

Not compared, or not exactly:
  - a 422 only by its status and that its detail is a list
  - the content length, transfer encoding (Go sends a longer answer chunked), date and server headers
  - of requests sent together, the order in which their entries are written
The differences the spec lists ("Deliberate differences") are asked for in `deliberate` (those of link-user in
`link`), each with what either backend must answer; one that answers otherwise is a difference. Not asked for: spaces
around the HUB_* settings. Nothing here reads backend/data; all people are invented.
"""

import argparse
import concurrent.futures
import http.client
import http.server
import json
import os
import re
import shutil
import subprocess
import sys
import threading
import time
from datetime import datetime, timedelta
from pathlib import Path
from zoneinfo import ZoneInfo

DIFFERENT = 3  # the exit status when answers differ; 1 is Python's for a crash
ZONE = ZoneInfo("Europe/Zurich")
IGNORED_HEADERS = {"date", "server", "content-length", "transfer-encoding"}
TIME = re.compile(r"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d{6})?")
# When the check began (--since): a later mode reads the times an earlier one wrote
STARTED = datetime.now(ZONE).replace(tzinfo=None)


# --- the stand-in hub --------------------------------------------------------------------------------------------


def people_at_start():
    def person(number, name, theme="aurora", access=True, renew=False, listed=True):
        return {"id": number, "name": name, "theme": theme, "access": access, "renew": renew, "listed": listed}

    return {
        "anna": person(1, "Anna Muster", "light"),
        "juerg": person(2, "Jürg Müller", "pastel"),
        "bea": person(3, "Bea Beispiel", renew=True),
        "noa": person(4, "Noa Ohnezugang", access=False, listed=False),
        "twin": person(5, "Zwilling"),
        "strauss": person(8, "Strauß"),
        # Has access as far as the session says, but the people don't list them
        "geist": person(7, "Gustav Geist", listed=False),
    }


class Hub:
    def __init__(self):
        self.reset()

    def reset(self):
        self.people, self.down, self.delay, self.asked = people_at_start(), False, 0.0, []


def serve_hub(listen):
    state = Hub()

    class Handler(http.server.BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass

        def send(self, status, data):
            body = json.dumps(data).encode()
            self.send_response(status)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def do_POST(self):
            change = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            if change.get("reset"):
                state.reset()
            state.down = change.get("down", state.down)
            state.delay = change.get("delay", state.delay)
            for key, fields in change.get("people", {}).items():
                state.people.setdefault(key, {}).update(fields)
            for key in change.get("drop", []):
                state.people.pop(key, None)
            self.send(200, {})

        def do_GET(self):
            # A token is tok-<person> or tok-<person>.<anything>: another token is another login, not yet kept
            scheme, _, token = self.headers.get("Authorization", "").partition(" ")
            key = token.removeprefix("tok-").split(".")[0] if scheme == "Bearer" and token.startswith("tok-") else None
            caller = state.people.get(key)
            if state.down:
                return self.send(503, {"detail": "down"})

            def shown(p):
                return {"id": p["id"], "name": p["name"], "role": "PARENT", "color": None, "language": "de",
                        "theme": p["theme"]}

            if self.path == "/api/session?app=fitness":
                if caller is None:
                    return self.send(200, {"valid": False, "person": None})
                return self.send(200, {"valid": True, "person": shown(caller), "renew": caller["renew"],
                                       "access": caller["access"]})
            if self.path == "/api/apps/fitness/people":
                time.sleep(state.delay)
                if caller is None:
                    return self.send(401, {})
                if not caller["access"]:
                    return self.send(403, {})
                listed = [p for p in state.people.values() if p["access"] and p["listed"]]
                return self.send(200, [shown(p) for p in sorted(listed, key=lambda p: p["name"].lower())])
            return self.send(404, {})

    host, port = listen.rsplit(":", 1)
    http.server.ThreadingHTTPServer((host, int(port)), Handler).serve_forever()


# --- the two backends --------------------------------------------------------------------------------------------


class Side:
    def __init__(self, name, spec):
        self.name = name
        address, data = spec.split("=", 1)
        self.host, port = address.rsplit(":", 1)
        self.port, self.data = int(port), Path(data)

    def ask(self, method, path, headers=(), body=None):
        connection = http.client.HTTPConnection(self.host, self.port, timeout=30)
        try:
            connection.putrequest(method, path, skip_accept_encoding=True)
            for name, value in headers:
                connection.putheader(name, value)
            if body is not None:
                connection.putheader("Content-Length", str(len(body)))
            connection.endheaders(body)
            response = connection.getresponse()
            found = {}
            for name, value in response.getheaders():
                if name.lower() not in IGNORED_HEADERS:
                    found[name.lower()] = value
            return response.status, found, response.read()
        finally:
            connection.close()


def timeless(text):
    """Times written during this check become <time>, keeping whether they have microseconds."""

    def replace(found):
        moment = datetime.fromisoformat(found[0])
        if STARTED <= moment <= datetime.now(ZONE).replace(tzinfo=None) + timedelta(seconds=5):
            return "<time.ffffff>" if found[1] else "<time>"
        return found[0]

    return TIME.sub(replace, text)


def shown_body(headers, body):
    if headers.get("content-type", "").startswith("application/json") and body:
        return timeless(json.dumps(json.loads(body), ensure_ascii=False))
    return repr(body)


def snapshot(folder):
    """Every file and folder of a data folder but the locks: name -> text (a folder: None)."""
    found = {}
    for path in sorted(folder.rglob("*")):
        name = str(path.relative_to(folder))
        if name.endswith(".lock"):
            continue
        try:
            found[name] = None if path.is_dir() else timeless(path.read_bytes().decode("utf-8", "backslashreplace"))
        except PermissionError:
            found[name] = "<unreadable>"
    return found


class Check:
    def __init__(self, args):
        self.state = Path(args.state)
        self.hub = args.hub
        self.python, self.go = Side("python", args.python), Side("go", args.go)
        self.sides = (self.python, self.go)
        self.mode = args.mode
        self.requests = 0
        self.differences = []
        self.listed = {}
        self.unmet = []
        self.seen = set()  # (backend, route, status, detail)
        self.files_reported = set()

    # --- what the session does ---

    def set_hub(self, **change):
        host, port = self.hub.rsplit(":", 1)
        connection = http.client.HTTPConnection(host, int(port), timeout=10)
        connection.request("POST", "/", json.dumps(change))
        connection.getresponse().read()
        connection.close()

    def differ(self, step, what):
        self.differences.append(f"[{self.mode}] {step}: {what}")

    def note(self, side, method, path, status, headers, body):
        route = path.split("?")[0]
        route = re.sub(r"^/workouts/[^/]+$", "/workouts/{date}", route)
        detail = None
        if headers.get("content-type", "").startswith("application/json") and body:
            value = json.loads(body)
            if isinstance(value, dict) and "detail" in value:
                detail = value["detail"]
                if isinstance(detail, dict):
                    detail = detail.get("code")
                elif isinstance(detail, list):
                    detail = "<list>"
        self.seen.add((side.name, method, route, status, detail))

    def files(self, step):
        python, go = snapshot(self.python.data), snapshot(self.go.data)
        for name in sorted(python.keys() | go.keys()):
            here, there = python.get(name, "<none>"), go.get(name, "<none>")
            if here != there and name not in self.files_reported:
                self.files_reported.add(name)
                self.differ(step, f"file {name}:\n    python {here!r}\n    go     {there!r}")

    def step(self, step, method, path, who=None, headers=(), body=None, want=None, files=True):
        """One request to both. who: a token's name (sent as Bearer). want: the status the session means to get."""
        headers = list(headers)
        if who is not None:
            headers.append(("Authorization", f"Bearer tok-{who}"))
        if body is not None and not isinstance(body, bytes):
            body = json.dumps(body).encode()
        if body is not None and not any(n.lower() == "content-type" for n, _ in headers):
            headers.append(("Content-Type", "application/json"))
        answers = []
        for side in self.sides:
            status, found, raw = side.ask(method, path, headers, body)
            self.note(side, method, path, status, found, raw)
            answers.append((status, found, raw))
        self.requests += 1
        self.compare(step, f"{method} {path}", *answers)
        if want is not None and answers[0][0] != want:
            self.unmet.append(f"[{self.mode}] {step}: meant to get {want}, Python answered {answers[0][0]} "
                              f"{answers[0][2][:200]!r}")
        if files:
            self.files(step)
        return answers

    def compare(self, step, request, python, go):
        (status, headers, body), (go_status, go_headers, go_body) = python, go
        if status == go_status == 500 and body == b"Internal Server Error" \
                and go_body == b'{"detail":"Internal Server Error"}':
            self.listed.setdefault("an unexpected error is a 500 as JSON", set()).add(step)
            return
        if status == go_status == 422:
            for name, raw in (("python", body), ("go", go_body)):
                if not isinstance(json.loads(raw).get("detail"), list):
                    self.differ(step, f"{name}'s 422 detail is no list: {raw[:300]!r}")
            if json.loads(body) != json.loads(go_body):
                self.listed.setdefault("the text inside a 422", set()).add(step)
        elif status != go_status or shown_body(headers, body) != shown_body(go_headers, go_body):
            self.differ(step, f"{request}\n    python {status} {shown_body(headers, body)[:600]}\n"
                              f"    go     {go_status} {shown_body(go_headers, go_body)[:600]}")
            return
        if headers != go_headers:
            self.differ(step, f"{request} headers\n    python {headers}\n    go     {go_headers}")

    def known(self, why, step, method, path, python, go, headers=(), body=None, who=None):
        """A difference the spec lists: what each must answer, as (status, a text the body holds or None)."""
        headers = list(headers)
        if who is not None:
            headers.append(("Authorization", f"Bearer tok-{who}"))
        if body is not None and not any(n.lower() == "content-type" for n, _ in headers):
            headers.append(("Content-Type", "application/json"))
        for side, (status, holds) in zip(self.sides, (python, go)):
            found_status, found, raw = side.ask(method, path, headers, body)
            self.note(side, method, path, found_status, found, raw)
            if found_status != status or (holds is not None and holds.encode() not in raw):
                self.differ(step, f"{side.name} answered {found_status} {raw[:300]!r}, meant: {status} {holds or ''}")
        self.requests += 1
        self.listed.setdefault(why, set()).add(step)

    def both(self, change):
        for side in self.sides:
            change(side.data)

    def together(self, step, requests):
        """The same requests at once to each backend; compares the answers as a whole."""
        answers = []
        for side in self.sides:
            with concurrent.futures.ThreadPoolExecutor(len(requests)) as pool:
                found = list(pool.map(lambda r, side=side: side.ask(*r), requests))
            for (method, path, *_), (status, headers, raw) in zip(requests, found):
                self.note(side, method, path, status, headers, raw)
            answers.append(sorted((status, shown_body(headers, raw)) for status, headers, raw in found))
        self.requests += len(requests)
        if answers[0] != answers[1]:
            self.differ(step, f"together\n    python {answers[0]}\n    go     {answers[1]}")
        return answers


# --- the session -------------------------------------------------------------------------------------------------


def write(path, value):
    """As Python writes the files."""
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(value if isinstance(value, str) else json.dumps(value, indent=2))


def seed(data):
    """An install from before the hub: its people and their days."""
    created = "2025-11-03T18:22:05.123456"

    def old(number, name, **more):
        return {"id": number, "name": name, "created": created, **more}

    write(data / "users.json", {"users": [
        old("user1", "  anna MUSTER ", note="von Hand", zahl=1.5, werte=[1e16, 1e-5, -0.0, 10**20, {}, []]),
        old("user2", "Alter Name"),
        old("user3", "Zwilling"),
        old("user4", "zwilling"),
        old("user5", "JÜRG MÜLLER"),
        old("user6", "STRAUSS"),
        old("hub6", "Jemand Anderes"),
    ]})
    write(data / "workouts" / "user1" / "2025-12-30.json", {
        "date": "2025-12-30", "notiz": "Müde – aber gut 💪", "exercises": [
            {"exercise_id": "pushups", "sets": [{"reps": 12, "weight": None}, {"reps": 9, "weight": None}],
             "timestamp": "2025-12-30T19:00:00", "gefuehl": [1, 2.0, True, None]},
            {"exercise_id": "bicep_curls", "sets": [{"reps": 8, "weight": 12.5}, {"reps": 6, "weight": 14}],
             "timestamp": "2025-12-30T19:05:00.000001"},
        ]})
    write(data / "workouts" / "user1" / "2025-11-04.json", {"date": "2025-11-04", "exercises": [
        {"exercise_id": "gone_exercise", "sets": [{"reps": 3, "weight": 0}, {"reps": 30, "weight": -5.0}],
         "timestamp": "2025-11-04T07:00:00"}]})
    write(data / "workouts" / "user2" / "2025-10-01.json", {"date": "2025-10-01", "exercises": []})


def entry(date="2026-01-15", exercise="pushups", sets=({"reps": 10},)):
    return {"exercise_id": exercise, "sets": list(sets), "date": date}


def session(check):
    swapped = check.mode == "swapped"
    S = check.step
    check.set_hub(reset=True)

    # Without a login
    S("root", "GET", "/", want=200)
    S("health", "GET", "/health", want=200)
    S("hub", "GET", "/hub", want=200)
    S("hub with a login and a query", "GET", "/hub?x=1", who="anna", want=200)
    for path in ("/me", "/exercises", "/records", "/workouts?date_from=2026-01-01&date_to=2026-01-31",
                 "/workouts/2026-01-15", "/workouts"):
        S(f"no login {path}", "GET", path, want=401)
    S("no login POST", "POST", "/workouts", body=entry(), want=401)
    for name, value in (("Basic", "Basic tok-anna"), ("no token", "Bearer "), ("only the scheme", "Bearer"),
                        ("a made-up token", "Bearer nonsense"), ("an unknown person", "Bearer tok-nobody")):
        S(f"401 {name}", "GET", "/me", headers=[("Authorization", value)], want=401)
    for name, value in (("another cookie", "other=tok-anna"), ("empty", "hub_session="), ("made up", "hub_session=x"),
                        ("no =", "hub_session"), ("quoted made up", 'hub_session="a\\054b"')):
        S(f"401 cookie {name}", "GET", "/me", headers=[("Cookie", value)], want=401)
    for name, value in (("non-ASCII token", "Bearer tok-ännä"), ("token with a space", "Bearer a b"),
                        ("a very long token", "Bearer " + "x" * 8000)):
        S(f"401 {name}", "GET", "/me", headers=[("Authorization", value)])
    S("cookie non-ASCII", "GET", "/me", headers=[("Cookie", "hub_session=ännä")])
    S("two Authorization headers", "GET", "/me",
      headers=[("Authorization", "Bearer tok-anna"), ("Authorization", "Bearer x")], want=200)
    S("401 through the tunnel", "GET", "/me", who="anna", headers=[("Cf-Connecting-Ip", "203.0.113.7")], want=401)
    S("401 empty tunnel header", "GET", "/me", who="anna", headers=[("cf-connecting-ip", "")], want=401)

    # The first sync links by name
    S("me anna", "GET", "/me", who="anna", want=200)
    S("me lower-case scheme", "GET", "/me", headers=[("Authorization", "bEaReR   tok-anna  ")], want=200)
    for name, value in (("plain", "hub_session=tok-anna"), ("among others", "a=1; hub_session=tok-anna; b=2"),
                        ("twice, the last counts", "hub_session=x; hub_session=tok-anna"),
                        ("quoted", 'hub_session="tok-anna"'), ("then a bare name", "hub_session=tok-anna; hub_session")):
        S(f"cookie {name}", "GET", "/me", headers=[("Cookie", value)], want=200)
    S("Basic beside the cookie", "GET", "/me", headers=[("Authorization", "Basic x"), ("Cookie", "hub_session=tok-anna")],
      want=200)
    S("Bearer beside a bad cookie", "GET", "/me", who="anna", headers=[("Cookie", "hub_session=x")], want=200)
    S("me juerg", "GET", "/me", who="juerg", want=200)
    S("me strauss", "GET", "/me", who="strauss", want=200)
    S("me twin", "GET", "/me", who="twin", want=200)
    S("renew", "GET", "/me", who="bea", want=200)
    S("renew with the cookie", "GET", "/records", headers=[("Cookie", "hub_session=tok-bea")], want=200)
    S("no renew on a refusal", "GET", "/workouts/nonsense", who="bea", want=400)
    S("no renew on 404", "POST", "/workouts", who="bea", body=entry(exercise="nope"), want=404)
    S("403 no_access", "GET", "/me", who="noa", want=403)
    S("403 no_access POST", "POST", "/workouts", who="noa", body=entry(), want=403)
    S("403 not listed", "GET", "/me", who="geist", want=403)

    # The CSRF header
    cookie = [("Cookie", "hub_session=tok-anna")]
    S("403 csrf", "POST", "/workouts", headers=cookie, body=entry(), want=403)
    S("403 csrf wrong value", "POST", "/workouts", headers=[*cookie, ("X-Requested-With", "hub")], body=entry(),
      want=403)
    S("403 csrf before the hub", "POST", "/workouts", headers=[("Cookie", "hub_session=x")], body=entry(), want=403)
    S("cookie POST with the header", "POST", "/workouts", headers=[*cookie, ("x-requested-with", "fitness")],
      body=entry(), want=200)

    # Exercises: a first one as written, then edited by hand
    S("exercises", "GET", "/exercises", who="anna", want=200)
    exercises = json.loads((check.python.data / "exercises.json").read_text())
    exercises["Geräte 🏋"] = [{"id": "rudern", "name": "Rudern – schräg", "category": "Geräte 🏋",
                              "muscle_groups": ["Rücken"], "gewicht": 2.50, "aktiv": False, "leer": None}]
    exercises["dumbbell"].append({"id": "übung", "name": "Übung \"A\" \\ <b>&</b>\u2028\u007f", "category": "dumbbell",
                                  "muscle_groups": []})
    exercises["leer"] = []
    text = json.dumps(exercises, indent=4, ensure_ascii=False)
    check.both(lambda data: write(data / "exercises.json", text))
    S("exercises edited by hand", "GET", "/exercises", who="anna", want=200)

    # Logging
    day = "2026-02-02" if swapped else "2026-01-15"
    accepted = {
        "whole weight": {"reps": 8, "weight": 20}, "weight 20.0": {"reps": 8, "weight": 20.0},
        "weight fraction": {"reps": 1, "weight": 0.1}, "weight tiny": {"reps": 1, "weight": 1e-7},
        "weight huge": {"reps": 1, "weight": 1e22}, "weight -0.0": {"reps": 1, "weight": -0.0},
        "weight -0": {"reps": 1, "weight": 0}, "weight negative": {"reps": 1, "weight": -12.5},
        "weight long": {"reps": 1, "weight": 2.675000000000000000001}, "reps 0": {"reps": 0},
        "reps negative": {"reps": -3, "weight": None}, "reps 5.0": {"reps": 5.0}, "extra keys": {"reps": 2, "x": [1]},
        "reps big": {"reps": 10 ** 30},
    }
    for name, one in accepted.items():
        S(f"log {name}", "POST", "/workouts", who="anna", body=entry(day, "rudern", [one]), want=200)
    raw = {
        "-0 as text": b'{"exercise_id":"pushups","sets":[{"reps":-0,"weight":-0}],"date":"%s"}',
        "exponent": b'{"exercise_id":"pushups","sets":[{"reps":1e2,"weight":2E1}],"date":"%s"}',
        "repeated key": b'{"exercise_id":"nope","exercise_id":"pushups","sets":[],"date":"%s"}',
        "BOM": b'\xef\xbb\xbf{"exercise_id":"pushups","sets":[],"date":"%s"}',
        "escaped": b'{"exercise_id":"\\u00fcbung","sets":[],"date":"%s","unknown":{"a":1}}',
    }
    for name, body in raw.items():
        S(f"log {name}", "POST", "/workouts", who="anna", body=body % day.encode(), want=200)
    for kind in ("application/json; charset=utf-8", "APPLICATION/JSON", "application/vnd.x+json"):
        S(f"log as {kind}", "POST", "/workouts", who="anna", headers=[("Content-Type", kind)], body=entry(day),
          want=200)
    S("log no sets", "POST", "/workouts", who="juerg", body=entry(day, "squats", []), want=200)
    S("log another day", "POST", "/workouts", who="juerg", body=entry("2026-01-31", "planks", [{"reps": 60}]), want=200)
    S("log a leap day", "POST", "/workouts", who="juerg", body=entry("2028-02-29"), want=200)
    S("log year 1", "POST", "/workouts", who="juerg", body=entry("0001-01-01"), want=200)
    S("log with a renewing login", "POST", "/workouts", who="bea", body=entry(day), want=200)
    S("404 exercise", "POST", "/workouts", who="anna", body=entry(exercise="nope"), want=404)
    S("404 exercise empty", "POST", "/workouts", who="anna", body=entry(exercise=""), want=404)
    S("404 category name", "POST", "/workouts", who="anna", body=entry(exercise="dumbbell"), want=404)

    good = entry(day)
    refused = {
        "no body": b"", "null": b"null", "a list": b"[]", "a number": b"5", "not JSON": b"{", "two values": b"{}{}",
        "empty object": b"{}", "trailing comma": b'{"a":1,}',
        **{f"without {key}": {k: v for k, v in good.items() if k != key} for key in good},
        "exercise_id number": {**good, "exercise_id": 5}, "exercise_id null": {**good, "exercise_id": None},
        "sets null": {**good, "sets": None}, "sets object": {**good, "sets": {}}, "sets text": {**good, "sets": "x"},
        "set number": {**good, "sets": [5]}, "set null": {**good, "sets": [None]}, "set without reps": {**good, "sets": [{}]},
        "reps null": {**good, "sets": [{"reps": None}]}, "reps 5.5": {**good, "sets": [{"reps": 5.5}]},
        "reps text": {**good, "sets": [{"reps": "x"}]}, "reps 1e30": b'{"exercise_id":"pushups","sets":[{"reps":1e30}],"date":"2026-01-15"}',
        "weight text": {**good, "sets": [{"reps": 1, "weight": "x"}]}, "weight list": {**good, "sets": [{"reps": 1, "weight": []}]},
        "date number": {**good, "date": 20260115}, "date short": {**good, "date": "2026-1-5"},
        "date month 13": {**good, "date": "2026-13-01"}, "date 30 February": {**good, "date": "2026-02-30"},
        "date year 0": {**good, "date": "0000-01-01"}, "date with a newline": {**good, "date": "2026-01-15\n"},
        "date a path": {**good, "date": "../../users"}, "date empty": {**good, "date": ""},
    }
    for name, body in refused.items():
        S(f"422 {name}", "POST", "/workouts", who="anna", body=body, want=422)
    for kind in ("text/plain", "application/x-www-form-urlencoded", "application/jsonx", "json", ""):
        S(f"422 Content-Type {kind!r}", "POST", "/workouts", who="anna", headers=[("Content-Type", kind)], body=good,
          want=422)
    S("422 no Content-Type", "POST", "/workouts", headers=[("Authorization", "Bearer tok-anna"), ("Content-Type", "")],
      body=good)
    S("400 body not UTF-8", "POST", "/workouts", who="anna", body=b'{"exercise_id":"\xff\xfe"}', want=400)

    # Reading
    ranges = {
        "all": ("0001-01-01", "9999-12-31"), "one day": (day, day), "backwards": ("2026-12-31", "2026-01-01"),
        "january": ("2026-01-01", "2026-01-31"),
    }
    for who in ("anna", "juerg", "bea", "twin", "strauss"):
        for name, (first, last) in ranges.items():
            S(f"dates {who} {name}", "GET", f"/workouts?date_from={first}&date_to={last}", who=who, want=200)
        S(f"records {who}", "GET", "/records", who=who, want=200)
        for date in (day, "2025-12-30", "2025-11-04", "2026-01-31", "2000-01-01"):
            S(f"day {who} {date}", "GET", f"/workouts/{date}", who=who, want=200)
    S("dates, the last parameter counts", "GET",
      "/workouts?date_from=x&date_from=2025-01-01&date_to=2026-12-31&other=1", who="anna", want=200)
    S("dates escaped", "GET", "/workouts?date%5Ffrom=2025%2D01%2D01&date_to=2026-12-31", who="anna", want=200)
    for query in ("", "?date_from=2026-01-01", "?date_to=2026-01-01", "?date_from&x=1"):
        S(f"422 dates {query}", "GET", f"/workouts{query}", who="anna", want=422)
    for name, query in (
            ("format", "date_from=2026-1-1&date_to=2026-12-31"), ("second format", "date_from=2026-01-01&date_to=x"),
            ("calendar", "date_from=2026-02-30&date_to=2026-12-31"), ("year 0", "date_from=0000-01-01&date_to=2026-01-01"),
            ("empty", "date_from=&date_to=2026-01-01"), ("plus", "date_from=+2026-01-01&date_to=2026-12-31"),
            ("newline", "date_from=2026-01-01%0A&date_to=2026-12-31"), ("bad escape", "date_from=%zz&date_to=2026-12-31")):
        S(f"400 dates {name}", "GET", f"/workouts?{query}", who="anna", want=400)
    for date in ("nonsense", "2026-1-5", "2026-02-30", "2026-13-01", "0000-01-01", "2026-01-15.json", "2026-01-15%0A",
                 "%2e%2e", "2026-01-15%20"):
        S(f"400 day {date}", "GET", f"/workouts/{date}", who="anna", want=400)
    S("day escaped", "GET", "/workouts/2025%2D12%2D30", who="anna", want=200)
    for path in ("/nothing", "/me/x", "/workouts/2026-01-15/x", "/workouts/a%2Fb", "/api/me", "/Me"):
        S(f"404 {path}", "GET", path, who="anna", want=404)
    for method, path in (("POST", "/"), ("POST", "/health"), ("PUT", "/hub"), ("DELETE", "/me"), ("POST", "/exercises"),
                         ("PUT", "/workouts"), ("DELETE", "/workouts"), ("POST", "/records"),
                         ("DELETE", "/workouts/2026-01-15"), ("POST", "/workouts/2026-01-15"), ("OPTIONS", "/workouts")):
        S(f"405 {method} {path}", method, path, who="anna", want=405)

    # Entries of a day that was made by hand, and files that aren't days
    def odd_files(data):
        folder = data / "workouts" / "hub5"
        write(folder / "2026-03-01.json", '{"extra": {"b": 1.50, "a": [true, "\\u00e4"]}, "exercises": [], "z": 1e2}')
        write(folder / "2026-03-02.json", {"date": "1999-01-01", "exercises": [
            {"exercise_id": "squats", "sets": [{}, {"reps": 4.5, "weight": 7}, {"reps": True, "weight": False}], "x": 1},
            {"exercise_id": "planks"}, {"exercise_id": 7, "sets": []}]})
        write(folder / "2026-03-03.json", {"date": "2026-03-03"})
        write(folder / "2026-03-05.json", '{"date": "2026-03-05", "exercises": [], "n": [1e16, 1e15, 1e-5, 0.0001, '
              '-0.0, -0, 12345678901234567890, 12345678901234567890.0, 0.1000000000000000055511151231257827, 5E+3], '
              '"s": "\\/ \\b\\f\\n\\r\\t \\u0001 \u007f \u2028 \U0001f4aa \\ud83d\\udcaa", '
              '"d": 1, "d": {"leer": {}, "l": []}}')
        write(folder / "2026-03-04.bak", {"date": "2026-03-04", "exercises": []})
        write(folder / "notes.txt", "keine Tage")
        write(folder / "2026-03.json", "{")

    check.both(odd_files)
    for date in ("2026-03-01", "2026-03-02", "2026-03-03"):
        S(f"odd day {date}", "GET", f"/workouts/{date}", who="twin", want=200)
    S("odd dates", "GET", "/workouts?date_from=2026-01-01&date_to=2026-12-31", who="twin", want=200)
    S("odd records", "GET", "/records", who="twin", want=200)
    S("log into a day with odd values", "POST", "/workouts", who="twin", body=entry("2026-03-05"), want=200)
    S("odd day after logging", "GET", "/workouts/2026-03-05", who="twin", want=200)
    S("log into a day with unknown keys", "POST", "/workouts", who="twin", body=entry("2026-03-01"), want=200)

    # Requests together: two devices save one day, and a new person's first requests
    date = "2026-04-02" if swapped else "2026-04-01"
    requests = [("POST", "/workouts", [("Authorization", "Bearer tok-anna"), ("Content-Type", "application/json")],
                 json.dumps(entry(date, "pushups", [{"reps": n}])).encode()) for n in range(20)]
    check.together("20 workouts for one day at once", requests)
    for side in check.sides:
        path = side.data / "workouts" / "user1" / f"{date}.json"
        stored = json.loads(path.read_text())
        if len(stored["exercises"]) != 20:
            check.differ("20 at once", f"{side.name} kept {len(stored['exercises'])} of 20")
        # The order they were written in is chance
        stored["exercises"].sort(key=lambda e: e["sets"][0]["reps"])
        write(path, stored)
    check.files("20 at once")
    new, number = ("emil", 9) if swapped else ("dora", 6)
    check.set_hub(delay=1.0, people={new: {"id": number, "name": new.title(), "theme": "light", "access": True,
                                           "renew": False, "listed": True}})
    check.together("a new person's first requests", [
        ("GET", path, [("Authorization", f"Bearer tok-{new}")])
        for path in ("/me", "/exercises", "/records", "/me") * 2])
    check.set_hub(delay=0)
    check.files("new person")
    S("new person logs", "POST", "/workouts", who=new, body=entry("2026-04-03"), want=200)

    # Changes in the hub
    check.set_hub(people={"juerg": {"name": "Jürg Neu-Müller", "theme": "aurora"}})
    S("renamed", "GET", "/me", who="juerg.2", want=200)
    S("renamed, the login kept from before", "GET", "/me", who="juerg", want=200)
    check.set_hub(people={"bea": {"access": False}})
    S("access taken, a new login", "GET", "/me", who="bea.2", want=403)
    check.set_hub(people={"fritz": {"id": 10, "name": "Fritz", "theme": "aurora", "access": True, "renew": False,
                                    "listed": True}})
    S("another new person: the people are read again", "GET", "/me", who="fritz", want=200)
    S("access taken, the login kept from before", "GET", "/me", who="bea", want=403)
    check.set_hub(people={"bea": {"access": True}})
    S("access given again", "GET", "/records", who="bea.3", want=200)

    # A hand-edited users.json
    users = check.python.data / "users.json"

    def with_users(step, change, who="anna", want=None):
        before = {side.name: (side.data / "users.json").read_bytes() for side in check.sides}
        for side in check.sides:
            change(side.data / "users.json")
        S(step, "GET", "/me", who=who, want=want, files=False)
        for side in check.sides:
            path = side.data / "users.json"
            path.chmod(0o644)
            path.write_bytes(before[side.name])

    assert users.exists()
    with_users("500 users.json is no JSON", lambda p: p.write_text("{"), want=500)
    with_users("500 users.json is empty", lambda p: p.write_text(""), want=500)
    with_users("500 users.json can't be read", lambda p: p.chmod(0), want=500)
    with_users("500 users.json is a list", lambda p: p.write_text("[]"), want=500)

    # Files that can't be used
    def broken(step, path, how, requests, restore=True):
        kept = {}
        for side in check.sides:
            target = side.data / path
            was = None
            if target.is_file():
                was = (target.read_bytes(), target.stat().st_mode)
            elif target.is_dir():
                was = (None, target.stat().st_mode)
            kept[side.name] = was
            how(target)
        for name, method, url, body, want in requests:
            S(f"{step}: {name}", method, url, who="anna", body=body, want=want, files=False)
        check.files(step)
        for side in check.sides:
            target, was = side.data / path, kept[side.name]
            if target.exists():
                target.chmod(0o755 if target.is_dir() else 0o644)
            if was is None or was[0] is not None:
                shutil.rmtree(target) if target.is_dir() else target.unlink(missing_ok=True)
            if was is not None:
                if was[0] is not None:
                    target.write_bytes(was[0])
                target.chmod(was[1])

    def as_folder(target):
        target.unlink(missing_ok=True)
        target.mkdir()

    every = [("exercises", "GET", "/exercises", None, 500), ("log", "POST", "/workouts", entry("2026-05-01"), 500)]
    broken("exercises.json can't be read", "exercises.json", lambda p: p.chmod(0), every)
    broken("exercises.json is a folder", "exercises.json", as_folder, every)
    broken("exercises.json is no JSON", "exercises.json", lambda p: p.write_text("{"), every)
    broken("exercises.json is missing", "exercises.json", lambda p: p.unlink(), every)
    for name, value in (("a list", "[]"), ("a category that is text", '{"a": "x"}'), ("an exercise without id", '{"a": [{}]}'),
                        ("a text beside the categories", '{"hinweis": "x", "a": [{"id": "pushups"}]}'),
                        ("an empty object", "{}"), ("an id that is a list", '{"a": [{"id": []}]}')):
        broken(f"exercises.json: {name}", "exercises.json", lambda p, value=value: p.write_text(value), [
            ("exercises", "GET", "/exercises", None, None), ("log", "POST", "/workouts", entry("2026-05-01"), None)])

    folder, one = "workouts/user1", "workouts/user1/2025-12-30.json"
    dates = ("dates", "GET", "/workouts?date_from=2025-01-01&date_to=2026-12-31", None)
    records = ("records", "GET", "/records", None)
    read = ("day", "GET", "/workouts/2025-12-30", None)
    log = ("log", "POST", "/workouts", entry("2025-12-30"))
    new_day = ("log a new day", "POST", "/workouts", entry("2026-05-02"))
    def unseen(step, mode):
        kept = {side.name: (side.data / folder).stat().st_mode for side in check.sides}
        check.both(lambda data: (data / folder).chmod(mode))
        check.known("a day in a folder that can't be entered is a 500", step, "GET", "/workouts/2025-12-30",
                    (200, '"exercises":[]'), (500, "Could not read workout data"), who="anna")
        for side in check.sides:
            (side.data / folder).chmod(kept[side.name])

    unseen("the folder can't be read: day", 0)
    unseen("the folder can't be entered: day", 0o600)
    broken("the folder can't be read", folder, lambda p: p.chmod(0),
           [(*dates, 500), (*records, 500), (*log, 500), (*new_day, 500)])
    broken("the folder can't be listed", folder, lambda p: p.chmod(0o300), [(*dates, 500), (*records, 500), (*read, 200)])
    broken("the folder can't be entered", folder, lambda p: p.chmod(0o600),
           [(*dates, None), (*records, None), (*log, None)])
    broken("the folder can't be written", folder, lambda p: p.chmod(0o500), [(*new_day, 500)])
    broken("a day can't be read", one, lambda p: p.chmod(0), [(*records, 500), (*read, 500), (*log, 500), (*dates, 200)])
    broken("a day is a folder", one, as_folder, [(*records, 500), (*read, 500), (*log, 500), (*dates, 200)])
    for name, value in (("cut off", '{"date": "2025-12-30", "exer'), ("empty", ""), ("no UTF-8", b"\xff".decode("latin-1"))):
        broken(f"a day is {name}", one, lambda p, value=value: p.write_bytes(value.encode("latin-1")),
               [(*records, 500), (*read, 500), (*log, 500)])
    for name, value in (("a list", "[]"), ("without exercises", '{"date": "x"}'), ("exercises an object", '{"exercises": {}}'),
                        ("an exercise without id", '{"exercises": [{}]}'), ("sets a number", '{"exercises": [{"exercise_id": "a", "sets": 5}]}'),
                        ("reps a text", '{"exercises": [{"exercise_id": "a", "sets": [{"reps": "5"}]}]}'),
                        ("weight a text", '{"exercises": [{"exercise_id": "a", "sets": [{"weight": "5"}]}]}'),
                        ("reps null", '{"exercises": [{"exercise_id": "a", "sets": [{"reps": null}]}]}')):
        broken(f"a day: {name}", one, lambda p, value=value: p.write_text(value),
               [(*records, None), (*read, None), (*log, None)])

    def as_file(target):
        shutil.rmtree(target, ignore_errors=True)
        target.write_text("x")

    broken("the person's folder is a file", folder, lambda p: (p.rename(p.with_name("aside")), as_file(p)),
           [(*dates, None), (*records, None), (*read, None), (*new_day, None)], restore=False)
    for side in check.sides:
        target = side.data / folder
        target.unlink(missing_ok=True) if target.is_file() else shutil.rmtree(target, ignore_errors=True)
        target.with_name("aside").rename(target)
    check.files("after the broken files")

    deliberate(check)
    hub_down(check)


def deliberate(check):
    """The differences the spec lists, each with what both must answer."""
    K = check.known
    ok = (200, "logged")
    for name, sets in (("text for reps", '[{"reps":"5"}]'), ("true for reps", '[{"reps":true}]'),
                       ("text for weight", '[{"reps":1,"weight":"5"}]'), ("true for weight", '[{"reps":1,"weight":true}]')):
        body = ('{"exercise_id":"pushups","sets":%s,"date":"2030-01-01"}' % sets).encode()
        K("number types are strict", name, "POST", "/workouts", ok, (422, None), who="anna", body=body)
    # What Python wrote of these goes, so the folders stay the same
    for side in check.sides:
        (side.data / "workouts" / "user1" / "2030-01-01.json").unlink(missing_ok=True)
    K("the login is checked before the body", "not JSON without a login", "POST", "/workouts", (422, None),
      (401, "not_logged_in"), body=b"{")
    for name, path, python in (("HEAD /health", "/health", 405), ("HEAD /me", "/me", 405)):
        K("HEAD works where GET does", name, "HEAD", path, (python, None), (200, None), who="anna")
    for path in ("/health/", "/me/", "/workouts/", "/records/"):
        K("an extra / at the end is 404", f"GET {path}", "GET", path, (307, None), (404, "Not Found"), who="anna")
    for path in ("/docs", "/redoc", "/openapi.json"):
        K("FastAPI's docs are gone", f"GET {path}", "GET", path, (200, None), (404, "Not Found"))
    day = "2030-01-02"
    for name, weight in (("NaN", "NaN"), ("Infinity", "Infinity")):
        body = f'{{"exercise_id":"pushups","sets":[{{"reps":1,"weight":{weight}}}],"date":"{day}"}}'.encode()
        K("NaN and Infinity are no numbers", f"{name} in a request", "POST", "/workouts", ok, (422, None), who="anna",
          body=body)
        written = (check.python.data / "workouts" / "user1" / f"{day}.json").read_text()
        assert name in written
        (check.go.data / "workouts" / "user1" / f"{day}.json").write_text(written)
        K("NaN and Infinity are no numbers", f"{name} in a file", "GET", "/records", (200, "records"),
          (500, "Internal Server Error"), who="anna")
        for side in check.sides:
            (side.data / "workouts" / "user1" / f"{day}.json").unlink()
    body = json.dumps({**entry(day), "pad": "x" * (2 << 20)}).encode()
    K("request bodies have a size limit", "2 MiB", "POST", "/workouts", ok, (413, "too large"), who="anna", body=body)
    (check.python.data / "workouts" / "user1" / f"{day}.json").unlink()
    digits = b'{"exercise_id":"pushups","sets":[{"reps":1%s}],"date":"2030-01-03"}' % (b"0" * 4300)
    K("a whole number has at most 4300 digits", "4301 digits", "POST", "/workouts", (400, None), (422, None),
      who="anna", body=digits)
    body = json.dumps(entry("2030-01-04")).encode("utf-16")
    K("a request body must be UTF-8", "UTF-16", "POST", "/workouts", ok, (400, "parsing"), who="anna", body=body)
    (check.python.data / "workouts" / "user1" / "2030-01-04.json").unlink()
    K("digits in a date are ASCII", "a full-width date in the address", "GET", "/workouts/%EF%BC%92026-01-15",
      (200, "exercises"), (400, "date must be"), who="anna")
    name = "half of a surrogate pair becomes U+FFFD"
    check.both(lambda data: write(data / "workouts" / "user1" / "2030-02-01.json", '{"exercises": [], "x": "\\ud800"}'))
    K(name, "log into a day with one", "POST", "/workouts", ok, ok, who="anna", body=json.dumps(entry("2030-02-01")).encode())
    for side, kept in zip(check.sides, ("\\ud800", "\\ufffd")):
        path = side.data / "workouts" / "user1" / "2030-02-01.json"
        if kept not in path.read_text():
            check.differ(name, f"{side.name}'s file has no {kept}: {path.read_text()[:200]!r}")
        path.unlink()

    before = {side.name: (side.data / "users.json").read_bytes() for side in check.sides}
    for side in check.sides:
        users = json.loads(before[side.name])
        next(u for u in users["users"] if u["id"] == "user1")["id"] = 5
        write(side.data / "users.json", users)
    K("an id in users.json that isn't text is a 500", "a number as id", "GET", "/me", (200, '"id":5'),
      (500, "Internal Server Error"), who="anna")
    for side in check.sides:
        (side.data / "users.json").write_bytes(before[side.name])

    # Refused by the HTTP server, before either app sees it
    K("the server's own answer to a request it refuses", "a control character in a header", "GET", "/me",
      (400, "Invalid HTTP request"), (400, "Bad Request"), headers=[("Cookie", "hub_session=a\x01b")])
    check.files("after the deliberate differences")


def hub_down(check):
    S = check.step
    time.sleep(61)  # past the minute a session answer and the people are kept
    S("before the hub goes down", "GET", "/me", who="anna.d", want=200)
    S("bea before the hub goes down", "GET", "/me", who="bea.d", want=200)
    time.sleep(61)
    check.set_hub(down=True)
    S("503 a login never seen", "GET", "/me", who="anna.never", want=503)
    S("503 csrf is checked first", "POST", "/workouts", headers=[("Cookie", "hub_session=tok-anna.x")], body=entry(),
      want=403)
    S("503 the people can't be read", "GET", "/me", who="anna.d", want=None)
    S("then the kept people serve", "GET", "/me", who="anna.d", want=200)
    S("a change while the hub is down", "POST", "/workouts", who="anna.d", body=entry("2026-06-01"), want=200)
    S("no renew while the hub is down", "GET", "/me", who="bea.d", want=200)
    S("health while the hub is down", "GET", "/health", want=200)
    S("hub links while the hub is down", "GET", "/hub", want=200)
    S("503 POST", "POST", "/workouts", who="anna.never", body=entry(), want=503)
    check.set_hub(down=False)
    time.sleep(11)
    S("the hub is back", "GET", "/me", who="anna.never", want=200)


def fresh(check):
    check.set_hub(reset=True)
    check.files("first start")
    check.step("fresh exercises", "GET", "/exercises", who="anna", want=200)
    check.step("fresh records", "GET", "/records", who="anna", want=200)
    check.step("fresh dates", "GET", "/workouts?date_from=2026-01-01&date_to=2026-12-31", who="anna", want=200)
    check.step("fresh day", "GET", "/workouts/2026-01-15", who="anna", want=200)
    check.step("fresh log", "POST", "/workouts", who="anna", body=entry(), want=200)
    check.step("fresh juerg", "GET", "/me", who="juerg", want=200)


# --- link-user ---------------------------------------------------------------------------------------------------


def link(args):
    """link_user.py and `fitness link-user`, each on a copy of the same folder."""
    base = Path(args.state) / "link"
    linked = {"users": [
        {"id": "user1", "name": "Anna", "created": "2025-01-01T00:00:00", "hub_id": 1, "is_active": True, "x": "ä"},
        {"id": "user2", "name": "Alter Name", "created": "2025-01-01T00:00:00"},
        {"id": "user3", "name": "Mit Stunden", "created": "2025-01-01T00:00:00"},
        {"id": "hub5", "name": "Neu", "created": "2026-01-01T00:00:00", "hub_id": 5, "is_active": True},
        {"id": "hub6", "name": "Mit Tagen", "created": "2026-01-01T00:00:00", "hub_id": 6, "is_active": True},
        {"id": "hub7", "name": "Weg", "created": "2026-01-01T00:00:00", "hub_id": 7, "is_active": False},
    ]}
    unlinked = {"users": [{"id": "user1", "name": "Anna", "created": "2025-01-01T00:00:00"}]}
    cases = {
        "no arguments": (linked, []), "one": (linked, ["user2"]), "three": (linked, ["user2", "5", "x"]),
        "hub id a word": (linked, ["user2", "five"]), "hub id negative": (linked, ["user2", "-5"]),
        "hub id empty": (linked, ["user2", ""]), "hub id with a space": (linked, ["user2", " 5"]),
        "nobody logged in yet": (unlinked, ["user1", "1"]), "unknown user": (linked, ["user9", "9"]),
        "linked to another": (linked, ["user1", "9"]), "linked to the same": (linked, ["user1", "1"]),
        "another person's entry": (linked, ["hub5", "9"]), "an inactive hub entry": (linked, ["hub7", "7"]),
        "taken by an account": (linked, ["user2", "1"]), "taken by one with days": (linked, ["user2", "6"]),
        "the new entry makes way": (linked, ["user2", "5"]), "a new hub id": (linked, ["user3", "42"]),
        "hub id 007": (linked, ["user3", "007"]), "a name instead of the id": (linked, ["Anna", "9"]),
        "no users.json": (None, ["user1", "1"]), "users.json is no JSON": ("{", ["user1", "1"]),
        "users.json without users": ({}, ["user1", "1"]),
    }
    commands = {
        "python": [args.python_image, "python", "backend/link_user.py"],
        "go": [args.go_image, "link-user"],
    }
    differences, listed = [], []
    for number, (case, (users, arguments)) in enumerate(cases.items()):
        results = {}
        for side, (image, *command) in commands.items():
            data = base / f"{number}-{side}"
            data.mkdir(parents=True)
            if users is not None:
                write(data / "users.json", users)
            write(data / "workouts" / "hub6" / "2026-01-01.json", {"date": "2026-01-01", "exercises": []})
            done = subprocess.run(
                ["docker", "run", "--rm", "--name", args.name, "--network", "none", "--user",
                 f"{os.getuid()}:{os.getgid()}", "-v", f"{data}:/app/backend/data", "--entrypoint",
                 "fitness" if side == "go" else command[0], image,
                 *(command if side == "go" else command[1:]), *arguments],
                capture_output=True, text=True, timeout=60)
            results[side] = (done.returncode, done.stdout, done.stderr, snapshot(data))
        (code, out, err, files), (go_code, go_out, go_err, go_files) = results["python"], results["go"]
        if code != go_code or out != go_out or files != go_files:
            differences.append(f"[link] {case} {arguments}:\n    python {code} {out!r} {err[-300:]!r} {files}\n"
                               f"    go     {go_code} {go_out!r} {go_err!r} {go_files}")
        elif err != go_err:
            if code == 2 and err.startswith("usage:") and go_err.startswith("usage: fitness link-user"):
                listed.append(f"{case}: the usage text names the new command")
            elif code == 1 and "Traceback" in err and go_err.count("\n") == 1:
                listed.append(f"{case}: one line instead of a traceback ({go_err.strip()!r})")
            else:
                differences.append(f"[link] {case} {arguments}: stderr\n    python {err[-400:]!r}\n    go     {go_err!r}")
        print(f"  link-user {case}: exit {code}/{go_code}")
    return len(cases), differences, listed


# --- coverage ----------------------------------------------------------------------------------------------------

ROUTES = [("GET", p) for p in ("/", "/health", "/hub", "/me", "/exercises", "/workouts", "/workouts/{date}", "/records")]
ROUTES.append(("POST", "/workouts"))
REFUSALS = [
    (401, "not_logged_in"), (403, "csrf"), (403, "no_access"), (503, "hub_unavailable"),
    (400, "date must be YYYY-MM-DD"), (400, "date must be a valid calendar date"),
    (400, "There was an error parsing the body"), (404, "Exercise not found"), (404, "Not Found"),
    (405, "Method Not Allowed"), (422, "<list>"), (500, "Could not read exercise data"),
    (500, "Could not save workout"), (500, "Could not read workout dates"), (500, "Could not read workout records"),
    (500, "Could not read workout data"), (500, None),
]


def coverage(state):
    seen = set()
    for path in Path(state).glob("seen-*.json"):
        seen |= {tuple(item) for item in json.loads(path.read_text())}
    unmet = []
    for backend in ("python", "go"):
        answered = {(m, r) for b, m, r, s, _ in seen if b == backend and s == 200}
        unmet += [f"{backend}: route {m} {r} never answered 200" for m, r in ROUTES if (m, r) not in answered]
        for status, detail in REFUSALS:
            # Python's unexpected error is bare text, without a detail
            wanted = {detail} if (status, detail) != (500, None) else {None, "Internal Server Error"}
            if not any(b == backend and s == status and d in wanted for b, _, _, s, d in seen):
                unmet.append(f"{backend}: never {status} {detail or 'unexpected error'}")
    print(f"routes: {len(ROUTES)}, refusals: {len(REFUSALS)}, not met: {len(unmet)}")
    for line in unmet:
        print(f"  {line}")
    return 1 if unmet else 0


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("mode", choices=["hub", "seed", "first", "swapped", "fresh", "link", "coverage"])
    parser.add_argument("--state")
    parser.add_argument("--since", type=float, help="when the check began, in seconds since 1970")
    parser.add_argument("--hub", help="address:port of the stand-in hub")
    parser.add_argument("--python", help="address:port=data folder")
    parser.add_argument("--go", help="address:port=data folder")
    parser.add_argument("--data", action="append", help="seed: a data folder")
    parser.add_argument("--python-image")
    parser.add_argument("--go-image")
    parser.add_argument("--name", help="link: the containers' name")
    args = parser.parse_args()
    global STARTED
    if args.since:
        STARTED = datetime.fromtimestamp(args.since, ZONE).replace(tzinfo=None)
    STARTED -= timedelta(seconds=5)
    if args.mode == "hub":
        serve_hub(args.hub)
    if args.mode == "seed":
        for data in args.data:
            seed(Path(data))
        return 0
    if args.mode == "coverage":
        return coverage(args.state)
    if args.mode == "link":
        cases, differences, listed = link(args)
        print(f"link-user: {cases} cases, {len(differences)} differences, {len(listed)} listed in the spec")
        for line in [*listed, *differences]:
            print(f"  {line}")
        return DIFFERENT if differences else 0
    check = Check(args)
    fresh(check) if args.mode == "fresh" else session(check)
    check.files("at the end")
    (check.state / f"seen-{args.mode}.json").write_text(json.dumps(sorted(check.seen, key=repr)))
    print(f"{args.mode}: {check.requests} requests to each, {len(check.differences)} differences, "
          f"{len(check.unmet)} steps that didn't get what they meant to")
    for why, steps in sorted(check.listed.items()):
        print(f"  listed in the spec: {why} ({len(steps)}, e.g. {sorted(steps)[0]})")
    for line in [*check.unmet, *check.differences]:
        print(f"  {line}")
    return DIFFERENT if check.differences or check.unmet else 0


if __name__ == "__main__":
    sys.exit(main())
