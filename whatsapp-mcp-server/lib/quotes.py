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

    # The quoted message itself, when stored: whether it was mine, and whether it has been deleted since.
    # The same chat is preferred, but "reply privately" quotes a message of another one.
    deleted = "deleted_at" if "deleted_at" in cols else "NULL"
    originals: dict[str, dict[str, tuple[bool, Any]]] = {}
    for ids in _batches(row[2] for row in rows if row[2]):
        marks = ",".join("?" * len(ids))
        for msg_id, chat, mine, gone in conn.execute(
            f"SELECT id, chat_jid, is_from_me, {deleted} FROM messages WHERE id IN ({marks})", ids
        ):
            originals.setdefault(msg_id, {})[chat] = (bool(mine), gone)

    names = resolve_display_names(conn, {form for row in rows if row[3] for form in _address_forms(row[3])})
    out: dict[tuple[str, str], dict[str, Any]] = {}
    for msg_id, chat, quoted_id, sender, text, forwarded in rows:
        entry: dict[str, Any] = {}
        if quoted_id:
            entry["quoted_message_id"] = quoted_id
            found = originals.get(quoted_id, {})
            mine, gone = found.get(chat) or (next(iter(found.values())) if len(found) == 1 else (False, None))
            if mine:
                entry["quoted_from_me"] = True
            elif sender:
                known = next((names[f] for f in _address_forms(sender) if f in names), None)
                entry["quoted_sender_name"] = known.name if known else sender
            if text and len(text) > PREVIEW_CHARS:
                text = text[:PREVIEW_CHARS] + "…"
            preview = mark_content(text, False, gone)
            if preview:
                entry["quoted_text_preview"] = preview
        if forwarded:
            entry["forwarded"] = True
        out[(msg_id, chat)] = entry
    return out
