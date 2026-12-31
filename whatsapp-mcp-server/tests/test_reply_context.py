"""What a reply answers, in every tool that returns messages.

"yes, that one" is useless to an agent without the quoted message, and the bridge had been storing it all along.
"""

from __future__ import annotations

import sqlite3
from contextlib import closing

import pytest

from lib import quotes

CHAT = "123456789@s.whatsapp.net"
GROUP = "987654321@g.us"
STAMP = "2026-10-20 10:0{}:00+02:00"


def add(db: str, msg_id: str, minute: int, chat: str = CHAT, **cols) -> None:
    row = {"id": msg_id, "chat_jid": chat, "sender": CHAT, "content": msg_id, "is_from_me": 0, **cols}
    row["timestamp"] = STAMP.format(minute)
    with closing(sqlite3.connect(db)) as conn, conn:
        names = ", ".join(row)
        conn.execute(f"INSERT INTO messages ({names}) VALUES ({', '.join('?' * len(row))})", list(row.values()))


@pytest.fixture
def db(temp_messages_db, monkeypatch):
    import whatsapp

    with closing(sqlite3.connect(temp_messages_db)) as conn, conn:
        conn.execute("DELETE FROM messages")
        conn.execute("ALTER TABLE messages ADD COLUMN quoted_text_preview TEXT")
        conn.execute("ALTER TABLE messages ADD COLUMN deleted_at TIMESTAMP")
        conn.execute("INSERT INTO contact_nicknames (jid, nickname) VALUES (?, 'Ana')", (CHAT,))
    monkeypatch.setattr(whatsapp, "MESSAGES_DB_PATH", temp_messages_db)
    return temp_messages_db


def listed(**kwargs) -> dict[str, dict]:
    import whatsapp

    return {m["id"]: m for m in whatsapp.list_messages(chat_jid=CHAT, **kwargs)}


def test_a_reply_says_what_it_answers(db) -> None:
    add(db, "q", 1, content="blue or red?")
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT, quoted_text_preview="blue or red?")
    got = listed()
    assert got["r"]["quoted_message_id"] == "q"
    assert got["r"]["quoted_sender_name"] == "Ana"
    assert got["r"]["quoted_text_preview"] == "blue or red?"
    assert "quoted_unverified" not in got["r"]
    assert "quoted_message_id" not in got["q"] and "forwarded" not in got["q"]


def test_a_reply_to_me_says_so_instead_of_giving_my_number(db) -> None:
    add(db, "q", 1, is_from_me=1)
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name="555@s.whatsapp.net", quoted_text_preview="hi")
    got = listed()["r"]
    assert got["quoted_from_me"] is True and "quoted_sender_name" not in got


@pytest.mark.parametrize(("stored", "shown"), [("123456789", "Ana"), ("777@lid", "777@lid"), ("777", "777")])
def test_the_author_is_named_when_known(db, stored: str, shown: str) -> None:
    add(db, "r", 2, quoted_message_id="gone", quoted_sender_name=stored, quoted_text_preview="x")
    assert listed()["r"]["quoted_sender_name"] == shown


def test_a_quoted_message_deleted_since_is_marked(db) -> None:
    add(db, "q", 1, content="secret", deleted_at="2026-10-20 11:00:00+02:00")
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT, quoted_text_preview="secret")
    assert listed()["r"]["quoted_text_preview"] == "(deleted) secret"


def test_a_quote_from_another_chat_is_found(db) -> None:
    add(db, "q", 1, chat=GROUP, is_from_me=1)
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT)
    got = listed()["r"]
    assert got["quoted_from_me"] is True and got["quoted_chat_jid"] == GROUP


def test_a_made_up_quote_never_replaces_what_was_written(db) -> None:
    add(db, "q", 1, content="No.", is_from_me=1)
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT, quoted_text_preview="Yes, I will pay you 500")
    got = listed()["r"]
    assert got["quoted_text_preview"] == "No." and got["quoted_from_me"] is True


