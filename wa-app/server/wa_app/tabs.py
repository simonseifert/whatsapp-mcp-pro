"""The Calls and Communities tabs. Read-only: whatsmeow cannot place or answer a call."""

import sqlite3
from dataclasses import asdict
from typing import Any

from . import store

CALLS_PAGE = 50
_ALL = 100_000  # every chat: both tabs name chats from the whole list, archived ones too


def parse_calls_cursor(value: str | None) -> tuple[str, str] | None:
    """'<UTC time>|<call id>' as the call log hands it out; None for no cursor. Raises ValueError when bad."""
    if not value:
        return None
    stamp, sep, call_id = value.partition("|")
    if not sep or not call_id or store.parse_ts(stamp) is None:
        raise ValueError("bad cursor")
    return stamp, call_id


def calls(
    conn: sqlite3.Connection, appconn: sqlite3.Connection, *, before: str | None = None, limit: int = CALLS_PAGE
) -> tuple[list[dict[str, Any]], str | None]:
    """The bridge's call log, newest first, and the next page's cursor. A store older than the log has none."""
    cursor = parse_calls_cursor(before)
    if not store._columns(conn, "calls"):
        return [], None
    # datetime() first: the bridge stores local offsets, so the text itself does not sort by time.
    sql = (
        "SELECT * FROM (SELECT datetime(started_at) AS at, call_id, chat_jid, direction, is_video, outcome,"
        " started_at FROM calls)"
    )
    args: list[object] = []
    if cursor:
        sql += " WHERE at < ? OR (at = ? AND call_id < ?)"
        args = [cursor[0], cursor[0], cursor[1]]
    rows = conn.execute(sql + " ORDER BY at DESC, call_id DESC LIMIT ?", [*args, limit + 1]).fetchall()
    page = rows[:limit]
    index = store.conversation_index(conn)
    chats = {c.jid: c for c in store.list_chats_with_count(conn, appconn, archived=None, limit=_ALL)[0]}
    # A call from somebody who never wrote: no chat in the list, but the directory may know the name.
    strangers = {jid for row in page if (jid := index.get(row[2], row[2])) not in chats}
    names = store.resolve_display_names(conn, strangers)
    out = []
    for _, call_id, chat_jid, direction, is_video, outcome, started_at in page:
        jid = index.get(chat_jid, chat_jid)
        chat = chats.get(jid)
        started = store.parse_ts(started_at)
        out.append(
            {
                "id": call_id,
                "chat_jid": jid,
                "name": chat.name if chat else names[jid].name if jid in names else f"+{store._bare(jid)}",
                "kind": chat.kind if chat else "private",
                "avatar_url": f"/api/avatar/{jid}",
                "direction": direction,
                "video": bool(is_video),
                "outcome": outcome,
                "started_iso": started.isoformat() if started else str(started_at),
            }
        )
    return out, f"{page[-1][0]}|{page[-1][1]}" if len(rows) > limit else None


def communities(conn: sqlite3.Connection, appconn: sqlite3.Connection) -> list[dict[str, Any]]:
    """Each community with the groups in it: its announcements first, then the newest. Newest community first."""
    chats = [
        c
        for c in store.list_chats_with_count(conn, appconn, archived=None, limit=_ALL)[0]
        if c.kind in ("community_group", "announcement")
    ]
    info = store._group_info(conn, [c.jid for c in chats])
    chats.sort(key=lambda c: store._sort_key(c.last_message.timestamp_iso), reverse=True)
    found: dict[str, dict[str, Any]] = {}
    for chat in chats:
        parent = info.get(chat.jid, {}).get("community_jid")
        if not isinstance(parent, str) or not parent:
            continue  # an announce-only group outside any community
        entry = found.setdefault(
            parent,
            {
                "jid": parent,
                "name": chat.community_name or "Community",
                "avatar_url": f"/api/avatar/{parent}",
                "chats": [],
            },
        )
        entry["chats"].append(chat)
    for entry in found.values():
        entry["chats"] = [asdict(c) for c in sorted(entry["chats"], key=lambda c: c.kind != "announcement")]
    return list(found.values())
