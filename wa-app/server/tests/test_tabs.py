"""The Calls and Communities tabs."""

import sqlite3

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from wa_app import appdb, store, tabs
from wa_app.config import Settings


def test_calls_newest_first_with_names(logged_in: TestClient) -> None:
    body = logged_in.get("/api/calls").json()
    assert body["next"] is None
    assert [c["id"] for c in body["calls"]] == ["C4", "C3", "C2", "C1"]
    first, video, stranger = body["calls"][0], body["calls"][2], body["calls"][3]
    assert (first["name"], first["chat_jid"], first["outcome"], first["video"]) == (
        "Lukas Brenner", fx.LUKAS, "missed", False,
    )  # fmt: skip
    assert video["video"] is True
    assert stranger["name"] == "+385910000088"  # never wrote: the number stands in


def test_calls_pages_never_skip_or_repeat(settings: Settings) -> None:
    db = sqlite3.connect(settings.store_path / "messages.db")
    # One instant written with two offsets, and a tie: neither may fall between two pages.
    db.execute("DELETE FROM calls")
    for call_id, at in (
        ("A", "2026-12-01 10:00:00+01:00"), ("B", "2026-12-01 09:00:00+00:00"),
        ("C", "2026-12-01 11:30:00+02:00"), ("D", "2026-12-01 09:10:00+00:00"),
    ):  # fmt: skip
        db.execute("INSERT INTO calls (call_id, chat_jid, started_at) VALUES (?,?,?)", (call_id, fx.LUKAS, at))
    db.commit()
    db.close()
    ro, app = store.open_ro(settings), appdb.connect(settings)
    seen: list[str] = []
    cursor = None
    for _ in range(4):
        page, cursor = tabs.calls(ro, app, before=cursor, limit=1)
        seen += [c["id"] for c in page]
    assert seen == ["C", "D", "B", "A"]  # C is 09:30 UTC
    assert cursor is None


@pytest.mark.parametrize("cursor", ["x", "|C1", "2026-12-01 10:00:00|", "nonsense|C1"])
def test_calls_bad_cursor(logged_in: TestClient, cursor: str) -> None:
    assert logged_in.get("/api/calls", params={"before": cursor}).status_code == 400


def test_calls_older_store_without_the_table(settings: Settings, logged_in: TestClient) -> None:
    db = sqlite3.connect(settings.store_path / "messages.db")
    db.execute("DROP TABLE calls")
    db.commit()
    db.close()
    assert logged_in.get("/api/calls").json() == {"calls": [], "next": None}


def test_communities_hold_their_groups(settings: Settings, logged_in: TestClient) -> None:
    db = sqlite3.connect(settings.store_path / "messages.db")
    db.execute("UPDATE identities SET community_jid=? WHERE jid=?", (fx.COMMUNITY, fx.STUDY))
    db.execute("UPDATE messages SET timestamp='2030-01-01 10:00:00+00:00' WHERE chat_jid=?", (fx.STUDY,))
    db.commit()
    db.close()
    (community,) = logged_in.get("/api/communities").json()["communities"]
    assert (community["jid"], community["name"]) == (fx.COMMUNITY, "Kvart Trsat")
    # Announcements lead, however new the other groups are.
    assert [c["jid"] for c in community["chats"]] == [fx.NEIGHBOURHOOD, fx.STUDY]


def test_a_community_group_without_messages_is_still_there(settings: Settings, logged_in: TestClient) -> None:
    db = sqlite3.connect(settings.store_path / "messages.db")
    quiet, other = "120363000000000071@g.us", "120363000000000072@g.us"
    # In the directory only, no chats row; and one whose whole community has been silent.
    for jid, name, parent in (
        (quiet, "Kvart Trsat · Sport", fx.COMMUNITY),
        (other, "Tiha grupa", "120363000000000073@g.us"),
    ):
        db.execute(
            "INSERT INTO identities (jid, kind, display_name, community_jid) VALUES (?, 'group', ?, ?)",
            (jid, name, parent),
        )
    db.commit()
    db.close()
    known, silent = logged_in.get("/api/communities").json()["communities"]
    assert known["quiet"] == [{"jid": quiet, "name": "Kvart Trsat · Sport", "kind": "community_group"}]
    assert (silent["name"], silent["chats"], [q["name"] for q in silent["quiet"]]) == ("Community", [], ["Tiha grupa"])


def test_both_need_a_login(client: TestClient) -> None:
    assert client.get("/api/calls").status_code == 401
    assert client.get("/api/communities").status_code == 401
