"""Reminders: made, listed, fired once, and never lost."""

import asyncio
import sqlite3
import time
from collections.abc import Iterator
from contextlib import closing
from unittest.mock import patch

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from wa_app import appdb, push, reminders, store
from wa_app.config import Settings


class Hub:
    def __init__(self) -> None:
        self.events: list[str] = []

    def publish(self, name: str, data: dict) -> None:
        self.events.append(name)


@pytest.fixture
def app(settings: Settings) -> Iterator[sqlite3.Connection]:
    conn = appdb.connect(settings)
    yield conn
    conn.close()


@pytest.fixture
def sent() -> Iterator[list[dict]]:
    out: list[dict] = []

    def fake(s: Settings, a: sqlite3.Connection, payload: dict, ttl: int = 0) -> int:
        out.append({**payload, "ttl": ttl})
        return 1

    with patch.object(push, "send", fake):
        yield out


def a_message(settings: Settings, jid: str = fx.EKIPA) -> str:
    with closing(sqlite3.connect(settings.store_path / "messages.db")) as db, db:
        row = db.execute(
            "SELECT id FROM messages WHERE chat_jid = ? AND content LIKE '% %' AND is_from_me = 0"
            " AND content NOT LIKE '[%' AND deleted_at IS NULL AND COALESCE(is_system_message, 0) = 0 LIMIT 1",
            (jid,),
        ).fetchone()
    return str(row[0])


def add(conn: sqlite3.Connection, jid: str, due: float, message_id: str | None = None) -> None:
    conn.execute(
        "INSERT INTO reminders (chat_jid, message_id, due_at, created_at) VALUES (?,?,?,0)", (jid, message_id, int(due))
    )


# --- API ------------------------------------------------------------------------------------------------------------


def test_make_list_and_remove(logged_in: TestClient, settings: Settings) -> None:
    soon, later, mid = int(time.time()) + 3600, int(time.time()) + 7200, a_message(settings)
    assert logged_in.post("/api/reminders", json={"chat_jid": fx.ANA, "due_at": later}).status_code == 200
    made = logged_in.post("/api/reminders", json={"chat_jid": fx.EKIPA, "message_id": mid, "due_at": soon})
    body = logged_in.get("/api/reminders").json()
    assert [(r["chat_jid"], r["message_id"], r["due"]) for r in body["reminders"]] == [
        (fx.EKIPA, mid, False),
        (fx.ANA, None, False),
    ]
    assert body["reminders"][0]["about"] and body["reminders"][1]["about"] is None
    assert body["push"] is False
    assert logged_in.delete(f"/api/reminders/{made.json()['id']}").status_code == 200
    assert logged_in.delete(f"/api/reminders/{made.json()['id']}").status_code == 404
    assert len(logged_in.get("/api/reminders").json()["reminders"]) == 1


@pytest.mark.parametrize(
    ("body", "status"),
    [
        ({}, 422),
        ({"chat_jid": fx.ANA}, 422),
        ({"chat_jid": fx.ANA, "due_at": "tomorrow"}, 422),
        ({"chat_jid": fx.ANA, "due_at": True}, 422),
        ({"chat_jid": fx.ANA, "due_at": 1}, 422),
        ({"chat_jid": fx.ANA, "due_at": 10**12}, 422),
        ({"chat_jid": fx.ANA, "due_at": 10**30}, 422),
        ({"chat_jid": fx.ANA, "due_at": None, "message_id": 5}, 422),
        ({"chat_jid": "nobody@s.whatsapp.net", "due_at": "soon"}, 404),
        ({"chat_jid": fx.ANA, "message_id": "nope", "due_at": "soon"}, 404),
        ([1], 422),
    ],
)
def test_bad_requests(logged_in: TestClient, body, status: int) -> None:  # noqa: ANN001
    if isinstance(body, dict) and body.get("due_at") == "soon":
        body = {**body, "due_at": int(time.time()) + 60}
    assert logged_in.post("/api/reminders", json=body).status_code == status


@pytest.mark.parametrize("bad", ["x", "-1", "²", "9" * 30])
def test_removing_nonsense(logged_in: TestClient, bad: str) -> None:
    assert logged_in.delete(f"/api/reminders/{bad}").status_code == 404


