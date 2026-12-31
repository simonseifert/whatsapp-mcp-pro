"""The "To reply" filter: who is waiting for my answer."""

import json
import sqlite3
from contextlib import closing
from datetime import datetime, timedelta
from typing import Any

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from wa_app import appdb, reminders, store
from wa_app.config import Settings

P = "385910000777@s.whatsapp.net"
P_LID = "777888@lid"
G = "120363000000000701@g.us"
MATE = "385910000020@s.whatsapp.net"


def stamp(minutes_ago: float) -> str:
    return (datetime.now().astimezone() - timedelta(minutes=minutes_ago)).isoformat(sep=" ", timespec="seconds")


def write(settings: Settings, jid: str, *rows: dict[str, Any]) -> None:
    """Each row: ago (minutes), mine, content, media, quoted, mentions, deleted, system, id, react (an emoji of mine)."""
    db = sqlite3.connect(settings.store_path / "messages.db")
    db.execute("INSERT OR IGNORE INTO chats (jid, name) VALUES (?, 'Test')", (jid,))
    for row in rows:
        at = stamp(row["ago"])
        if "react" in row:
            db.execute(
                "INSERT INTO message_reactions VALUES (?,?,?,?,?)", (jid, row["id"], row["by"], row["react"], at)
            )
            continue
        db.execute(
            "INSERT INTO messages (id, chat_jid, sender, content, timestamp, is_from_me, media_type, quoted_message_id,"
            " mentioned_jids, deleted_at, is_system_message) VALUES (?,?,?,?,?,?,?,?,?,?,?)",
            (
                row.get("id", f"w{row['ago']}"), jid, fx.ME if row.get("mine") else MATE if jid == G else jid,
                row.get("content", "hi"), at, int(bool(row.get("mine"))), row.get("media"), row.get("quoted"),
                json.dumps(row["mentions"]) if "mentions" in row else None, row.get("deleted"),
                int(bool(row.get("system"))),
            ),
        )  # fmt: skip
    db.commit()
    db.close()


def waiting(settings: Settings, jid: str) -> bool:
    """Asked both ways: the filter's list and the single chat must agree."""
    ro, app = store.open_ro(settings), appdb.connect(settings)
    try:
        listed = jid in {c.jid for c in store.list_chats(ro, app, filter="waiting")}
        chat = store.get_chat(ro, app, jid)
        assert chat is not None and chat.waiting == listed
        return listed
    finally:
        ro.close()
        app.close()


DAY = 24 * 60


@pytest.mark.parametrize(
    ("rows", "want"),
    [
        ([{"ago": 5}], True),
        ([{"ago": 9}, {"ago": 5, "mine": True}], False),
        ([{"ago": 9, "mine": True}, {"ago": 5}], True),
        ([{"ago": 5, "content": "", "media": "image"}], True),
        ([{"ago": 9}, {"ago": 5, "content": "", "media": "call"}], False),
        ([{"ago": 5, "deleted": "2026-01-01 00:00:00+00:00"}], False),
        ([{"ago": 5, "system": True}], False),
        ([{"ago": 31 * DAY}], False),
        ([{"ago": 29 * DAY}], True),
        # A reaction is an answer, until they write again.
        ([{"ago": 9, "id": "a"}, {"ago": 5, "id": "a", "react": "👍", "by": fx.ME}], False),
        ([{"ago": 9, "id": "a"}, {"ago": 5, "id": "a", "react": "👍", "by": fx.ME}, {"ago": 2}], True),
        ([{"ago": 9, "id": "a"}, {"ago": 5, "id": "a", "react": "", "by": fx.ME}], True),
        ([{"ago": 9, "id": "a"}, {"ago": 5, "id": "a", "react": "👍", "by": P}], True),
        # The bridge's own copy of a vote or reaction is no message.
        (
            [{"ago": 9}, {"ago": 5, "mine": True, "content": "[Reaction: 👍]"}],
            True,
        ),  # taken back: only the copy is left
        (
            [
                {"ago": 9, "id": "a"},
                {"ago": 5, "mine": True, "content": "[Reaction: 👍]"},
                {"ago": 5, "id": "a", "react": "👍", "by": fx.ME},
            ],
            False,
        ),
        ([{"ago": 9}, {"ago": 5, "mine": True, "content": "[Poll Vote: Friday]"}], False),  # a vote is an answer
        ([{"ago": 9, "mine": True}, {"ago": 5, "content": "[Reaction: 👍]"}], False),
    ],
)
def test_one_person(settings: Settings, rows: list[dict[str, Any]], want: bool) -> None:
    write(settings, P, *rows)
    assert waiting(settings, P) is want


