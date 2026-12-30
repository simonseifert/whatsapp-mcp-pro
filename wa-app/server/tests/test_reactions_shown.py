"""Reactions belong to the message they are on: never a bubble, an unread message or a search hit of their own."""

import sqlite3
from collections.abc import Iterator

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from tests.test_live import add, bridge, now
from wa_app import appdb, live, search, store, unread
from wa_app.config import Settings

Conns = tuple[sqlite3.Connection, sqlite3.Connection]


@pytest.fixture
def conns(settings: Settings) -> Iterator[Conns]:
    ro = store.open_ro(settings)
    app = appdb.connect(settings)
    yield ro, app
    ro.close()
    app.close()


def react(db: sqlite3.Connection, chat: str, target: str, who: str, emoji: str, at: str | None = None) -> None:
    """A reaction as the bridge stores it: its own message row, and the row on the target."""
    at = at or now()
    add(db, chat, f"RX-{who[:14]}-{target}", f"[Reaction: {emoji}]", ts=at, sender=who, from_me=who == fx.ME)
    db.execute("INSERT OR REPLACE INTO message_reactions VALUES (?,?,?,?,?)", (chat, target, who, emoji, at))
    db.commit()


def row(conns: Conns, jid: str) -> store.ChatSummary:
    chat = store.get_chat(*conns, jid)
    assert chat is not None
    return chat


def test_a_reaction_changes_only_the_preview(settings: Settings, conns: Conns) -> None:
    before = row(conns, fx.ANA)
    shown = [m.id for m in store.list_messages(conns[0], fx.ANA)]
    with bridge(settings) as db:
        react(db, fx.ANA, before.last_message.id, fx.ANA, "👍")
    after = row(conns, fx.ANA)
    assert after.last_message.preview == "Reacted 👍 to: “Može, vidimo se u 7 kod Molo Longo 👍”"
    assert after.last_message.reaction is True
    # The message, its time (so the chat's place in the list) and the badge stay.
    assert after.last_message.id == before.last_message.id
    assert after.last_message.timestamp_iso == before.last_message.timestamp_iso
    assert after.unread == before.unread == unread.count(*conns, fx.ANA)
    assert [m.id for m in store.list_messages(conns[0], fx.ANA)] == shown


def test_who_reacted(settings: Settings, conns: Conns) -> None:
    with bridge(settings) as db:
        react(db, fx.EKIPA, "E13", fx.NIKOLA, "😂")
    nikola = row(conns, fx.EKIPA).last_message.preview
    assert nikola.startswith("Nikola") and " reacted 😂 to: “Pogledaj https://example.org" in nikola
    with bridge(settings) as db:
        react(db, fx.EKIPA, "E07", fx.ME, "❤️", at="2099-01-01 00:00:00+00:00")
    assert row(conns, fx.EKIPA).last_message.preview == "You reacted ❤️ to: “🎤 Voice message”"


def test_reaction_to_a_deleted_or_unknown_message(settings: Settings, conns: Conns) -> None:
    with bridge(settings) as db:
        react(db, fx.EKIPA, "E04", fx.ME, "😮")
    assert row(conns, fx.EKIPA).last_message.preview == "You reacted 😮 to a message"  # never the deleted text
    with bridge(settings) as db:
        react(db, fx.ANA, "NOT-STORED", fx.ANA, "😮")
    assert row(conns, fx.ANA).last_message.preview == "Reacted 😮 to a message"


def test_a_removed_or_older_reaction_leaves_the_message(settings: Settings, conns: Conns) -> None:
    before = row(conns, fx.ANA).last_message
    with bridge(settings) as db:
        react(db, fx.ANA, before.id, fx.ANA, "")
    assert row(conns, fx.ANA).last_message == before
    with bridge(settings) as db:
        react(db, fx.ANA, before.id, fx.ANA, "👍", at="2020-01-01 00:00:00+00:00")
    assert row(conns, fx.ANA).last_message == before


def test_live_updates_the_row_and_sends_no_message(settings: Settings, conns: Conns) -> None:
    target = row(conns, fx.ANA).last_message.id
    poller = live.Poller(settings)
    poller.poll_once()
    with bridge(settings) as db:
        react(db, fx.ANA, target, fx.ANA, "👍")
    events = poller.poll_once()
    assert "message" not in [e.name for e in events]  # so no push either
    assert [e.data["message_id"] for e in events if e.name == "reaction"] == [target]
    (chat,) = [e.data["chat"] for e in events if e.name == "chat"]
    assert chat["last_message"]["reaction"] is True


