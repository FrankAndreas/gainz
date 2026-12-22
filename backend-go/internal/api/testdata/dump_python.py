"""Writes the day file Python's backend writes (for TestDayFileAsPythonWritesIt). From the repository's root:

    venv/bin/python backend-go/internal/api/testdata/dump_python.py

It works in a temporary folder only, with an invented person and the fake hub."""

import os
import sys
import tempfile
from datetime import datetime
from pathlib import Path

here = Path(__file__).resolve().parent
root = here.parents[3]
os.environ["DATA_DIR"] = tempfile.mkdtemp()
os.environ.pop("HUB_APP_KEY", None)
sys.path.insert(0, str(root))

from family_hub_client.fake import FakeHub  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

from backend import hub, hub_people, main, storage  # noqa: E402

assert storage.DATA_DIR == Path(os.environ["DATA_DIR"])


def clock(at: datetime):
    class Fixed(datetime):
        @classmethod
        def now(cls, tz=None):
            return at

    main.datetime = Fixed


main.initialize_data()
fake = FakeHub(hub.client, on_change=hub_people.forget)
hub.client.transport = fake
headers = {"Authorization": f"Bearer {fake.add('Andreas')}"}
client = TestClient(main.app)
# The second time has no microseconds, which isoformat then leaves out
for at, sets in [
    (datetime(2026, 1, 5, 8, 30, 0, 42), [{"reps": 10}, {"reps": 8, "weight": 20}]),
    (datetime(2026, 1, 5, 18, 0, 0), []),
]:
    clock(at)
    r = client.post("/workouts", json={"exercise_id": "pushups", "sets": sets, "date": "2026-01-05"}, headers=headers)
    assert r.status_code == 200, r.text
(here / "day_python.json").write_bytes((storage.DATA_DIR / "workouts" / "hub1" / "2026-01-05.json").read_bytes())
