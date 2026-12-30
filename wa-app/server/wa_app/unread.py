"""Unread counts for the chat list and the chat view: one definition of "unread".

Incoming, non-system, non-deleted messages after the read marker. The marker is the later of the phone's
(bridge chat_state.last_read_at) and the app's own (app.db read_state.read_at), so a chat read on either side is
read on both. With no marker at all: the incoming messages after bridge_state `read_tracking_since` (RFC3339; from then on the
bridge sees this device's read receipts, so "no marker" means "not read since") when that key exists, else the count
history sync reported (chat_state.history_unread_count), else 0.
`marked_unread` (the phone's manual "mark as unread" dot) is not part of the count; the chat list passes it through.
"""

import sqlite3
from collections.abc import Sequence
from datetime import UTC, datetime
from typing import TYPE_CHECKING

from . import appdb

if TYPE_CHECKING:
    from .store import _Conversation, _State


# The bridge stores poll votes and reactions as messages of their own. The chat view shows them on the message they
# belong to (poll_current_votes, message_reactions), never as bubbles, so they must not count as unread, be sent a
# receipt, push or become a chat's last message either. One definition, used everywhere.
#
# The marker is text, and people can type it too. So a row is a reaction only when it is nothing but the marker around
# emoji characters, with no media: hiding that can never hide words. For votes, whose text is free, the bridge makes a
# typed marker unlike its own (ExtractTextContent).
_EMOJI = "\u200d\ufe0f\u20e3\u00a9\u00ae\u203c-\u2bff\u3030\u303d\u3297\u3299\U0001f000-\U0001faff\U000e0020-\U000e007f"


def is_reaction(content: str = "content", media_type: str = "media_type") -> str:
    """SQL condition: the row is the bridge's copy of a reaction (an empty one is a reaction taken back)."""
    return (
        f"(COALESCE({media_type}, '') = '' AND {content} GLOB '[[]Reaction: *]'"
        f" AND substr({content}, 12, length({content}) - 12) NOT GLOB '*[^{_EMOJI}]*')"
    )


def shown(alias: str = "") -> str:
    content, media_type = f"{alias}content", f"{alias}media_type"
    vote = f"(COALESCE({media_type}, '') = '' AND {content} LIKE '[Poll Vote:%')"
    return f"({content} IS NULL OR NOT ({vote} OR {is_reaction(content, media_type)}))"


SHOWN = shown()


def _placeholders(items: Sequence[object]) -> str:
    return ",".join("?" * len(items))


def _later(a: datetime | None, b: datetime | None) -> datetime | None:
    if a is None or b is None:
        return a or b
    return max(a, b)


class UnreadCounter:
    def __init__(self, conn: sqlite3.Connection, appconn: sqlite3.Connection) -> None:
        self.conn = conn
        # The app's read markers, loaded once per pass (a handful of rows).
        self.app_read: dict[str, int] = {}
        self.app_opened: dict[str, int] = {}
        try:
            # The shared app.db connection hands a thread another thread's rows when used unlocked.
            with appdb.db_lock:
                marks = appconn.execute("SELECT chat_jid, read_at, opened_at FROM read_state").fetchall()
            for jid, at, opened in marks:
                if at is not None:
                    self.app_read[jid] = at
                if opened is not None:
                    self.app_opened[jid] = opened
        except sqlite3.OperationalError as exc:
            if "no such table" not in str(exc):  # only an app db without the table (a bare connection) is empty
                raise
        self.tracking_since: datetime | None = None
        try:
            from .store import parse_ts

            row = conn.execute("SELECT value FROM bridge_state WHERE key = 'read_tracking_since'").fetchone()
            self.tracking_since = parse_ts(row[0]) if row and row[0] else None
        except sqlite3.OperationalError:  # a store without bridge_state: no fallback bound
            pass
        columns = {row[1] for row in conn.execute("PRAGMA table_info(messages)")}
        self._not_deleted = "AND deleted_at IS NULL" if "deleted_at" in columns else ""

    def marker(self, forms: Sequence[str], last_read_at: str | None) -> datetime | None:
        from .store import parse_ts

        app = [self.app_read[f] for f in forms if f in self.app_read]
        return _later(parse_ts(last_read_at), datetime.fromtimestamp(max(app), UTC) if app else None)

    def dot(self, forms: Sequence[str], marked_unread: bool, changed_at: str | None) -> bool:
        """The phone's manual "mark as unread" dot, hidden once the app opened the chat after it was set."""
        if not marked_unread:
            return False
        opened = [self.app_opened[f] for f in forms if f in self.app_opened]
        if not opened:
            return True
        from .store import parse_ts

        changed = parse_ts(changed_at)
        return changed is not None and changed > datetime.fromtimestamp(max(opened), UTC)

    def count(self, forms: Sequence[str], last_read_at: str | None, history_unread: int | None) -> int:
        marker = self.marker(forms, last_read_at) or self.tracking_since
        if marker is None:
            return max(history_unread or 0, 0)
        bound = marker.isoformat(sep=" ")
        # The raw-string bound lets the (chat_jid, timestamp) index narrow the scan; the datetime() compare is
        # exact across the mixed UTC offsets the bridge stores.
        row = self.conn.execute(
            f"""
            SELECT COUNT(*) FROM messages
            WHERE chat_jid IN ({_placeholders(forms)})
              AND COALESCE(is_from_me, 0) = 0 AND COALESCE(is_system_message, 0) = 0 {self._not_deleted}
              AND {SHOWN}
              AND timestamp >= date(?, '-1 day') AND datetime(timestamp) > datetime(?)
            """,
            (*forms, bound, bound),
        ).fetchone()
        return int(row[0])


def conversation(conn: sqlite3.Connection, chat_jid: str) -> "tuple[_Conversation, _State] | None":
    from . import store

    for conv in store._conversations(conn):
        if chat_jid == conv.jid or chat_jid in conv.forms:
            return conv, store._states(conn, [conv]).get(conv.jid, store._State())
    return None


def read_marker(conn: sqlite3.Connection, appconn: sqlite3.Connection, chat_jid: str) -> datetime | None:
    """The later of the phone's and the app's read time for the chat (any of its JID forms); None when neither."""
    found = conversation(conn, chat_jid)
    if found is None:
        return None
    conv, state = found
    return UnreadCounter(conn, appconn).marker([conv.jid, *conv.forms], state.last_read_at)


def count(conn: sqlite3.Connection, appconn: sqlite3.Connection, chat_jid: str) -> int:
    """Unread incoming messages in the chat; 0 for an unknown chat."""
    found = conversation(conn, chat_jid)
    if found is None:
        return 0
    conv, state = found
    return UnreadCounter(conn, appconn).count([conv.jid, *conv.forms], state.last_read_at, state.history_unread)