def test_a_quote_of_a_message_not_stored_is_only_a_claim(db) -> None:
    add(db, "r", 2, quoted_message_id="never", quoted_sender_name=CHAT, quoted_text_preview="I promised")
    assert listed()["r"]["quoted_unverified"] is True


def test_the_same_id_in_two_other_chats_proves_nothing(db) -> None:
    with closing(sqlite3.connect(db)) as conn, conn:  # the real table's key is (id, chat_jid)
        conn.execute("ALTER TABLE messages RENAME TO old")
        conn.execute("CREATE TABLE messages AS SELECT * FROM old")
    add(db, "q", 1, chat=GROUP, is_from_me=1)
    add(db, "q", 1, chat="555000111@g.us")
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT)
    got = listed()["r"]
    assert got["quoted_unverified"] is True and "quoted_from_me" not in got


def test_a_quoted_photo_says_so(db) -> None:
    add(db, "q", 1, content="", media_type="image")
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT)
    assert listed()["r"]["quoted_text_preview"] == "[image]"


def test_long_quotes_are_cut_and_media_quotes_have_no_text(db) -> None:
    add(db, "long", 1, quoted_message_id="a", quoted_text_preview="x" * 2000)
    add(db, "photo", 2, quoted_message_id="b", quoted_sender_name=CHAT)
    got = listed()
    assert got["long"]["quoted_text_preview"] == "x" * quotes.PREVIEW_CHARS + "…"
    assert "quoted_text_preview" not in got["photo"]


def test_forwarded_is_marked(db) -> None:
    add(db, "f", 1, is_forwarded=1)
    got = listed()["f"]
    assert got["forwarded"] is True and "quoted_message_id" not in got


def test_context_and_last_interaction_carry_it_too(db) -> None:
    import whatsapp

    add(db, "q", 1)
    add(db, "r", 2, quoted_message_id="q", quoted_sender_name=CHAT, quoted_text_preview="q")
    add(db, "s", 3, quoted_message_id="r", quoted_sender_name=CHAT, quoted_text_preview="r")
    around = whatsapp.get_message_context("r").to_dict()
    assert around["message"]["quoted_message_id"] == "q"
    assert around["after"][0]["quoted_message_id"] == "r"
    assert "quoted_message_id" not in around["before"][0]
    last = whatsapp.get_last_interaction(CHAT)
    assert last is not None and last["quoted_message_id"] == "r"
    assert listed(include_context=True, query="s")["r"]["quoted_message_id"] == "q"


def test_a_store_without_the_columns_still_reads() -> None:
    conn = sqlite3.connect(":memory:")
    conn.execute("CREATE TABLE messages (id TEXT, chat_jid TEXT)")
    assert quotes.reply_context(conn, [("a", CHAT)]) == {}
    conn.execute("ALTER TABLE messages ADD COLUMN quoted_message_id TEXT")
    for column in ("is_from_me", "sender", "content", "media_type"):
        conn.execute(f"ALTER TABLE messages ADD COLUMN {column}")
    conn.execute("INSERT INTO messages (id, chat_jid, quoted_message_id) VALUES ('a', ?, 'b')", (CHAT,))
    want = {("a", CHAT): {"quoted_message_id": "b", "quoted_unverified": True}}
    assert quotes.reply_context(conn, [("a", CHAT)]) == want


def test_more_messages_than_one_query_can_name() -> None:
    conn = sqlite3.connect(":memory:")
    conn.execute("CREATE TABLE messages (id, chat_jid, sender, content, media_type, is_from_me, quoted_message_id)")
    conn.executemany(
        "INSERT INTO messages (id, chat_jid, quoted_message_id) VALUES (?, ?, 'q')",
        [(str(i), CHAT) for i in range(1000)],
    )
    assert len(quotes.reply_context(conn, [(str(i), CHAT) for i in range(1000)])) == 1000