def test_the_limit(logged_in: TestClient, app: sqlite3.Connection) -> None:
    for _ in range(reminders.MAX_REMINDERS):
        add(app, fx.ANA, time.time() + 60)
    body = {"chat_jid": fx.ANA, "due_at": int(time.time()) + 60}
    assert logged_in.post("/api/reminders", json=body).status_code == 409


# --- firing ---------------------------------------------------------------------------------------------------------


def test_fires_once_and_stays_listed_as_due(settings: Settings, app: sqlite3.Connection, sent: list[dict]) -> None:
    mid = a_message(settings)
    add(app, fx.EKIPA, 1000, mid)
    add(app, fx.ANA, 2000)
    worker = reminders.Reminders(settings, app, Hub(), now=lambda: 1500)
    assert worker.fire_due() == 1
    assert worker.fire_due() == 0
    assert len(sent) == 1
    assert sent[0]["title"].startswith("Reminder: ") and sent[0]["url"].endswith(f"?around={mid}")
    assert sent[0]["ttl"] == reminders.PUSH_TTL
    ro = store.open_ro(settings)
    assert [r["due"] for r in reminders.list_all(ro, app, 1500)] == [True, False]
    ro.close()


def test_two_for_one_chat_do_not_replace_each_other(settings: Settings, app, sent: list[dict]) -> None:  # noqa: ANN001
    add(app, fx.ANA, 1000)
    add(app, fx.ANA, 1000)
    reminders.Reminders(settings, app, Hub(), now=lambda: 1500).fire_due()
    assert len({p["tag"] for p in sent}) == 2


def test_missed_while_the_app_was_down(settings: Settings, app, sent: list[dict]) -> None:  # noqa: ANN001
    add(app, fx.ANA, 1000)
    reminders.Reminders(settings, app, Hub(), now=lambda: 1000 + 5 * 86400).fire_due()
    assert len(sent) == 1


def test_a_failing_push_does_not_stop_the_next(settings: Settings, app: sqlite3.Connection) -> None:
    add(app, fx.ANA, 1000)
    add(app, fx.EKIPA, 1001)
    tried = []

    def broken(s: Settings, a: sqlite3.Connection, payload: dict, ttl: int = 0) -> int:
        tried.append(payload["tag"])
        raise RuntimeError("x")

    with patch.object(push, "send", broken):
        assert reminders.Reminders(settings, app, Hub(), now=lambda: 1500).fire_due() == 2
    assert len(tried) == 2


def test_a_message_deleted_since_is_not_quoted(settings: Settings, app, sent: list[dict]) -> None:  # noqa: ANN001
    mid = a_message(settings)
    add(app, fx.EKIPA, 1000, mid)
    with closing(sqlite3.connect(settings.store_path / "messages.db")) as db, db:
        db.execute("UPDATE messages SET deleted_at = '2026-01-01 00:00:00+00:00' WHERE id = ?", (mid,))
    reminders.Reminders(settings, app, Hub(), now=lambda: 1500).fire_due()
    assert sent[0]["body"] == "You wanted to come back to this chat." and "around" not in sent[0]["url"]


def test_without_a_message_store_it_still_goes_out(settings: Settings, app, sent: list[dict]) -> None:  # noqa: ANN001
    add(app, fx.ANA, 1000)
    with patch.object(store, "open_ro", side_effect=sqlite3.OperationalError):
        reminders.Reminders(settings, app, Hub(), now=lambda: 1500).fire_due()
    assert sent[0]["title"] == "Reminder"


def test_the_loop_tells_open_pages_and_survives_a_bad_round(settings: Settings, app: sqlite3.Connection) -> None:
    hub = Hub()
    worker = reminders.Reminders(settings, app, hub)
    rounds: Iterator[int | Exception] = iter([sqlite3.OperationalError("locked"), 0, 2])

    def fire() -> int:
        step = next(rounds, 0)
        if isinstance(step, Exception):
            raise step
        return step

    async def go() -> None:
        with patch.object(worker, "fire_due", fire), patch.object(reminders, "CHECK_SECONDS", 0):
            task = asyncio.create_task(worker.run())
            while not hub.events:
                await asyncio.sleep(0.01)
            task.cancel()
            with pytest.raises(asyncio.CancelledError):
                await task

    asyncio.run(asyncio.wait_for(go(), 5))
    assert hub.events == ["reminder"]
