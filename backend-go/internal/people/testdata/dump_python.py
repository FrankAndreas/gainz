"""Writes what Python's hub_people writes (for TestUsersFileAsPythonWritesIt) and ../casefold.txt, Python's str.casefold
which the people's names are compared with. From the repository's root:

    venv/bin/python backend-go/internal/people/testdata/dump_python.py

It works in temporary folders only, with invented people and the fake hub."""

import os
import sys
import tempfile
import unicodedata
from datetime import datetime
from pathlib import Path

here = Path(__file__).resolve().parent
root = here.parents[3]
os.environ["DATA_DIR"] = tempfile.mkdtemp()
os.environ.pop("HUB_APP_KEY", None)
sys.path.insert(0, str(root))

from family_hub_client.fake import FakeHub  # noqa: E402

from backend import hub, hub_people, storage  # noqa: E402

assert storage.DATA_DIR == Path(os.environ["DATA_DIR"])


def clock(at: datetime):
    class Fixed(datetime):
        @classmethod
        def now(cls, tz=None):
            return at

    hub_people.datetime = Fixed


def refresh(people: list[tuple[str, int]]) -> None:
    fake = FakeHub(hub.client, on_change=hub_people.forget)
    hub.client.transport = fake
    for name, hub_id in people:
        token = fake.add(name, id=hub_id)
    hub_people.refresh(hub.Login(token), force=True)


def golden(name: str) -> None:
    (here / name).write_bytes(storage.users_path().read_bytes())


storage.write_json(storage.users_path(), {"users": []})
clock(datetime(2026, 1, 5, 8, 30, 0, 42))
refresh([("Zoë", 1)])
golden("users_first_sync.json")

# A file from before the hub, with keys nobody here knows. It is written by hand, so Python rewrites all of it
(here / "users_before.json").write_text(
    """{"version": 1.50, "users": [
 {"id": "user1", "note": "x", "name": " JÖRG WEIß ", "created": "2026-01-01T00:00:00",
  "extra": {"b": [1, -0, 2.5e3, 1e16, 1E-7, true, null, {}, []], "a": "\\u00fc 🌸 <&>"}},
 {"name": "Old Name", "id": "hub2", "is_active": false},
 {"id": "user3", "name": "Gone", "hub_id": null}
]}
""",
    encoding="utf-8",
)
storage.users_path().write_bytes((here / "users_before.json").read_bytes())
clock(datetime(2026, 12, 31, 23, 59, 59))
refresh([("jörg weiss", 3), ("Old Name", 2), ("Mia", 4)])
golden("users_linked.json")
# Then Mia is gone from the hub, and Jörg is renamed
refresh([("Jörg", 3), ("Old Name", 2)])
golden("users_hidden.json")
print("Python", sys.version.split()[0], "Unicode", unicodedata.unidata_version)

folds = {c: chr(c).casefold() for c in range(0x110000) if not 0xD800 <= c < 0xE000 and chr(c).casefold() != chr(c)}
lines = [f"{c:04X} {' '.join(f'{ord(f):04X}' for f in fold)}" for c, fold in folds.items()]
(here.parent / "casefold.txt").write_text("".join(line + "\n" for line in lines))