@pytest.mark.parametrize(
    ("rows", "want"),
    [
        ([{"ago": 5}], False),
        ([{"ago": 5, "mentions": [fx.ME]}], True),
        ([{"ago": 5, "mentions": [fx.ME_LID]}, {"ago": 2}], True),
        ([{"ago": 9, "id": "m", "mine": True}, {"ago": 5, "quoted": "m"}], True),
        ([{"ago": 5, "mentions": [fx.ME]}, {"ago": 2, "mine": True}], False),
        ([{"ago": 5, "id": "a", "mentions": [fx.ME]}, {"ago": 2, "id": "a", "react": "👍", "by": fx.ME_LID}], False),
        ([{"ago": 5, "content": "@all dinner?"}], False),  # to everybody is to nobody in particular
        ([{"ago": 31 * DAY, "mentions": [fx.ME]}, {"ago": 5}], False),
    ],
)
def test_a_group(settings: Settings, rows: list[dict[str, Any]], want: bool) -> None:
    write(settings, G, *rows)
    assert waiting(settings, G) is want


def test_the_two_halves_of_one_person_are_one_chat(settings: Settings) -> None:
    write(settings, P_LID, {"ago": 9})
    write(settings, P, {"ago": 5, "mine": True})
    with closing(sqlite3.connect(settings.store_path / "messages.db")) as db, db:
        db.execute("INSERT INTO identities (jid, lid, phone_jid) VALUES (?,?,?)", (P, P_LID, P))
    assert waiting(settings, P) is False


def test_other_lists_do_not_pay_for_it(settings: Settings) -> None:
    write(settings, P, {"ago": 5})
    ro, app = store.open_ro(settings), appdb.connect(settings)
    assert not any(c.waiting for c in store.list_chats(ro, app))
    ro.close()
    app.close()


def test_no_reply_needed_lasts_until_the_next_message(logged_in: TestClient, settings: Settings) -> None:
    write(settings, P, {"ago": 5})

    def listed() -> bool:
        chats = logged_in.get("/api/chats", params={"filter": "waiting"}).json()["chats"]
        return P in [c["jid"] for c in chats]

    assert listed()
    assert logged_in.post(f"/api/chats/{P}/no-reply").status_code == 200
    assert not listed()
    write(settings, P, {"ago": 1})
    assert listed()
    assert logged_in.post("/api/chats/nobody@s.whatsapp.net/no-reply").status_code == 404


def test_a_message_that_arrives_while_marking_still_waits(settings: Settings) -> None:
    write(settings, P, {"ago": 5})
    ro, app = store.open_ro(settings), appdb.connect(settings)
    seen = store.get_chat(ro, app, P)
    assert seen is not None
    write(settings, P, {"ago": 3})  # not on the user's screen yet
    reminders.mark_no_reply(app, seen)
    ro.close()
    app.close()
    assert waiting(settings, P)


def test_an_app_db_from_before_the_filter(settings: Settings) -> None:
    write(settings, P, {"ago": 5})
    ro, bare = store.open_ro(settings), sqlite3.connect(":memory:")
    assert P in {c.jid for c in store.list_chats(ro, bare, filter="waiting")}
    ro.close()
