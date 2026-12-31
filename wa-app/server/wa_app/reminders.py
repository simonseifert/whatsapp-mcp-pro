"""Reminders on a chat or one of its messages, and the "no reply needed" mark of the reply filter. Both live in app.db
only: nothing is written to the bridge or sent to WhatsApp.

A due reminder is pushed once and then stays listed as due until the user removes it, so a notification that never
arrived (phone off, push service down) does not lose it.
"""

import asyncio
import logging
import sqlite3
import time
from collections.abc import Callable
from dataclasses import asdict
from typing import Any, Protocol
from urllib.parse import quote

from . import appdb, notify, push, store
from .config import Settings

logger = logging.getLogger("wa_app.reminders")

CHECK_SECONDS = 15
MAX_REMINDERS = 200
MAX_AHEAD = 366 * 24 * 3600
PUSH_TTL = 24 * 3600  # a phone that was off overnight still gets it


class ReminderError(Exception):
    def __init__(self, status: int, message: str) -> None:
        super().__init__(message)
        self.status = status
        self.message = message


class _Hub(Protocol):
    def publish(self, name: str, data: dict[str, Any]) -> object: ...


def _about(ro: sqlite3.Connection, chat: store.ChatSummary, message_id: str | None) -> str | None:
    """One line of the message the reminder is on, or None for a chat reminder and a message that is gone."""
    found = store.get_message(ro, chat.jid, message_id) if message_id else None
    if found is None or found.deleted:
        return None
    line = notify.body_line(asdict(found))
    who = "You" if found.from_me else found.sender_name if chat.kind in store.GROUP_KINDS else None
    return f"{who}: {line}" if line and who else line


def create(
    ro: sqlite3.Connection, conn: sqlite3.Connection, jid: object, message_id: object, due_at: object, now: float
) -> dict[str, Any]:
    if not isinstance(jid, str) or not jid:
        raise ReminderError(422, "'chat_jid' is required")
    if message_id is not None and not isinstance(message_id, str):
        raise ReminderError(422, "'message_id' must be text")
    if not isinstance(due_at, int) or isinstance(due_at, bool):
        raise ReminderError(422, "'due_at' must be a time in seconds")
    if due_at <= now:
        raise ReminderError(422, "Pick a time in the future")
    if due_at > now + MAX_AHEAD:
        raise ReminderError(422, "A reminder can be at most a year away")
    chat = store.get_chat(ro, conn, jid)
    if chat is None:
        raise ReminderError(404, "Chat not found")
    if message_id is not None and store.get_message(ro, chat.jid, message_id) is None:
        raise ReminderError(404, "Message not found")
    if conn.execute("SELECT COUNT(*) FROM reminders").fetchone()[0] >= MAX_REMINDERS:
        raise ReminderError(409, f"You can have at most {MAX_REMINDERS} reminders")
    cur = conn.execute(
        "INSERT INTO reminders (chat_jid, message_id, due_at, created_at) VALUES (?, ?, ?, ?)",
        (chat.jid, message_id, due_at, int(now)),
    )
    return {"id": cur.lastrowid, "due_at": due_at}


def list_all(ro: sqlite3.Connection, conn: sqlite3.Connection, now: float) -> list[dict[str, Any]]:
    """Every reminder, soonest first, so the due ones lead."""
    out = []
    chats: dict[str, store.ChatSummary | None] = {}
    rows = conn.execute("SELECT id, chat_jid, message_id, due_at FROM reminders ORDER BY due_at, id").fetchall()
    for reminder_id, jid, message_id, due_at in rows:
        if jid not in chats:
            chats[jid] = store.get_chat(ro, conn, jid)
        chat = chats[jid]
        out.append(
            {
                "id": reminder_id,
                "chat_jid": chat.jid if chat else jid,
                "chat_name": chat.name if chat else "Unknown chat",
                "message_id": message_id,
                "about": _about(ro, chat, message_id) if chat else None,
                "due_at": due_at,
                "due": due_at <= now,
            }
        )
    return out


def delete(conn: sqlite3.Connection, reminder_id: int) -> None:
    if conn.execute("DELETE FROM reminders WHERE id = ?", (reminder_id,)).rowcount == 0:
        raise ReminderError(404, "Reminder not found")


def mark_no_reply(conn: sqlite3.Connection, chat: store.ChatSummary) -> None:
    """The chat leaves the reply filter until a newer message arrives. Kept as the last message's own time, not the
    clock's: one that arrived while the user was tapping still counts."""
    seen = store.parse_ts(chat.last_message.timestamp_iso)
    conn.execute(
        "INSERT INTO no_reply (chat_jid, at) VALUES (?, ?) ON CONFLICT(chat_jid) DO UPDATE SET at = excluded.at",
        (chat.jid, seen.timestamp() if seen else time.time()),
    )


class Reminders:
    """Fires due reminders. `run` belongs on the event loop; the reads and the push happen on a worker thread."""

    def __init__(
        self, settings: Settings, appconn: sqlite3.Connection, hub: _Hub, now: Callable[[], float] = time.time
    ) -> None:
        self.settings = settings
        self.appconn = appconn
        self.hub = hub
        self.now = now

    def fire_due(self) -> int:
        """Push every reminder that has come due. Each is claimed first, so a crash or a slow push never repeats it."""
        with appdb.db_lock:
            rows = self.appconn.execute(
                "UPDATE reminders SET fired_at = ? WHERE fired_at IS NULL AND due_at <= ?"
                " RETURNING id, chat_jid, message_id",
                (int(self.now()), int(self.now())),
            ).fetchall()
        for reminder_id, jid, message_id in rows:
            try:
                self._push(reminder_id, jid, message_id)
            except Exception as exc:  # one bad reminder must not stop the others; the type only, text may be quoted
                logger.warning("reminder push failed (%s)", type(exc).__name__)
        return len(rows)

    def _push(self, reminder_id: int, jid: str, message_id: str | None) -> None:
        chat, about = None, None
        try:
            ro = store.open_ro(self.settings)
        except sqlite3.OperationalError:  # no store right now: the reminder still goes out, without the name
            ro = None
        if ro is not None:
            try:
                with appdb.db_lock:
                    chat = store.get_chat(ro, self.appconn, jid)
                about = _about(ro, chat, message_id) if chat else None
            finally:
                ro.close()
        url = f"/chat/{quote(chat.jid if chat else jid, safe='')}"
        if about and message_id:
            url += f"?around={quote(message_id, safe='')}"
        payload = notify.fit(
            {
                "title": notify.cut(f"Reminder: {chat.name}" if chat else "Reminder", notify.MAX_TITLE),
                "body": about or "You wanted to come back to this chat.",
                "tag": f"reminder-{reminder_id}",
                "url": url,
            }
        )
        push.send(self.settings, self.appconn, payload, ttl=PUSH_TTL)

    async def run(self) -> None:
        while True:
            try:
                if await asyncio.to_thread(self.fire_due):
                    self.hub.publish("reminder", {})
            except asyncio.CancelledError:
                raise
            except Exception as exc:  # e.g. app.db locked by a backup: the next round tries again
                logger.warning("reminder check failed (%s)", type(exc).__name__)
            await asyncio.sleep(CHECK_SECONDS)
