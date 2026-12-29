"""Contact and group info: what the info panel shows about one chat. Read-only; nothing here writes or sends."""

import logging
import sqlite3
from typing import Any

from . import mcp_lib, store

logger = logging.getLogger("wa-app")

PHOTOS = 9
PHOTO_SCAN = 60  # newest photos looked at to find PHOTOS that are stored: a missing one is never fetched for this
_PHONE = "@s.whatsapp.net"


def _directory(conn: sqlite3.Connection, jids: list[str]) -> dict[str, dict[str, Any]]:
    """The directory row of each person, keyed by every form it was asked under."""
    if not jids or not store._columns(conn, "identities"):
        return {}
    found: dict[str, dict[str, Any]] = {}
    for chunk in store._chunks(jids):
        marks = store._marks(chunk)
        for jid, lid, phone_jid, push_name, business in conn.execute(
            "SELECT jid, lid, phone_jid, push_name, COALESCE(is_business, 0) FROM identities"
            f" WHERE jid IN ({marks}) OR lid IN ({marks}) OR phone_jid IN ({marks})",
            [*chunk, *chunk, *chunk],
        ):
            row = {"phone_jid": phone_jid, "push_name": push_name, "business": bool(business)}
            for form in (jid, lid, phone_jid):
                # A second row for the same person must not hide a phone number the first one had.
                if form and not (form in found and found[form]["phone_jid"]):
                    found[form] = row
    return found


def _phone_jid(jid: str, directory: dict[str, dict[str, Any]]) -> str | None:
    if jid.endswith(_PHONE):
        return jid
    known = directory.get(jid, {}).get("phone_jid")
    return known if known and known.endswith(_PHONE) else None


def _in_store(conn: sqlite3.Connection, jids: list[str]) -> set[str]:
    """Those the store knows from a chat or a message: `store.direct_chat_for` can open them without a directory row."""
    known: set[str] = set()
    for chunk in store._chunks(jids):
        marks = store._marks(chunk)
        known.update(jid for (jid,) in conn.execute(f"SELECT jid FROM chats WHERE jid IN ({marks})", chunk))
        known.update(
            s for (s,) in conn.execute(f"SELECT DISTINCT sender FROM messages WHERE sender IN ({marks})", chunk)
        )
    return known


def _phone(phone_jid: str | None) -> str | None:
    return f"+{store._bare(phone_jid)}" if phone_jid else None


def photos(conn: sqlite3.Connection, jid: str) -> list[dict[str, str]]:
    """The newest photos of a chat that are already on disk."""
    forms = store._forms_of(conn, jid)
    deleted = " AND deleted_at IS NULL" if "deleted_at" in store._columns(conn, "messages") else ""
    folder = store._db_dir(conn)
    out: list[dict[str, str]] = []
    for mid, chat, filename in conn.execute(
        f"SELECT id, chat_jid, filename FROM messages WHERE chat_jid IN ({store._marks(forms)})"
        f" AND media_type = 'image'{deleted} ORDER BY julianday(timestamp) DESC LIMIT ?",
        [*forms, PHOTO_SCAN],
    ):
        if store._has_file(folder, forms, mid, filename):
            out.append({"id": mid, "chat_jid": chat})
            if len(out) == PHOTOS:
                break
    return out


def contact(conn: sqlite3.Connection, jid: str) -> dict[str, Any]:
    directory = _directory(conn, store._forms_of(conn, jid))
    row = directory.get(jid) or next(iter(directory.values()), {})
    return {
        "phone": _phone(_phone_jid(jid, directory) or row.get("phone_jid")),
        "push_name": row.get("push_name") or None,
        "business": bool(row.get("business")),
    }


def members(conn: sqlite3.Connection, jid: str, participants: list[dict[str, Any]]) -> list[dict[str, Any]]:
    """Members with names, me first, then admins, then by name. `chat_jid` is only set when a chat can be opened."""
    jids = [str(p["jid"]) for p in participants if p.get("jid")]
    directory = _directory(conn, jids)
    names = store.resolve_display_names(conn, jids) if jids else {}
    own = store._own_ids(conn, store._db_dir(conn), store._forms_of(conn, jid))
    known = directory.keys() | _in_store(conn, [j for j in jids if j.endswith(_PHONE) and j not in directory])
    rows: list[dict[str, Any]] = []
    for p in participants:
        member = str(p.get("jid") or "")
        if not member:
            continue
        phone_jid = _phone_jid(member, directory)
        me = store._bare(member) in own or (phone_jid is not None and store._bare(phone_jid) in own)
        push = directory.get(member, {}).get("push_name")
        name = names[member].name if member in names else None
        rows.append(
            {
                "jid": member,
                # WhatsApp marks a name the person chose for themselves with a tilde: it is not from the address book.
                "name": "You" if me else name or (f"~{push}" if push else None) or _phone(phone_jid) or "Unknown",
                "phone": _phone(phone_jid),
                "admin": bool(p.get("is_admin") or p.get("is_owner")),
                "me": me,
                "chat_jid": phone_jid if phone_jid in known and not me else None,
            }
        )
    rows.sort(key=lambda r: (not r["me"], not r["admin"], store._is_number_like(r["name"]), store.fold(r["name"])))
    return rows


def group(conn: sqlite3.Connection, jid: str) -> dict[str, Any]:
    """Description and members, through the bridge (blocking HTTP). Without them `members` is None, and `left` says
    whether that is because we are no longer in the group."""
    try:
        data = mcp_lib.group_info(jid)
    except mcp_lib.NotInGroup:
        return {"description": None, "members": None, "left": True}
    except Exception as exc:  # the type only: an error may quote names
        logger.warning("group info unavailable (%s)", type(exc).__name__)
        return {"description": None, "members": None, "left": False}
    return {
        "description": data.get("topic") or None,
        "members": members(conn, jid, data.get("participants") or []),
        "left": False,
    }