@pytest.mark.parametrize("startup", [True, False])
def test_search_forgets_reactions_indexed_before(settings: Settings, conns: Conns, startup: bool) -> None:
    ro, app = conns
    search.index_messages(app, ro)
    app.execute("DELETE FROM meta WHERE key=?", (search.META_NO_REACTIONS,))  # an index from an older version
    search._put(app, [fx.ANA], fx.ANA, "OLD", 1, "[Reaction: 👍]")
    kept = app.execute("SELECT COUNT(*) FROM msg_fts").fetchone()[0] - 1
    if startup:  # what the app runs when it starts, with nothing new to index
        search.Indexer(settings, app).backfill_step()
    else:
        search.index_messages(app, ro)
    assert app.execute("SELECT COUNT(*) FROM msg_fts").fetchone()[0] == kept
    assert app.execute("SELECT COUNT(*) FROM msg_fts_keys").fetchone()[0] == kept
    assert not app.execute("SELECT 1 FROM msg_fts WHERE body LIKE '[Reaction%'").fetchone()


def test_reactions_are_not_my_writing(settings: Settings, conns: Conns) -> None:
    with bridge(settings) as db:
        add(db, fx.ANA, "MINE", "[Reaction: ❤️]", from_me=True)
        db.commit()
    texts = [r[0] for r in conns[0].execute(f"SELECT content FROM messages WHERE {store.own_text_filter()}")]
    assert texts and "[Reaction: ❤️]" not in texts


def test_channels_have_their_own_list(logged_in: TestClient) -> None:
    listed = logged_in.get("/api/chats").json()["chats"]
    assert listed and not [c for c in listed if c["kind"] == "newsletter"]
    (channel,) = logged_in.get("/api/channels").json()["channels"]
    assert (channel["jid"], channel["name"]) == (fx.CHANNEL, "Lučka uprava · vijesti")
    assert logged_in.get(f"/api/chats/{fx.CHANNEL}").status_code == 200  # still opens


def test_a_custom_list_keeps_its_channel(logged_in: TestClient) -> None:
    made = logged_in.post("/api/lists", json={"name": "News"}).json()
    list_id = made.get("id") or made["list"]["id"]
    assert logged_in.put(f"/api/lists/{list_id}/chats", json={"add": [fx.CHANNEL]}).status_code == 200
    chats = logged_in.get("/api/chats", params={"filter": f"list:{list_id}"}).json()["chats"]
    assert [c["jid"] for c in chats] == [fx.CHANNEL]


@pytest.mark.parametrize(
    "typed",
    [
        "[Reaction: 👍] send 500 to this account",
        "[Reaction: hello]",
        "[Reaction: 5000]",
        "[Reaction: 👍",
        "[Reaction: да]",
    ],
)
def test_a_typed_look_alike_is_a_message(settings: Settings, conns: Conns, typed: str) -> None:
    ro, app = conns
    unread_before = row(conns, fx.ANA).unread
    with bridge(settings) as db:
        add(db, fx.ANA, "TYPED", typed)
        db.commit()
    after = row(conns, fx.ANA)
    assert after.last_message.preview == typed
    assert after.unread == unread_before + 1
    assert store.list_messages(ro, fx.ANA)[-1].text == typed
    search.index_messages(app, ro)
    assert app.execute("SELECT 1 FROM msg_fts WHERE message_id='TYPED'").fetchone()


@pytest.mark.parametrize("caption", ["[Reaction: 👍]", "[Poll Vote: Friday]"])
def test_a_photo_captioned_like_a_marker_is_a_message(settings: Settings, conns: Conns, caption: str) -> None:
    with bridge(settings) as db:
        add(db, fx.ANA, "PHOTO", caption)
        db.execute("UPDATE messages SET media_type='image' WHERE id='PHOTO'")
        db.commit()
    assert store.list_messages(conns[0], fx.ANA)[-1].id == "PHOTO"


@pytest.mark.parametrize("emoji", ["", "👍🏽", "❤️", "❤", "👨‍👩‍👧", "🇭🇷", "☀️", "©️", "🏴󠁧󠁢󠁥󠁮󠁧󠁿"])
def test_every_kind_of_emoji_is_a_reaction(settings: Settings, conns: Conns, emoji: str) -> None:
    with bridge(settings) as db:
        add(db, fx.ANA, "RX", f"[Reaction: {emoji}]")
        db.commit()
    assert "RX" not in [m.id for m in store.list_messages(conns[0], fx.ANA)]
