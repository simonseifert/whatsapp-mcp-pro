"""What a message replies to, as the bridge stored it.

Without this an agent reading "yes, that one" cannot tell which message it answers. The bridge fills the columns when
a message arrives; messages stored before it did have none. Its `quoted_sender_name` column holds the author's JID (or,
for some replies sent from here, the bare number), not a name, so the name is looked up here.
"""

from __future__ import annotations

import sqlite3
from collections.abc import Iterable, Sequence
from typing import Any

from .changes import _columns, mark_content
from .naming import resolve_display_names

PREVIEW_CHARS = 200
_COLUMNS = ("quoted_message_id", "quoted_sender_name", "quoted_text_preview", "is_forwarded")
_BATCH = 400  # ids per query, under SQLite's variable limit


def _batches(ids: Iterable[str]) -> Iterable[list[str]]:
    unique = list(dict.fromkeys(ids))
    for i in range(0, len(unique), _BATCH):
        yield unique[i : i + _BATCH]


def _address_forms(sender: str) -> list[str]:
    return [sender] if "@" in sender else [f"{sender}@s.whatsapp.net", f"{sender}@lid"]


def reply_context(conn: sqlite3.Connection, keys: Sequence[tuple[str, str]]) -> dict[tuple[str, str], dict[str, Any]]:
    """Keys to merge into each message's dict, by (message id, chat JID); messages with nothing to add are left out."""
    cols = _columns(conn, "messages")
    if not keys or "quoted_message_id" not in cols:
        return {}
    select = ", ".join(c if c in cols else f"NULL AS {c}" for c in _COLUMNS)
    wanted = set(keys)
    rows: list[tuple[Any, ...]] = []
    for ids in _batches(k[0] for k in keys):
        marks = ",".join("?" * len(ids))
        rows += [
            row
            for row in conn.execute(f"SELECT id, chat_jid, {select} FROM messages WHERE id IN ({marks})", ids)
            if (row[0], row[1]) in wanted and (row[2] or row[5])
        ]

    # The quoted message itself. The quote inside a reply is only what its sender's app claims: a changed client can put
    # any words in anybody's mouth, mine included. So author and text come from the stored original.
    edited = "COALESCE(is_edited, 0)" if "is_edited" in cols else "0"
    deleted = "deleted_at" if "deleted_at" in cols else "NULL"
    originals: dict[str, dict[str, tuple[Any, ...]]] = {}
    for ids in _batches(row[2] for row in rows if row[2]):
        marks = ",".join("?" * len(ids))
        for original in conn.execute(
            f"SELECT id, chat_jid, sender, content, media_type, is_from_me, {edited}, {deleted}"
            f" FROM messages WHERE id IN ({marks})",
            ids,
        ):
            originals.setdefault(original[0], {})[original[1]] = original

    def original_of(quoted_id: str, chat: str) -> tuple[Any, ...] | None:
        """In the same chat, else the only message with that id ("reply privately" quotes another chat)."""
        found = originals.get(quoted_id, {})
        return found.get(chat) or (next(iter(found.values())) if len(found) == 1 else None)

    senders = {row[3] for row in rows if row[3]} | {
        o[2] for found in originals.values() for o in found.values() if o[2]
    }
    names = resolve_display_names(conn, {form for sender in senders for form in _address_forms(sender)})

    def name_of(sender: str) -> str:
        return next((names[f].name for f in _address_forms(sender) if f in names), sender)

    out: dict[tuple[str, str], dict[str, Any]] = {}
    for msg_id, chat, quoted_id, sender, text, forwarded in rows:
        entry: dict[str, Any] = {}
        if quoted_id:
            entry["quoted_message_id"] = quoted_id
            original = original_of(quoted_id, chat)
            if original is None:
                entry["quoted_unverified"] = True
                gone = was_edited = None
            else:
                _, original_chat, sender, text, media_type, mine, was_edited, gone = original
                text = text or (f"[{media_type}]" if media_type else None)
                if original_chat != chat:
                    entry["quoted_chat_jid"] = original_chat
                if mine:
                    entry["quoted_from_me"] = True
                    sender = None
            if sender:
                entry["quoted_sender_name"] = name_of(sender)
            if text and len(text) > PREVIEW_CHARS:
                text = text[:PREVIEW_CHARS] + "…"
            preview = mark_content(text, was_edited, gone)
            if preview:
                entry["quoted_text_preview"] = preview
        if forwarded:
            entry["forwarded"] = True
        out[(msg_id, chat)] = entry
    return out
