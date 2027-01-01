import base64
import binascii
import fnmatch
import json
import ntpath
import os
import os.path
import posixpath
import re
import shutil
import sqlite3
import sys
import tempfile
import time
from collections.abc import Mapping
from contextlib import closing
from dataclasses import dataclass
from datetime import datetime
from pathlib import Path
from typing import Any

import requests

# Load .env file from project root - check multiple locations
try:
    from dotenv import load_dotenv

    # Try multiple locations for .env
    possible_paths = [
        Path(__file__).parent.parent / ".env",  # /app/.env (Docker)
        Path(__file__).parent.parent.parent / ".env",  # One more level up for local
        Path.cwd() / ".env",  # Current working directory
    ]

    for env_path in possible_paths:
        if env_path.exists():
            load_dotenv(env_path)
            break
except ImportError:
    pass  # python-dotenv not available, continue without it

import audio
from lib.bridge import _get_headers
from lib.changes import change_columns, change_flags, mark_content
from lib.chat_import import IMPORT_SENDER_PREFIX
from lib.idempotency import (
    TIMEOUT_ERROR,
    bridge_error,
    file_sha256,
    resolve_idempotency_key,
    was_replayed,
)
from lib.identity import Identity, directory_available, get_identity, list_identities
from lib.naming import SOURCE_USER, ensure_nickname_source_column, resolve_display_names
from lib.quotes import reply_context
from lib.utils import MESSAGES_DB_PATH, WHATSAPP_DB_PATH, canonical_chat_jid, logger, to_sql_utc

# Use environment variable for bridge host, default to localhost:8080 for development
# BRIDGE_HOST can be "hostname" (uses :8080) or "hostname:port" (uses specified port)
_bridge_host = os.getenv("BRIDGE_HOST", "localhost:8080")
if ":" not in _bridge_host:
    _bridge_host = f"{_bridge_host}:8080"
BRIDGE_HOST = _bridge_host
WHATSAPP_API_BASE_URL = f"http://{BRIDGE_HOST}/api"


def platform_temp_dir(platform: str | None = None, env: Mapping[str, str] | None = None) -> str:
    """The temp root shared with the bridge: /tmp on Linux, else the platform temp dir.

    Base64 uploads and converted audio are staged here for the bridge to read.
    On Windows this follows Go's GetTempPath order (TMP, TEMP, USERPROFILE), not
    Python's (TEMP before TMP), so both sides name the same directory; the bridge
    also allows both TMP and TEMP. MEDIA_ALLOWED_DIRS is the override for any other
    layout. Platform and env are parameters so every OS's logic is testable anywhere.
    """
    platform = sys.platform if platform is None else platform
    env = os.environ if env is None else env
    if platform.startswith("linux"):
        return "/tmp"
    if platform == "win32":
        for key in ("TMP", "TEMP", "USERPROFILE"):
            value = env.get(key, "")
            if ntpath.isabs(value):
                return value
    return tempfile.gettempdir()


def default_media_dirs(
    temp_dir: str, platform: str | None = None, env: Mapping[str, str] | None = None
) -> tuple[str, ...]:
    """Mirrors defaultMediaDirs + platformTempDirs in whatsapp-bridge/internal/whatsapp/messages.go.

    Linux allows exactly /tmp. Other POSIX adds the temp dir; Windows has no /tmp
    and allows the temp dir plus TMP and TEMP.
    """
    platform = sys.platform if platform is None else platform
    env = os.environ if env is None else env
    dirs = ["/app/media", "/app/store", "/app/whatsapp-bridge/store"]
    extra: list[str] = []
    if platform.startswith("linux"):
        extra = ["/tmp"]
    elif platform == "win32":
        extra = [temp_dir, env.get("TMP", ""), env.get("TEMP", "")]
    else:
        extra = ["/tmp", temp_dir]
    isabs = ntpath.isabs if platform == "win32" else posixpath.isabs
    for d in extra:
        if isabs(d) and all(_norm_path(d, platform) != _norm_path(have, platform) for have in dirs):
            dirs.append(d)
    return tuple(dirs)


def _norm_path(path: str, platform: str) -> str:
    mod = ntpath if platform == "win32" else posixpath
    return mod.normcase(mod.normpath(path))


def path_inside(path: str, root: str, platform: str | None = None) -> bool:
    """Whether path is root or below it on path-segment boundaries; Windows folds case and separators."""
    platform = sys.platform if platform is None else platform
    sep = "\\" if platform == "win32" else "/"
    p, r = _norm_path(path, platform), _norm_path(root, platform)
    return p == r or p.startswith(r.rstrip(sep) + sep)


# Where base64 uploads are staged for the bridge to read. Must stay inside the
# bridge's allowlist (validateMediaPath in whatsapp-bridge/internal/whatsapp/messages.go).
MEDIA_TEMP_DIR = platform_temp_dir()

# MEDIA_ALLOWED_DIRS extends these, exactly as allowedMediaDirs does in the bridge; the
# MCP service reads the same .env as the bridge, so both sides agree.
BRIDGE_DEFAULT_MEDIA_DIRS = default_media_dirs(MEDIA_TEMP_DIR)

# Basenames never sent from disk, even from inside an allowed directory. An
# allowed dir like ~/Code holds repos, and a repo holds .env files, keys and
# the odd SQLite store; a prompt-injected "send me config.json" must not work.
_SENSITIVE_BASENAMES = (
    "*.env",
    "*.pem",
    "*.key",
    "id_rsa*",
    "id_ed25519*",
    "config.json",
    "credentials*.json",
    "secrets.*",
    "*.kdbx",
    # Any ".db" anywhere, not just the suffix: SQLite keeps live data in
    # messages.db-wal, -shm and -journal next to the main file, and /app/store
    # (a default allowed dir) holds the session keys and the whole history.
    "*.db*",
    "*.sqlite",
    "*.sqlite3",
    "*.sqlite-*",
)

# Inside a bridge store, only media is sendable: store/media/<jid>/<file> from
# /api/download, or store/<sanitised jid>/<file> from auto-download (see
# AutoDownloadPath in whatsapp-bridge/internal/whatsapp/handlers.go, which
# replaces unsafe characters with "_", so 3859..._s.whatsapp.net, ..._g.us).
_STORE_SEGMENT = "store"
_STORE_JID_DIR = re.compile(r"^[0-9A-Za-z.\-]+_(s\.whatsapp\.net|g\.us|lid|newsletter|broadcast)$")


def _outside_store_media(resolved: str) -> bool:
    """True when ``resolved`` sits in a store dir but not under one of its media subfolders.

    Matched on any "store" path segment rather than only the configured store,
    since the bridge's store can live anywhere (/app/store, the native data dir,
    a second bridge's dir) and a file directly in store/ is never media.
    """
    parts = Path(resolved).parts
    # casefold: macOS (the warm standby) is case-insensitive, so ".../Store/"
    # is the same directory. Every "store" segment is checked, not just the
    # first, so store/media/x/store/pair-qr.txt is refused too.
    for i, part in enumerate(parts):
        if part.casefold() != _STORE_SEGMENT:
            continue
        below = parts[i + 1 :]
        # At least <subfolder>/<file>: nothing directly in store/ is media.
        if len(below) < 2:
            return True
        if not (below[0].casefold() == "media" or _STORE_JID_DIR.match(below[0])):
            return True
    return False


def _allowed_media_dirs() -> list[str]:
    """The bridge's media allowlist: built-in defaults plus MEDIA_ALLOWED_DIRS."""
    dirs = list(BRIDGE_DEFAULT_MEDIA_DIRS)
    for extra in os.getenv("MEDIA_ALLOWED_DIRS", "").split(","):
        if extra.strip():
            dirs.append(extra.strip())
    return dirs


def _is_sensitive_name(name: str) -> bool:
    lowered = name.lower()
    return any(fnmatch.fnmatchcase(lowered, pattern) for pattern in _SENSITIVE_BASENAMES)


MEDIA_UNAVAILABLE = "Media file not found or not allowed"


def validate_outgoing_media_path(media_path: str) -> str:
    """Check a caller-supplied path may be sent, and return it with symlinks resolved.

    The bridge enforces its own allowlist, but only on the path it is handed.
    send_audio_message converts to a fresh file under the temp dir first, so the bridge
    only ever saw the temp-dir output and any readable file on the box could be
    sent as a voice note. Validating the source here closes that, and repeating
    it in send_file is defence in depth for the bridge's check.

    Raises:
        ValueError: when the path is outside the allowlist or names a file that
            looks like a secret.
    """
    resolved = os.path.realpath(media_path)

    # Check both names: a harmless-looking symlink can point at a key, and a
    # sensitive-looking link name is refused even if its target is benign.
    for name in (os.path.basename(media_path), os.path.basename(resolved)):
        if _is_sensitive_name(name):
            raise ValueError(f"Refusing to send {name!r}: it looks like a secret or a database")

    if _outside_store_media(resolved):
        raise ValueError("Refusing to send from a WhatsApp store outside its media folders")

    # Kept as the bridge's development escape hatch for the directory check
    # only; the secret-name refusal above still applies.
    if os.getenv("DISABLE_PATH_CHECK") == "true":
        if any(part.startswith(".") for part in Path(resolved).parts[1:]):
            raise ValueError("Refusing to send from a hidden file or directory")
        return resolved

    for allowed in _allowed_media_dirs():
        root = os.path.realpath(os.path.abspath(allowed))
        # Path-segment match, so /tmproot is not inside /tmp; case-folded on Windows.
        if not path_inside(resolved, root):
            continue
        # Hidden segments are judged below the allowed root only: an operator
        # who allowlists a dotted directory meant it, but ~/Code being allowed
        # must not open ~/Code/app/.git or ~/Code/.ssh-backup.
        relative = Path(os.path.relpath(resolved, root))
        if any(part.startswith(".") for part in relative.parts if part != "."):
            continue
        return resolved

    raise ValueError(
        f"Media path {media_path!r} is outside the allowed directories "
        f"(bridge defaults plus MEDIA_ALLOWED_DIRS) or inside a hidden directory"
    )


@dataclass
class Message:
    timestamp: datetime
    sender: str
    content: str
    is_from_me: bool
    chat_jid: str
    id: str
    chat_name: str | None = None
    media_type: str | None = None
    filename: str | None = None
    file_length: int | None = None
    sender_name: str | None = None  # resolved display name (nickname first), when one is known
    sender_name_source: str | None = None  # user, agent_inferred (shown "(unverified)"), address_book, ...
    is_edited: bool = False  # content is the latest edit; see get_message_edits
    deleted_at: str | None = None  # revoked ("deleted for everyone"); content kept
    context: dict[str, Any] | None = None  # what it replies to and whether it was forwarded; see lib/quotes.py

    def __post_init__(self) -> None:
        # sender and content come straight from the store, where a stand-in
        # row (a revoke or edit of a message never stored), an import or an
        # older bridge may have left NULL. Every reader treats them as text.
        self.sender = self.sender or ""
        self.content = self.content or ""

    def to_dict(self) -> dict[str, Any]:
        """Convert Message to dictionary for structured output."""
        result: dict[str, Any] = {
            "id": self.id,
            "chat_jid": self.chat_jid,
            "chat_name": self.chat_name,
            "sender": self.sender,
            "content": mark_content(self.content, self.is_edited, self.deleted_at),
            "timestamp": self.timestamp.isoformat() if self.timestamp else None,
            "is_from_me": self.is_from_me,
            "media_type": self.media_type,
            **change_flags(self.is_edited, self.deleted_at),
        }
        if self.sender_name:
            result["sender_name"] = self.sender_name
            result["sender_name_source"] = self.sender_name_source
        # Include media metadata if present
        if self.media_type:
            result["filename"] = self.filename
            result["file_length"] = self.file_length
        if self.context:
            result.update(self.context)
        return result


@dataclass
class Chat:
    jid: str
    name: str | None
    last_message_time: datetime | None
    last_message: str | None = None
    last_message_id: str | None = None
    last_sender: str | None = None
    last_is_from_me: bool | None = None

    @property
    def is_group(self) -> bool:
        """Determine if chat is a group based on JID pattern."""
        return self.jid.endswith("@g.us")

    def to_dict(self) -> dict[str, Any]:
        """Convert Chat to dictionary for structured output."""
        return {
            "jid": self.jid,
            "name": self.name,
            "is_group": self.is_group,
            "last_message_time": self.last_message_time.isoformat() if self.last_message_time else None,
            "last_message": self.last_message,
            "last_message_id": self.last_message_id,
            "last_sender": self.last_sender,
            "last_is_from_me": self.last_is_from_me,
        }


def _resolve_equivalent_jids(jid: str) -> list[str]:
    """Resolve a JID to its LID/phone equivalent(s) using whatsmeow_lid_map.

    WhatsApp migrated one-to-one chats to LID addressing. A single conversation
    can be split across two chat_jid values in messages.db:
      - Phone format: 34663060433@s.whatsapp.net
      - LID format:   154713345548441@lid

    Returns a list including the original JID plus any equivalent found.
    Groups (@g.us) and unknown suffixes pass through unchanged.
    """
    if "@" not in jid:
        return [jid]
    bare, suffix = jid.split("@", 1)
    if suffix not in ("s.whatsapp.net", "lid"):
        return [jid]
    try:
        conn = sqlite3.connect(WHATSAPP_DB_PATH)
        cursor = conn.cursor()
        if suffix == "s.whatsapp.net":
            row = cursor.execute("SELECT lid FROM whatsmeow_lid_map WHERE pn = ?", (bare,)).fetchone()
            if row:
                return [jid, f"{row[0]}@lid"]
        else:
            row = cursor.execute("SELECT pn FROM whatsmeow_lid_map WHERE lid = ?", (bare,)).fetchone()
            if row:
                return [jid, f"{row[0]}@s.whatsapp.net"]
        return [jid]
    except sqlite3.Error:
        return [jid]
    finally:
        if "conn" in locals():
            conn.close()


@dataclass
class Contact:
    phone_number: str
    name: str | None
    jid: str
    first_name: str | None = None
    full_name: str | None = None
    push_name: str | None = None
    business_name: str | None = None
    nickname: str | None = None  # User-defined nickname

    def to_dict(self) -> dict[str, Any]:
        """Convert Contact to dictionary for structured output."""
        return {
            "jid": self.jid,
            "phone_number": self.phone_number,
            "name": self.name,
            "first_name": self.first_name,
            "full_name": self.full_name,
            "push_name": self.push_name,
            "business_name": self.business_name,
            "nickname": self.nickname,
        }


@dataclass
class MessageContext:
    message: Message
    before: list[Message]
    after: list[Message]

    def to_dict(self) -> dict[str, Any]:
        """Convert MessageContext to dictionary."""
        return {
            "message": self.message.to_dict(),
            "before": [message.to_dict() for message in self.before],
            "after": [message.to_dict() for message in self.after],
        }


def _has_column(cursor: sqlite3.Cursor, table: str, column: str) -> bool:
    """Whether a column exists — stores migrate at their own pace."""
    try:
        return any(row[1] == column for row in cursor.execute(f"PRAGMA table_info({table})").fetchall())
    except sqlite3.Error:
        return False


def _identity_to_contact(identity: Identity) -> Contact:
    """Adapt a directory row to the legacy Contact shape.

    Contact predates the directory and is what the existing contact tools
    return; keeping the shape means the directory can back them without any
    caller noticing. The JID stays canonical, so a reply goes to the identity
    the rest of the store keys on.
    """
    return Contact(
        phone_number=identity.phone or identity.jid.split("@")[0],
        name=identity.display_name,
        jid=identity.jid,
        first_name=identity.first_name,
        full_name=identity.full_name,
        push_name=identity.push_name,
        business_name=identity.business_name,
        nickname=identity.nickname,
    )


def get_sender_name(sender_jid: str) -> str:
    """Get the best available name for a sender using both contact and chat data."""
    try:
        # Nickname first, then the directory, which already merged the LID and
        # phone-JID halves of this person: a sender seen only as a LID still
        # gets their address-book name, and a nickname set on either half counts.
        with closing(sqlite3.connect(MESSAGES_DB_PATH)) as names_conn:
            resolved = resolve_display_names(names_conn, [sender_jid]).get(sender_jid)
        if resolved:
            return resolved.name

        # Try to get rich contact information from WhatsApp store
        whatsapp_conn = sqlite3.connect(WHATSAPP_DB_PATH)
        whatsapp_cursor = whatsapp_conn.cursor()

        # Look for contact in WhatsApp contacts
        whatsapp_cursor.execute(
            """
            SELECT first_name, full_name, push_name, business_name
            FROM whatsmeow_contacts
            WHERE their_jid = ?
            LIMIT 1
        """,
            (sender_jid,),
        )

        contact_result = whatsapp_cursor.fetchone()
        whatsapp_conn.close()

        if contact_result:
            first_name, full_name, push_name, business_name = contact_result
            # Return the best available name
            return full_name or push_name or first_name or business_name or sender_jid

        # Fall back to chat database
        messages_conn = sqlite3.connect(MESSAGES_DB_PATH)
        messages_cursor = messages_conn.cursor()

        # First try matching by exact JID
        messages_cursor.execute(
            """
            SELECT name
            FROM chats
            WHERE jid = ?
            LIMIT 1
        """,
            (sender_jid,),
        )

        result = messages_cursor.fetchone()

        # If no result, try looking for the number within JIDs
        if not result:
            # Extract the phone number part if it's a JID
            if "@" in sender_jid:
                phone_part = sender_jid.split("@")[0]
            else:
                phone_part = sender_jid

            messages_cursor.execute(
                """
                SELECT name
                FROM chats
                WHERE jid LIKE ? ESCAPE '\\'
                LIMIT 1
            """,
                (f"%{_like_escape(phone_part)}%",),
            )

            result = messages_cursor.fetchone()

        if result and result[0]:
            return result[0]
        else:
            return sender_jid

    except sqlite3.Error as e:
        logger.error(f"Database error while getting sender name: {e}")
        return sender_jid
    finally:
        # whatsapp_conn is also closed inline on the happy path; this covers the
        # exception path so a failing whatsmeow query doesn't leak the handle.
        for _conn_name in ("messages_conn", "whatsapp_conn"):
            _conn = locals().get(_conn_name)
            if _conn is not None:
                try:
                    _conn.close()
                except sqlite3.Error:
                    pass


def _attach_context(conn: sqlite3.Connection, messages: list[Message]) -> None:
    """Fill in what each message replies to, in one batch."""
    found = reply_context(conn, [(m.id, m.chat_jid) for m in messages])
    for m in messages:
        m.context = found.get((m.id, m.chat_jid))


def format_message(message: Message, show_chat_info: bool = True) -> str:
    """Print a single message with consistent formatting."""
    output = ""

    if show_chat_info and message.chat_name:
        output += f"[{message.timestamp:%Y-%m-%d %H:%M:%S}] Chat: {message.chat_name} "
    else:
        output += f"[{message.timestamp:%Y-%m-%d %H:%M:%S}] "

    content_prefix = ""
    if hasattr(message, "media_type") and message.media_type:
        content_prefix = f"[{message.media_type} - Message ID: {message.id} - Chat JID: {message.chat_jid}] "

    try:
        sender_name = get_sender_name(message.sender) if not message.is_from_me else "Me"
        output += f"From: {sender_name}: {content_prefix}{message.content}\n"
    except Exception as e:
        logger.error(f"Error formatting message: {e}")
    return output


def format_messages_list(messages: list[Message], show_chat_info: bool = True) -> str:
    output = ""
    if not messages:
        output += "No messages to display."
        return output

    for message in messages:
        output += format_message(message, show_chat_info)
    return output


def list_messages(
    after: str | None = None,
    before: str | None = None,
    sender_phone_number: str | None = None,
    chat_jid: str | None = None,
    query: str | None = None,
    limit: int = 20,
    page: int = 0,
    include_context: bool = False,
    context_before: int = 1,
    context_after: int = 1,
) -> list[dict[str, Any]]:
    """Get messages matching the specified criteria with optional context.

    Returns a list of message dictionaries with structured data.
    """
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        # Build base query - include filename and file_length for media metadata
        query_parts = [
            "SELECT messages.timestamp, messages.sender, chats.name, messages.content, messages.is_from_me, chats.jid, messages.id, messages.media_type, messages.filename, messages.file_length, "
            + change_columns(conn)
            + " FROM messages"
        ]
        query_parts.append("JOIN chats ON messages.chat_jid = chats.jid")
        where_clauses = []
        params: list[Any] = []

        # Add filters
        # Compared in UTC via datetime(): the stored text is "YYYY-MM-DD
        # HH:MM:SS+02:00", and a string compare against a bound with a "T" or
        # another offset silently drops or admits hours of messages.
        if after:
            try:
                after_utc = to_sql_utc(after)
            except ValueError:
                raise ValueError(f"Invalid date format for 'after': {after}. Please use ISO-8601 format.")
            where_clauses.append("datetime(messages.timestamp) > ?")
            params.append(after_utc)

        if before:
            try:
                before_utc = to_sql_utc(before)
            except ValueError:
                raise ValueError(f"Invalid date format for 'before': {before}. Please use ISO-8601 format.")
            where_clauses.append("datetime(messages.timestamp) < ?")
            params.append(before_utc)

        if sender_phone_number:
            forms = _sender_forms(sender_phone_number)
            where_clauses.append(f"messages.sender IN ({','.join('?' * len(forms))})")
            params.extend(forms)

        if chat_jid:
            # A merged LID's messages now live under its twin; follow the
            # merge, and keep the original too for a chat still split because
            # its LID mapping has not landed yet.
            canonical = canonical_chat_jid(conn, chat_jid)
            equiv = sorted({chat_jid, *_resolve_equivalent_jids(canonical)})
            ph = ",".join("?" * len(equiv))
            where_clauses.append(f"messages.chat_jid IN ({ph})")
            params.extend(equiv)

        if query:
            where_clauses.append("LOWER(messages.content) LIKE LOWER(?)")
            params.append(f"%{query}%")

        if where_clauses:
            query_parts.append("WHERE " + " AND ".join(where_clauses))

        # Add pagination
        offset = page * limit
        query_parts.append("ORDER BY datetime(messages.timestamp) DESC")
        query_parts.append("LIMIT ? OFFSET ?")
        params.extend([limit, offset])

        cursor.execute(" ".join(query_parts), tuple(params))
        messages = cursor.fetchall()

        result = []
        for msg in messages:
            message = Message(
                timestamp=datetime.fromisoformat(msg[0]),
                sender=msg[1],
                chat_name=msg[2],
                content=msg[3],
                is_from_me=msg[4],
                chat_jid=msg[5],
                id=msg[6],
                media_type=msg[7],
                filename=msg[8],
                file_length=msg[9],
                is_edited=bool(msg[10]),
                deleted_at=msg[11],
            )
            result.append(message)

        # Names in one batch rather than a lookup per row. A nickname also
        # replaces a one-to-one chat's stored name, which is often just the number.
        names = resolve_display_names(conn, {m.sender for m in result if not m.is_from_me})
        dm_nicks = resolve_display_names(
            conn, {m.chat_jid for m in result if not m.chat_jid.endswith("@g.us")}, nickname_only=True
        )
        for message in result:
            if not message.is_from_me:
                resolved = names.get(message.sender)
                if resolved:
                    message.sender_name, message.sender_name_source = resolved
                elif (message.sender or "").startswith(IMPORT_SENDER_PREFIX):
                    # A name from a chat export that could not be tied to a
                    # JID: show it, but labelled as the export's word only.
                    message.sender_name = message.sender[len(IMPORT_SENDER_PREFIX) :]
                    message.sender_name_source = "chat_export"
            if message.chat_jid in dm_nicks:
                message.chat_name = dm_nicks[message.chat_jid].name
        _attach_context(conn, result)

        if include_context and result:
            # Add context for each message
            messages_with_context = []
            seen_ids = set()
            for msg in result:
                context = get_message_context(msg.id, context_before, context_after)
                for ctx_msg in context.before:
                    if ctx_msg.id not in seen_ids:
                        messages_with_context.append(ctx_msg.to_dict())
                        seen_ids.add(ctx_msg.id)
                if context.message.id not in seen_ids:
                    messages_with_context.append(context.message.to_dict())
                    seen_ids.add(context.message.id)
                for ctx_msg in context.after:
                    if ctx_msg.id not in seen_ids:
                        messages_with_context.append(ctx_msg.to_dict())
                        seen_ids.add(ctx_msg.id)
            return messages_with_context

        # Return messages as list of dicts
        return [msg.to_dict() for msg in result]

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        if "conn" in locals():
            conn.close()


def get_message_context(message_id: str, before: int = 5, after: int = 5) -> MessageContext:
    """Get context around a specific message."""
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        changes = change_columns(conn)
        # Get the target message first
        cursor.execute(
            f"""
            SELECT messages.timestamp, messages.sender, chats.name, messages.content, messages.is_from_me, chats.jid, messages.id, messages.chat_jid, messages.media_type, messages.filename, messages.file_length, {changes}
            FROM messages
            JOIN chats ON messages.chat_jid = chats.jid
            WHERE messages.id = ?
        """,
            (message_id,),
        )
        msg_data = cursor.fetchone()

        if not msg_data:
            raise ValueError(f"Message with ID {message_id} not found")

        target_message = Message(
            timestamp=datetime.fromisoformat(msg_data[0]),
            sender=msg_data[1],
            chat_name=msg_data[2],
            content=msg_data[3],
            is_from_me=msg_data[4],
            chat_jid=msg_data[5],
            id=msg_data[6],
            media_type=msg_data[8],
            filename=msg_data[9],
            file_length=msg_data[10],
            is_edited=bool(msg_data[11]),
            deleted_at=msg_data[12],
        )

        # Get messages before. Compared through datetime() because one chat's
        # history mixes offsets (+01:00 in winter, +02:00 in summer), and as
        # text those misorder across the DST change.
        cursor.execute(
            f"""
            SELECT messages.timestamp, messages.sender, chats.name, messages.content, messages.is_from_me, chats.jid, messages.id, messages.media_type, messages.filename, messages.file_length, {changes}
            FROM messages
            JOIN chats ON messages.chat_jid = chats.jid
            WHERE messages.chat_jid = ? AND datetime(messages.timestamp) < datetime(?)
            ORDER BY datetime(messages.timestamp) DESC
            LIMIT ?
        """,
            (msg_data[7], msg_data[0], before),
        )

        before_messages = []
        for msg in cursor.fetchall():
            before_messages.append(
                Message(
                    timestamp=datetime.fromisoformat(msg[0]),
                    sender=msg[1],
                    chat_name=msg[2],
                    content=msg[3],
                    is_from_me=msg[4],
                    chat_jid=msg[5],
                    id=msg[6],
                    media_type=msg[7],
                    filename=msg[8],
                    file_length=msg[9],
                    is_edited=bool(msg[10]),
                    deleted_at=msg[11],
                )
            )

        # Get messages after
        cursor.execute(
            f"""
            SELECT messages.timestamp, messages.sender, chats.name, messages.content, messages.is_from_me, chats.jid, messages.id, messages.media_type, messages.filename, messages.file_length, {changes}
            FROM messages
            JOIN chats ON messages.chat_jid = chats.jid
            WHERE messages.chat_jid = ? AND datetime(messages.timestamp) > datetime(?)
            ORDER BY datetime(messages.timestamp) ASC
            LIMIT ?
        """,
            (msg_data[7], msg_data[0], after),
        )

        after_messages = []
        for msg in cursor.fetchall():
            after_messages.append(
                Message(
                    timestamp=datetime.fromisoformat(msg[0]),
                    sender=msg[1],
                    chat_name=msg[2],
                    content=msg[3],
                    is_from_me=msg[4],
                    chat_jid=msg[5],
                    id=msg[6],
                    media_type=msg[7],
                    filename=msg[8],
                    file_length=msg[9],
                    is_edited=bool(msg[10]),
                    deleted_at=msg[11],
                )
            )

        _attach_context(conn, [*before_messages, target_message, *after_messages])
        return MessageContext(message=target_message, before=before_messages, after=after_messages)

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        raise
    finally:
        if "conn" in locals():
            conn.close()


def list_chats(
    query: str | None = None,
    limit: int = 20,
    page: int = 0,
    include_last_message: bool = True,
    sort_by: str = "last_active",
) -> list[dict[str, Any]]:
    """Get chats matching the specified criteria."""
    logger.debug(f"Database path: {MESSAGES_DB_PATH}")
    logger.debug(f"Database exists: {os.path.exists(MESSAGES_DB_PATH)}")

    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        # Debug: Check if tables exist
        cursor.execute("SELECT name FROM sqlite_master WHERE type='table';")
        tables = cursor.fetchall()
        logger.debug(f"Available tables: {tables}")

        # Debug: Check row counts
        try:
            cursor.execute("SELECT COUNT(*) FROM chats")
            chat_count = cursor.fetchone()[0]
            logger.debug(f"Total chats in database: {chat_count}")
        except Exception as e:
            logger.debug(f"Error counting chats: {e}")

        # Build base query.
        # Always join the latest message per chat to avoid SELECT/JOIN drift when
        # include_last_message=False (regression in issue #39).
        query_parts = [
            """
            SELECT
                chats.jid,
                chats.name,
                chats.last_message_time,
                lm.content as last_message,
                lm.id as last_message_id,
                lm.sender as last_sender,
                lm.is_from_me as last_is_from_me
            FROM chats
            LEFT JOIN (
                SELECT
                    chat_jid,
                    content,
                    id,
                    sender,
                    is_from_me,
                    ROW_NUMBER() OVER (
                        PARTITION BY chat_jid
                        ORDER BY datetime(timestamp) DESC, id DESC
                    ) as rn
                FROM messages
            ) lm ON chats.jid = lm.chat_jid AND lm.rn = 1
            """
        ]

        where_clauses = []
        params: list[Any] = []

        if query:
            where_clauses.append("(LOWER(chats.name) LIKE LOWER(?) OR chats.jid LIKE ?)")
            params.extend([f"%{query}%", f"%{query}%"])
            if cursor.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='contact_nicknames'").fetchone():
                # A chat found by the local name the user gave it, not only by
                # the name WhatsApp stored.
                where_clauses[-1] = (
                    "(LOWER(chats.name) LIKE LOWER(?) OR chats.jid LIKE ? OR chats.jid IN ("
                    "SELECT jid FROM contact_nicknames WHERE LOWER(nickname) LIKE LOWER(?)))"
                )
                params.append(f"%{query}%")

        # A merged chat's messages now live under its twin; listing both would
        # show the same conversation twice, once of them empty.
        if _has_column(cursor, "chats", "merged_into"):
            # COALESCE because the bridge reads NULL and '' alike as "not merged".
            where_clauses.append("COALESCE(chats.merged_into, '') = ''")

        if where_clauses:
            query_parts.append("WHERE " + " AND ".join(where_clauses))

        # Add sorting
        order_by = "chats.last_message_time DESC" if sort_by == "last_active" else "chats.name"
        query_parts.append(f"ORDER BY {order_by}")

        # Add pagination
        offset = (page) * limit
        query_parts.append("LIMIT ? OFFSET ?")
        params.extend([limit, offset])

        cursor.execute(" ".join(query_parts), tuple(params))
        chats = cursor.fetchall()
        nicknames = resolve_display_names(
            conn, {row[0] for row in chats if not row[0].endswith("@g.us")}, nickname_only=True
        )

        result = []
        for chat_data in chats:
            last_message = chat_data[3] if include_last_message else None
            last_message_id = chat_data[4] if include_last_message else None
            last_sender = chat_data[5] if include_last_message else None
            last_is_from_me = chat_data[6] if include_last_message else None

            chat = Chat(
                jid=chat_data[0],
                name=nicknames[chat_data[0]].name if chat_data[0] in nicknames else chat_data[1],
                last_message_time=datetime.fromisoformat(chat_data[2]) if chat_data[2] else None,
                last_message=last_message,
                last_message_id=last_message_id,
                last_sender=last_sender,
                last_is_from_me=last_is_from_me,
            )
            result.append(chat.to_dict())

        return result

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        if "conn" in locals():
            conn.close()


def search_contacts(query: str) -> list[dict[str, Any]]:
    """Search contacts by name or phone number using both WhatsApp contacts and chat data."""
    # The directory holds one row per person instead of the contact store's two,
    # so it does not return the same human twice under two different names.
    if directory_available():
        matches = list_identities(query=query, kind="user", sort_by="name", limit=50)
        if matches:
            return [_identity_to_contact(identity).to_dict() for identity in matches]

    try:
        # Connect to both databases
        whatsapp_conn = sqlite3.connect(WHATSAPP_DB_PATH)
        whatsapp_cursor = whatsapp_conn.cursor()

        # Split query into characters to support partial matching
        search_pattern = "%" + query + "%"

        # Query WhatsApp contacts database for rich contact information
        whatsapp_cursor.execute(
            """
            SELECT DISTINCT
                their_jid,
                first_name,
                full_name,
                push_name,
                business_name
            FROM whatsmeow_contacts
            WHERE
                (LOWER(COALESCE(first_name, '')) LIKE LOWER(?) OR
                 LOWER(COALESCE(full_name, '')) LIKE LOWER(?) OR
                 LOWER(COALESCE(push_name, '')) LIKE LOWER(?) OR
                 LOWER(COALESCE(business_name, '')) LIKE LOWER(?) OR
                 LOWER(their_jid) LIKE LOWER(?))
                AND their_jid NOT LIKE '%@g.us'
            ORDER BY
                CASE
                    WHEN full_name IS NOT NULL AND full_name != '' THEN full_name
                    WHEN push_name IS NOT NULL AND push_name != '' THEN push_name
                    WHEN first_name IS NOT NULL AND first_name != '' THEN first_name
                    ELSE their_jid
                END
            LIMIT 50
        """,
            (search_pattern, search_pattern, search_pattern, search_pattern, search_pattern),
        )
        whatsapp_contacts = whatsapp_cursor.fetchall()
        result = []
        # If whatsapp_contacts is not empty, use only those
        for contact_data in whatsapp_contacts:
            jid = contact_data[0]
            phone_number = jid.split("@")[0] if "@" in jid else jid
            # Determine best display name
            first_name = contact_data[1]
            full_name = contact_data[2]
            push_name = contact_data[3]
            business_name = contact_data[4]
            display_name = full_name or push_name or first_name or business_name or phone_number
            contact = Contact(
                phone_number=phone_number,
                name=display_name,
                jid=jid,
                first_name=first_name,
                full_name=full_name,
                push_name=push_name,
                business_name=business_name,
            )
            result.append(contact.to_dict())
        return result

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        if "whatsapp_conn" in locals():
            whatsapp_conn.close()


def _like_escape(value: str) -> str:
    """Escape LIKE wildcards in user input.

    These phone-fallback lookups interpolate the caller's string into a
    %...% pattern; without escaping, an input of "%" or "_" matches an
    essentially arbitrary chat and gets returned as *the* match for that
    "phone number". Pair with ESCAPE '\\' in the query.
    """
    return value.replace("\\", "\\\\").replace("%", "\\%").replace("_", "\\_")


def _sender_forms(handle: str) -> list[str]:
    """Every way the messages table might spell this contact as a sender.

    Senders were stored as whatever the wire delivered at the time: bare
    numbers, {phone}@s.whatsapp.net, or {id}@lid. Matching one form silently
    drops the rest — measured on a real store, the split was 17.8k bare / 3.2k
    lid / 33 phone-JID. The identity directory resolves a handle to both halves
    of the person; this expands that into a match list for SQL IN.
    """
    forms = {handle}
    bare = handle.split("@")[0]
    forms.update({bare, f"{bare}@s.whatsapp.net", f"{bare}@lid"})
    for equivalent in _resolve_equivalent_jids(handle if "@" in handle else f"{bare}@s.whatsapp.net"):
        forms.add(equivalent)
        forms.add(equivalent.split("@")[0])
    identity = get_identity(handle)
    if identity:
        for candidate in (identity.jid, identity.lid, identity.phone_jid, identity.phone):
            if candidate:
                forms.add(candidate)
                forms.add(candidate.split("@")[0])
    return sorted(forms)


def get_contact_chats(jid: str, limit: int = 20, page: int = 0) -> list[dict[str, Any]]:
    """Get all chats involving the contact.

    Args:
        jid: The contact's JID to search for
        limit: Maximum number of chats to return (default 20)
        page: Page number for pagination (default 0)
    """
    try:
        forms = _sender_forms(jid)
        placeholders = ",".join("?" * len(forms))
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        cursor.execute(
            f"""
            SELECT DISTINCT
                c.jid,
                c.name,
                c.last_message_time,
                m.content as last_message,
                m.id as last_message_id,
                m.sender as last_sender,
                m.is_from_me as last_is_from_me
            FROM chats c
            JOIN messages m ON c.jid = m.chat_jid
            WHERE m.sender IN ({placeholders}) OR c.jid IN ({placeholders})
            ORDER BY c.last_message_time DESC
            LIMIT ? OFFSET ?
        """,
            (*forms, *forms, limit, page * limit),
        )

        chats = cursor.fetchall()

        result = []
        for chat_data in chats:
            chat = Chat(
                jid=chat_data[0],
                name=chat_data[1],
                last_message_time=datetime.fromisoformat(chat_data[2]) if chat_data[2] else None,
                last_message=chat_data[3],
                last_message_id=chat_data[4],
                last_sender=chat_data[5],
                last_is_from_me=chat_data[6],
            )
            result.append(chat.to_dict())

        return result

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        if "conn" in locals():
            conn.close()


def get_last_interaction(jid: str) -> dict[str, Any] | None:
    """Get most recent message involving the contact."""
    try:
        forms = _sender_forms(jid)
        placeholders = ",".join("?" * len(forms))
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        cursor.execute(
            f"""
            SELECT
                m.timestamp,
                m.sender,
                c.name,
                m.content,
                m.is_from_me,
                c.jid,
                m.id,
                m.media_type,
                m.filename,
                m.file_length
            FROM messages m
            JOIN chats c ON m.chat_jid = c.jid
            WHERE m.sender IN ({placeholders}) OR c.jid IN ({placeholders})
            ORDER BY datetime(m.timestamp) DESC
            LIMIT 1
        """,
            (*forms, *forms),
        )

        msg_data = cursor.fetchone()

        if not msg_data:
            return None

        message = Message(
            timestamp=datetime.fromisoformat(msg_data[0]),
            sender=msg_data[1],
            chat_name=msg_data[2],
            content=msg_data[3],
            is_from_me=msg_data[4],
            chat_jid=msg_data[5],
            id=msg_data[6],
            media_type=msg_data[7],
            filename=msg_data[8],
            file_length=msg_data[9],
        )
        _attach_context(conn, [message])

        return message.to_dict()

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        if "conn" in locals():
            conn.close()


def get_chat(chat_jid: str, include_last_message: bool = True) -> dict[str, Any] | None:
    """Get chat metadata by JID."""
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        query = """
            SELECT
                c.jid,
                c.name,
                c.last_message_time,
                lm.content as last_message,
                lm.sender as last_sender,
                lm.is_from_me as last_is_from_me
            FROM chats c
            LEFT JOIN (
                SELECT
                    chat_jid,
                    content,
                    sender,
                    is_from_me,
                    ROW_NUMBER() OVER (
                        PARTITION BY chat_jid
                        ORDER BY datetime(timestamp) DESC, id DESC
                    ) as rn
                FROM messages
            ) lm ON c.jid = lm.chat_jid AND lm.rn = 1
        """

        query += " WHERE c.jid = ?"

        # An old LID still resolves, but to the chat that holds its messages
        # rather than the empty shell the merge left behind.
        cursor.execute(query, (canonical_chat_jid(conn, chat_jid),))
        chat_data = cursor.fetchone()

        if not chat_data:
            return None

        last_message = chat_data[3] if include_last_message else None
        last_sender = chat_data[4] if include_last_message else None
        last_is_from_me = chat_data[5] if include_last_message else None

        chat = Chat(
            jid=chat_data[0],
            name=chat_data[1],
            last_message_time=datetime.fromisoformat(chat_data[2]) if chat_data[2] else None,
            last_message=last_message,
            last_sender=last_sender,
            last_is_from_me=last_is_from_me,
        )
        return chat.to_dict()

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        if "conn" in locals():
            conn.close()


def get_direct_chat_by_contact(sender_phone_number: str) -> dict[str, Any] | None:
    """Get chat metadata by sender phone number."""
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        forms = [f for f in _sender_forms(f"{sender_phone_number}@s.whatsapp.net") if "@" in f]
        # Following each form's merge reaches the live twin even if only the
        # merged LID was among the forms.
        equiv = sorted({canonical_chat_jid(conn, f) for f in forms} | set(forms))
        jid_ph = ",".join("?" * len(equiv))

        # Without the merged_into filter and an ORDER BY, LIMIT 1 picked
        # whichever row SQLite met first, which on a real store was the empty
        # merged shell for most merged pairs. Prefer the phone JID, which is
        # what the bridge merges into, then the most recently active.
        merged_filter = "AND COALESCE(c.merged_into, '') = ''" if _has_column(cursor, "chats", "merged_into") else ""
        cursor.execute(
            f"""
            SELECT
                c.jid,
                c.name,
                c.last_message_time,
                m.content as last_message,
                m.sender as last_sender,
                m.is_from_me as last_is_from_me
            FROM chats c
            LEFT JOIN messages m ON c.jid = m.chat_jid
                AND c.last_message_time = m.timestamp
            WHERE c.jid IN ({jid_ph}) AND c.jid NOT LIKE '%@g.us' {merged_filter}
            ORDER BY (c.jid LIKE '%@s.whatsapp.net') DESC, c.last_message_time DESC
            LIMIT 1
        """,
            equiv,
        )

        chat_data = cursor.fetchone()

        if not chat_data:
            return None

        chat = Chat(
            jid=chat_data[0],
            name=chat_data[1],
            last_message_time=datetime.fromisoformat(chat_data[2]) if chat_data[2] else None,
            last_message=chat_data[3],
            last_sender=chat_data[4],
            last_is_from_me=chat_data[5],
        )
        return chat.to_dict()

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        if "conn" in locals():
            conn.close()


# Just above the bridge's SEND_MEDIA_TIMEOUT_SECONDS default (150s), so the bridge
# reports a media timeout itself instead of the client giving up first.
MEDIA_SEND_TIMEOUT = 160


def _send_request(
    url: str, payload: dict[str, Any], idempotency_key: str, timeout: float = 30
) -> tuple[dict[str, Any] | None, dict[str, Any]]:
    """POST a message-creating request to the bridge with its idempotency key.

    The key goes in both the body and the Idempotency-Key header (the bridge
    accepts either). Returns ``(body, meta)``: on HTTP 200, the parsed JSON body
    and ``{"deduplicated", "idempotency_key"}``; otherwise ``None`` and a
    complete structured error result. A client-side timeout is reported as
    retryable, because retrying with the same key cannot send twice.
    """
    payload = {**payload, "idempotency_key": idempotency_key}
    headers = {**_get_headers(), "Idempotency-Key": idempotency_key}
    # One automatic retry on a timeout or dropped connection, with the same key:
    # if the first attempt did go out, the bridge replays it instead of sending
    # again. Anything the bridge actually answered is returned as is.
    response = None
    for attempt in range(2):
        try:
            response = requests.post(url, json=payload, headers=headers, timeout=timeout)
            break
        except (requests.Timeout, requests.ConnectionError):
            if attempt == 0:
                time.sleep(2)
                continue
            return None, {
                "success": False,
                "error": TIMEOUT_ERROR,
                "retryable": True,
                "idempotency_key": idempotency_key,
                "hint": "Retry with this idempotency_key: if the message already went out it will not be sent twice.",
            }
    assert response is not None
    if response.status_code == 200:
        body = response.json()
        return body, {"deduplicated": was_replayed(response, body), "idempotency_key": idempotency_key}
    return None, {**bridge_error(response), "idempotency_key": idempotency_key}


def send_message(
    recipient: str,
    message: str,
    mentioned_jids: list[str] | None = None,
    quoted_message_id: str | None = None,
    idempotency_key: str | None = None,
    quoted_chat_jid: str | None = None,
    forwarded: bool = False,
) -> dict[str, Any]:
    """Send a WhatsApp message and return structured result with message_id.

    Args:
        recipient: WhatsApp JID of the recipient
        message: Text content to send
        mentioned_jids: Optional list of JIDs to mention (e.g. ["5521998593002@s.whatsapp.net"])
        quoted_message_id: Optional ID of a message to quote/reply to
        idempotency_key: Dedupe key; a fresh random one per call when omitted
            (see lib/idempotency.py)
        quoted_chat_jid: Chat the quoted message lives in, when it is not the
            recipient's chat (a private reply to a group message)
        forwarded: Send with the Forwarded label
    """
    try:
        # Validate input
        if not recipient:
            return {"success": False, "error": "Recipient must be provided"}

        url = f"{WHATSAPP_API_BASE_URL}/send"
        payload: dict[str, Any] = {
            "recipient": recipient,
            "message": message,
        }
        if mentioned_jids:
            payload["mentioned_jids"] = mentioned_jids
        if quoted_message_id:
            payload["quoted_message_id"] = quoted_message_id
        if quoted_chat_jid:
            payload["quoted_chat_jid"] = quoted_chat_jid
        if forwarded:
            payload["forwarded"] = True

        key = resolve_idempotency_key(
            idempotency_key,
            "send_message",
            recipient,
            message,
            quoted_message_id,
            quoted_chat_jid,
            ",".join(mentioned_jids or []),
        )
        result, meta = _send_request(url, payload, key)
        if result is None:
            return meta
        return {
            "success": result.get("success", False),
            "message_id": result.get("message_id"),
            "timestamp": result.get("timestamp"),
            "recipient": result.get("recipient"),
            "error": result.get("message") if not result.get("success") else None,
            **meta,
        }

    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {"success": False, "error": "Error parsing bridge response"}
    except Exception as e:
        return {"success": False, "error": f"Unexpected error: {str(e)}"}


def send_file(
    recipient: str,
    media_path: str | None = None,
    file_content_base64: str | None = None,
    filename: str | None = None,
    idempotency_key: str | None = None,
    caption: str | None = None,
    quoted_message_id: str | None = None,
    quoted_chat_jid: str | None = None,
    forwarded: bool = False,
) -> dict[str, Any]:
    """Send a file via WhatsApp and return structured result with message_id.

    caption is sent as the media's caption; quoted_message_id (and
    quoted_chat_jid, when that message is in another chat) quotes a message;
    forwarded sends it with the Forwarded label.

    Accepts either a path on this server's filesystem, or the file's bytes as
    base64. The latter exists because MCP clients generally run somewhere else:
    a client holding a file it just produced has no way to put it on this
    server's disk, so a path-only interface makes sending it impossible.
    """
    temp_path: str | None = None
    temp_dir: str | None = None
    try:
        # Validate input
        if not recipient:
            return {"success": False, "error": "Recipient must be provided"}

        if media_path and file_content_base64:
            return {
                "success": False,
                "error": "Provide either media_path or file_content_base64, not both",
            }

        if file_content_base64:
            if filename is None:
                return {
                    "success": False,
                    "error": "filename must be provided with file_content_base64",
                }

            try:
                content = base64.b64decode(file_content_base64, validate=True)
            except (binascii.Error, ValueError) as e:
                return {"success": False, "error": f"Invalid base64 content: {str(e)}"}

            # The bridge reads the file off disk, so the bytes have to land
            # there first — and somewhere validateMediaPath allows.
            media_dir = os.path.join(MEDIA_TEMP_DIR, "whatsapp-outgoing")
            os.makedirs(media_dir, exist_ok=True)
            # Keep the document name exact; put uniqueness in its directory.
            # Empty names and directory markers must still name a regular file.
            safe_name = os.path.basename(filename)
            if safe_name in ("", ".", ".."):
                safe_name = "upload"
            temp_dir = tempfile.mkdtemp(dir=media_dir)
            temp_path = os.path.join(temp_dir, safe_name)
            with open(temp_path, "xb", opener=lambda path, flags: os.open(path, flags, 0o600)) as f:
                if hasattr(os, "fchmod"):  # POSIX only; the file is already per user on Windows
                    os.fchmod(f.fileno(), 0o600)
                f.write(content)

            media_path = temp_path

        if not media_path:
            return {
                "success": False,
                "error": "Either media_path or file_content_base64 must be provided",
            }

        # A staged base64 upload is bytes the caller already holds, written by
        # us under the temp dir; only a caller-chosen path can reach someone else's file.
        # Validate before checking existence, and answer both failures alike, so
        # the reply says nothing about files outside the allowed directories.
        if temp_path is None:
            try:
                media_path = validate_outgoing_media_path(media_path)
            except ValueError:
                return {"success": False, "error": MEDIA_UNAVAILABLE}
        if not os.path.isfile(media_path):
            return {"success": False, "error": MEDIA_UNAVAILABLE}

        url = f"{WHATSAPP_API_BASE_URL}/send"
        payload: dict[str, Any] = {"recipient": recipient, "media_path": media_path}
        if caption:
            payload["message"] = caption
        if quoted_message_id:
            payload["quoted_message_id"] = quoted_message_id
        if quoted_chat_jid:
            payload["quoted_chat_jid"] = quoted_chat_jid
        if forwarded:
            payload["forwarded"] = True

        # Hash the bytes, not the path: a base64 upload is staged under a fresh
        # temp dir each call, so the path differs between identical retries.
        key = resolve_idempotency_key(
            idempotency_key,
            "send_file",
            recipient,
            file_sha256(media_path),
            os.path.basename(media_path),
            caption,
            quoted_message_id,
            quoted_chat_jid,
        )
        result, meta = _send_request(url, payload, key, timeout=MEDIA_SEND_TIMEOUT)
        if result is None:
            return meta
        return {
            "success": result.get("success", False),
            "message_id": result.get("message_id"),
            "timestamp": result.get("timestamp"),
            "recipient": result.get("recipient"),
            "error": result.get("message") if not result.get("success") else None,
            **meta,
        }

    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {"success": False, "error": "Error parsing bridge response"}
    except Exception as e:
        return {"success": False, "error": f"Unexpected error: {str(e)}"}
    finally:
        # The bridge reads the file synchronously during /send, so it is safe to
        # remove once that call has returned either way. Remove the whole staging
        # subdir (it holds exactly the one file).
        if temp_dir:
            shutil.rmtree(temp_dir, ignore_errors=True)


def send_audio_message(
    recipient: str,
    media_path: str,
    idempotency_key: str | None = None,
    quoted_message_id: str | None = None,
    quoted_chat_jid: str | None = None,
) -> dict[str, Any]:
    """Send an audio message via WhatsApp and return structured result with message_id.

    idempotency_key is a fresh random one per call when omitted
    (see lib/idempotency.py).
    """
    try:
        # Validate input
        if not recipient:
            return {"success": False, "error": "Recipient must be provided"}

        if not media_path:
            return {"success": False, "error": "Media path must be provided"}

        # Must run on the source, before conversion: the bridge only ever sees
        # the converted file under the temp dir, which its allowlist always accepts, so
        # its own check cannot stop an arbitrary file going out as a voice note.
        # It also runs before the existence check, with one shared error, so the
        # reply is no oracle for files outside the allowed directories.
        try:
            media_path = validate_outgoing_media_path(media_path)
        except ValueError:
            return {"success": False, "error": MEDIA_UNAVAILABLE}
        if not os.path.isfile(media_path):
            return {"success": False, "error": MEDIA_UNAVAILABLE}

        # Keyed on the source bytes: conversion writes a new temp file each call.
        key = resolve_idempotency_key(
            idempotency_key,
            "send_audio_message",
            recipient,
            file_sha256(media_path),
            quoted_message_id,
            quoted_chat_jid,
        )

        if not media_path.endswith(".ogg"):
            try:
                media_path = audio.convert_to_opus_ogg_temp(media_path, temp_dir=MEDIA_TEMP_DIR)
            except Exception as e:
                return {
                    "success": False,
                    "error": f"Error converting file to opus ogg: {str(e)}",
                }

        url = f"{WHATSAPP_API_BASE_URL}/send"
        payload = {"recipient": recipient, "media_path": media_path}
        if quoted_message_id:
            payload["quoted_message_id"] = quoted_message_id
        if quoted_chat_jid:
            payload["quoted_chat_jid"] = quoted_chat_jid

        result, meta = _send_request(url, payload, key, timeout=MEDIA_SEND_TIMEOUT)
        if result is None:
            return meta
        return {
            "success": result.get("success", False),
            "message_id": result.get("message_id"),
            "timestamp": result.get("timestamp"),
            "recipient": result.get("recipient"),
            "error": result.get("message") if not result.get("success") else None,
            **meta,
        }

    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {"success": False, "error": "Error parsing bridge response"}
    except Exception as e:
        return {"success": False, "error": f"Unexpected error: {str(e)}"}


def download_media(message_id: str, chat_jid: str, no_phone_retry: bool = False) -> str | None:
    """Download media from a message and return the local file path.

    Args:
        message_id: The ID of the message containing the media
        chat_jid: The JID of the chat containing the message
        no_phone_retry: Never ask the sender's phone to re-upload missing media (that pings the phone)

    Returns:
        The local file path if download was successful, None otherwise
    """
    try:
        # The bridge looks the message up by (id, chat_jid); after a merge it
        # sits under the twin, so an old LID would miss it.
        try:
            # Read-only: a missing store must fail here, not get created empty.
            with closing(sqlite3.connect(f"file:{MESSAGES_DB_PATH}?mode=ro", uri=True)) as conn:
                chat_jid = canonical_chat_jid(conn, chat_jid)
        except sqlite3.Error as e:
            logger.warning(f"Could not resolve merged chat for {chat_jid}: {e}")

        url = f"{WHATSAPP_API_BASE_URL}/download"
        payload: dict[str, Any] = {"message_id": message_id, "chat_jid": chat_jid}
        if no_phone_retry:
            payload["no_phone_retry"] = True

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            if result.get("success", False):
                path = result.get("path")
                # The bridge returns paths relative to its own working dir;
                # absolutize so callers (transcription, MCP clients) can open them.
                if path and not os.path.isabs(path):
                    bridge_root = os.path.dirname(os.path.dirname(MESSAGES_DB_PATH))
                    path = os.path.join(bridge_root, path)
                logger.info("Media of message %s downloaded", message_id)
                return path
            else:
                logger.error(f"Download failed: {result.get('message', 'Unknown error')}")
                return None
        else:
            logger.error(f"Error: HTTP {response.status_code} - {response.text}")
            return None

    except requests.RequestException as e:
        logger.error(f"Request error: {str(e)}")
        return None
    except json.JSONDecodeError:
        logger.error("Download of message %s failed: the bridge's answer is not JSON", message_id)
        return None
    except Exception as e:
        logger.error(f"Unexpected error: {str(e)}")
        return None


def get_contact_by_jid(jid: str) -> Contact | None:
    """Get detailed contact information by JID."""
    identity = get_identity(jid)
    if identity and identity.kind != "group":
        return _identity_to_contact(identity)

    try:
        # First try WhatsApp contacts database
        whatsapp_conn = sqlite3.connect(WHATSAPP_DB_PATH)
        whatsapp_cursor = whatsapp_conn.cursor()

        whatsapp_cursor.execute(
            """
            SELECT their_jid, first_name, full_name, push_name, business_name
            FROM whatsmeow_contacts
            WHERE their_jid = ?
            LIMIT 1
        """,
            (jid,),
        )

        contact_data = whatsapp_cursor.fetchone()
        whatsapp_conn.close()

        # Get custom nickname
        nickname = get_contact_nickname(jid)

        if contact_data:
            phone_number = contact_data[0].split("@")[0] if "@" in contact_data[0] else contact_data[0]
            display_name = (
                nickname or contact_data[2] or contact_data[3] or contact_data[1] or contact_data[4] or phone_number
            )

            return Contact(
                phone_number=phone_number,
                name=display_name,
                jid=contact_data[0],
                first_name=contact_data[1],
                full_name=contact_data[2],
                push_name=contact_data[3],
                business_name=contact_data[4],
                nickname=nickname,
            )

        # Fall back to chats database
        messages_conn = sqlite3.connect(MESSAGES_DB_PATH)
        messages_cursor = messages_conn.cursor()

        messages_cursor.execute(
            """
            SELECT jid, name
            FROM chats
            WHERE jid = ? AND jid NOT LIKE '%@g.us'
            LIMIT 1
        """,
            (jid,),
        )

        chat_data = messages_cursor.fetchone()
        messages_conn.close()

        if chat_data:
            phone_number = chat_data[0].split("@")[0] if "@" in chat_data[0] else chat_data[0]
            display_name = nickname or chat_data[1] or phone_number

            return Contact(phone_number=phone_number, name=display_name, jid=chat_data[0], nickname=nickname)

        return None

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        # Close on the exception path too — the happy path closes inline.
        for _cn in ("whatsapp_conn", "messages_conn"):
            _c = locals().get(_cn)
            if _c is not None:
                try:
                    _c.close()
                except sqlite3.Error:
                    pass


def get_contact_by_phone(phone_number: str) -> Contact | None:
    """Get contact information by phone number."""
    try:
        # Try different JID formats
        possible_jids = [f"{phone_number}@s.whatsapp.net", f"{phone_number}@c.us", phone_number]

        for jid in possible_jids:
            contact = get_contact_by_jid(jid)
            if contact:
                return contact

        # Try partial matching in chats
        messages_conn = sqlite3.connect(MESSAGES_DB_PATH)
        messages_cursor = messages_conn.cursor()

        messages_cursor.execute(
            """
            SELECT jid, name
            FROM chats
            WHERE jid LIKE ? ESCAPE '\\' AND jid NOT LIKE '%@g.us'
            LIMIT 1
        """,
            (f"%{_like_escape(phone_number)}%",),
        )

        chat_data = messages_cursor.fetchone()
        messages_conn.close()

        if chat_data:
            actual_phone = chat_data[0].split("@")[0] if "@" in chat_data[0] else chat_data[0]
            return Contact(phone_number=actual_phone, name=chat_data[1] or actual_phone, jid=chat_data[0])

        return None

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        # Close on the exception path too — the happy path closes inline.
        for _cn in ("whatsapp_conn", "messages_conn"):
            _c = locals().get(_cn)
            if _c is not None:
                try:
                    _c.close()
                except sqlite3.Error:
                    pass


def list_all_contacts(limit: int = 100) -> list[Contact]:
    """Get all contacts with their detailed information."""
    if directory_available():
        matches = list_identities(kind="user", is_contact=True, sort_by="name", limit=limit)
        if matches:
            return [_identity_to_contact(identity) for identity in matches]

    try:
        contacts = []

        # Get contacts from WhatsApp store
        whatsapp_conn = sqlite3.connect(WHATSAPP_DB_PATH)
        whatsapp_cursor = whatsapp_conn.cursor()

        whatsapp_cursor.execute(
            """
            SELECT their_jid, first_name, full_name, push_name, business_name
            FROM whatsmeow_contacts
            WHERE 1=1 AND their_jid NOT LIKE '%@g.us'
            ORDER BY 
                CASE 
                    WHEN full_name IS NOT NULL AND full_name != '' THEN full_name
                    WHEN push_name IS NOT NULL AND push_name != '' THEN push_name
                    WHEN first_name IS NOT NULL AND first_name != '' THEN first_name
                    ELSE their_jid
                END
            LIMIT ?
        """,
            (limit,),
        )

        whatsapp_contacts = whatsapp_cursor.fetchall()
        whatsapp_conn.close()

        for contact_data in whatsapp_contacts:
            jid = contact_data[0]
            phone_number = jid.split("@")[0] if "@" in jid else jid

            first_name = contact_data[1]
            full_name = contact_data[2]
            push_name = contact_data[3]
            business_name = contact_data[4]

            display_name = full_name or push_name or first_name or business_name or phone_number

            contact = Contact(
                phone_number=phone_number,
                name=display_name,
                jid=jid,
                first_name=first_name,
                full_name=full_name,
                push_name=push_name,
                business_name=business_name,
            )
            contacts.append(contact)

        return contacts

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        # Close on the exception path too — the happy path closes inline.
        for _cn in ("whatsapp_conn", "messages_conn"):
            _c = locals().get(_cn)
            if _c is not None:
                try:
                    _c.close()
                except sqlite3.Error:
                    pass


def format_contact_info(contact: Contact) -> str:
    """Format contact information for display."""
    output = f"📱 {contact.name} ({contact.phone_number})\n"
    output += f"   JID: {contact.jid}\n"

    if contact.full_name and contact.full_name != contact.name:
        output += f"   Full Name: {contact.full_name}\n"

    if contact.first_name and contact.first_name != contact.name:
        output += f"   First Name: {contact.first_name}\n"

    if contact.push_name and contact.push_name != contact.name:
        output += f"   Display Name: {contact.push_name}\n"

    if contact.business_name:
        output += f"   Business: {contact.business_name}\n"

    if contact.nickname:
        output += f"   Nickname: {contact.nickname}\n"

    return output


def set_contact_nickname(jid: str, nickname: str) -> dict[str, Any]:
    """Set a custom nickname for a contact.

    Returns:
        Structured dict with success, jid, nickname, updated_at
    """
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        # manage_nickname is user-driven, so its names are 'user' provenance;
        # see lib/naming.py for why agent-inferred names are kept apart.
        if ensure_nickname_source_column(conn):
            cursor.execute(
                """
                INSERT OR REPLACE INTO contact_nicknames (jid, nickname, source, updated_at)
                VALUES (?, ?, ?, CURRENT_TIMESTAMP)
            """,
                (jid, nickname, SOURCE_USER),
            )
        else:
            cursor.execute(
                """
                INSERT OR REPLACE INTO contact_nicknames (jid, nickname, updated_at)
                VALUES (?, ?, CURRENT_TIMESTAMP)
            """,
                (jid, nickname),
            )

        conn.commit()

        # Get the updated timestamp
        cursor.execute("SELECT updated_at FROM contact_nicknames WHERE jid = ?", (jid,))
        row = cursor.fetchone()
        updated_at = row[0] if row else None

        return {"success": True, "jid": jid, "nickname": nickname, "updated_at": updated_at}

    except sqlite3.Error as e:
        return {"success": False, "jid": jid, "error": str(e)}
    finally:
        if "conn" in locals():
            conn.close()


def get_contact_nickname(jid: str) -> str | None:
    """Get a contact's custom nickname."""
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        cursor.execute(
            """
            SELECT nickname
            FROM contact_nicknames
            WHERE jid = ?
        """,
            (jid,),
        )

        result = cursor.fetchone()
        return result[0] if result else None

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return None
    finally:
        if "conn" in locals():
            conn.close()


def remove_contact_nickname(jid: str) -> dict[str, Any]:
    """Remove a contact's custom nickname.

    Returns:
        Structured dict with success, jid
    """
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        cursor.execute("DELETE FROM contact_nicknames WHERE jid = ?", (jid,))

        if cursor.rowcount > 0:
            conn.commit()
            return {"success": True, "jid": jid}
        else:
            return {"success": False, "jid": jid, "error": "No nickname found"}

    except sqlite3.Error as e:
        return {"success": False, "jid": jid, "error": str(e)}
    finally:
        if "conn" in locals():
            conn.close()


def list_contact_nicknames() -> list[dict[str, Any]]:
    """List all custom contact nicknames with timestamps.

    Returns:
        List of dicts with jid, nickname, source (user / agent_inferred), created_at, updated_at
    """
    try:
        conn = sqlite3.connect(MESSAGES_DB_PATH)
        cursor = conn.cursor()

        # source is added by lib/naming.py on first write; NULL or missing means user-set.
        source = "source" if _has_column(cursor, "contact_nicknames", "source") else "NULL"
        cursor.execute(f"""
            SELECT jid, nickname, created_at, updated_at, {source}
            FROM contact_nicknames
            ORDER BY nickname
        """)

        return [
            {
                "jid": row[0],
                "nickname": row[1],
                "source": row[4] or SOURCE_USER,
                "created_at": row[2],
                "updated_at": row[3],
            }
            for row in cursor.fetchall()
        ]

    except sqlite3.Error as e:
        logger.error(f"Database error: {e}")
        return []
    finally:
        if "conn" in locals():
            conn.close()


# Phase 1 Features: Reactions, Edit, Delete, Group Info, Mark Read


def send_reaction(chat_jid: str, message_id: str, emoji: str, idempotency_key: str | None = None) -> dict[str, Any]:
    """Send an emoji reaction to a message.

    Unlike messages, no key is derived automatically: setting the same reaction
    twice is already harmless, while an auto key would turn "react, remove,
    react again" within 10 minutes into a replay that leaves it removed.

    Args:
        chat_jid: The JID of the chat containing the message
        message_id: The ID of the message to react to
        emoji: The emoji to react with (empty string to remove reaction)
        idempotency_key: Optional dedupe key, passed through to the bridge

    Returns:
        Structured dict with success, chat_jid, message_id, emoji, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/reaction"
        payload = {"chat_jid": chat_jid, "message_id": message_id, "emoji": emoji}

        if idempotency_key and idempotency_key.strip():
            result, meta = _send_request(url, payload, idempotency_key.strip())
            if result is None:
                return {"chat_jid": chat_jid, "message_id": message_id, **meta}
        else:
            response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)
            if response.status_code != 200:
                return {"chat_jid": chat_jid, "message_id": message_id, **bridge_error(response)}
            result, meta = response.json(), {"deduplicated": False}

        return {
            "success": result.get("success", False),
            "chat_jid": chat_jid,
            "message_id": message_id,
            "emoji": emoji,
            "action": "remove" if emoji == "" else "add",
            "error": result.get("message") if not result.get("success") else None,
            **meta,
        }

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "message_id": message_id, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": "Error parsing bridge response",
        }
    except Exception as e:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": f"Unexpected error: {str(e)}",
        }


def edit_message(chat_jid: str, message_id: str, new_content: str) -> dict[str, Any]:
    """Edit a previously sent message.

    Args:
        chat_jid: The JID of the chat containing the message
        message_id: The ID of the message to edit
        new_content: The new message content

    Returns:
        Structured dict with success, chat_jid, message_id, new_content, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/edit"
        payload = {"chat_jid": chat_jid, "message_id": message_id, "new_content": new_content}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "chat_jid": chat_jid,
                "message_id": message_id,
                "new_content": new_content,
                "error": result.get("message") if not result.get("success") else None,
            }
        else:
            # Same structured fields as the sends (code, retryable, retry_after),
            # so a send-cap 429 on an edit reads the same as on send_message.
            return {"chat_jid": chat_jid, "message_id": message_id, **bridge_error(response)}

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "message_id": message_id, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": f"Error parsing response: {response.text}",
        }
    except Exception as e:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": f"Unexpected error: {str(e)}",
        }


def delete_message(chat_jid: str, message_id: str, sender_jid: str | None = None) -> dict[str, Any]:
    """Delete/revoke a message.

    Args:
        chat_jid: The JID of the chat containing the message
        message_id: The ID of the message to delete
        sender_jid: Optional sender JID for admin revoking others' messages in groups

    Returns:
        Structured dict with success, chat_jid, message_id, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/delete"
        payload = {"chat_jid": chat_jid, "message_id": message_id}
        if sender_jid:
            payload["sender_jid"] = sender_jid

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "chat_jid": chat_jid,
                "message_id": message_id,
                "error": result.get("message") if not result.get("success") else None,
            }
        else:
            return {"chat_jid": chat_jid, "message_id": message_id, **bridge_error(response)}

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "message_id": message_id, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": f"Error parsing response: {response.text}",
        }
    except Exception as e:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_id": message_id,
            "error": f"Unexpected error: {str(e)}",
        }


def get_group_info(group_jid: str) -> dict[str, Any]:
    """Get information about a WhatsApp group.

    Args:
        group_jid: The JID of the group (e.g., "123456789@g.us")

    Returns:
        Structured dict with success, group_jid, name, topic, participants, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/{group_jid}"

        response = requests.get(url, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            if result.get("success", False):
                data = result.get("data", {})
                # Enrich participants with names from contacts
                participants = data.get("participants", [])
                enriched_participants = []
                for p in participants:
                    jid = p.get("jid", "")
                    phone = jid.split("@")[0] if "@" in jid else jid
                    # Try to get contact name
                    contact_name = None
                    try:
                        contacts = search_contacts(phone)
                        if contacts:
                            contact_name = (
                                contacts[0].get("name") or contacts[0].get("full_name") or contacts[0].get("push_name")
                            )
                    except Exception:
                        pass
                    enriched_participants.append(
                        {
                            "jid": jid,
                            "name": contact_name,
                            "is_admin": p.get("is_admin", False),
                            # The bridge calls the group owner "is_owner".
                            "is_super_admin": p.get("is_owner", p.get("is_super_admin", False)),
                        }
                    )
                return {
                    "success": True,
                    "group_jid": group_jid,
                    "name": data.get("name"),
                    "topic": data.get("topic"),
                    "created_at": data.get("created_at"),
                    "created_by": data.get("owner_jid"),
                    "is_community": data.get("is_community", False),
                    "community_jid": data.get("community_jid") or None,
                    "is_announcement_group": data.get("is_announcement_group", False),
                    "is_announce_only": data.get("is_announce_only", False),
                    "participant_count": len(enriched_participants),
                    "participants": enriched_participants,
                }
            else:
                return {"success": False, "group_jid": group_jid, "error": result.get("message", "Unknown error")}
        else:
            return {"success": False, "group_jid": group_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "group_jid": group_jid, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {"success": False, "group_jid": group_jid, "error": f"Error parsing response: {response.text}"}
    except Exception as e:
        return {"success": False, "group_jid": group_jid, "error": f"Unexpected error: {str(e)}"}


def mark_messages_read(
    chat_jid: str,
    message_ids: list[str],
    sender_jid: str | None = None,
    receipt_type: str | None = None,
) -> dict[str, Any]:
    """Mark messages as read.

    Args:
        chat_jid: The JID of the chat containing the messages
        message_ids: List of message IDs to mark as read
        sender_jid: Optional sender JID (required for group chats)
        receipt_type: "read" (default), "read-self" (read on our own devices, no blue ticks) or "played" for voice
            messages that were listened to

    Returns:
        Structured dict with success, chat_jid, message_ids, count, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/read"
        payload = {"chat_jid": chat_jid, "message_ids": message_ids}
        if sender_jid:
            payload["sender_jid"] = sender_jid
        if receipt_type:
            payload["receipt_type"] = receipt_type

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "chat_jid": chat_jid,
                "message_ids": message_ids,
                "count": len(message_ids),
                "error": result.get("message") if not result.get("success") else None,
            }
        else:
            return {
                "success": False,
                "chat_jid": chat_jid,
                "message_ids": message_ids,
                "error": f"HTTP {response.status_code} - {response.text}",
            }

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "message_ids": message_ids, "error": f"Request error: {str(e)}"}
    except json.JSONDecodeError:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_ids": message_ids,
            "error": f"Error parsing response: {response.text}",
        }
    except Exception as e:
        return {
            "success": False,
            "chat_jid": chat_jid,
            "message_ids": message_ids,
            "error": f"Unexpected error: {str(e)}",
        }


# Phase 2: Group Management


def create_group(name: str, participants: list[str]) -> dict[str, Any]:
    """Create a new WhatsApp group.

    Args:
        name: The name for the new group
        participants: List of participant JIDs to add to the group

    Returns:
        Structured dict with success, group_jid, name, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/create"
        payload = {"name": name, "participants": participants}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": result.get("group_jid"),
                "name": result.get("name"),
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def add_group_members(group_jid: str, participants: list[str]) -> dict[str, Any]:
    """Add members to a WhatsApp group.

    Args:
        group_jid: The JID of the group
        participants: List of participant JIDs to add

    Returns:
        Structured dict with success, group_jid, participants, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/add-members"
        payload = {"group_jid": group_jid, "participants": participants}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "participants": result.get("participants", []),
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "group_jid": group_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "group_jid": group_jid, "error": f"Request error: {str(e)}"}


def remove_group_members(group_jid: str, participants: list[str]) -> dict[str, Any]:
    """Remove members from a WhatsApp group.

    Args:
        group_jid: The JID of the group
        participants: List of participant JIDs to remove

    Returns:
        Structured dict with success, group_jid, participants, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/remove-members"
        payload = {"group_jid": group_jid, "participants": participants}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "participants": result.get("participants", []),
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "group_jid": group_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "group_jid": group_jid, "error": f"Request error: {str(e)}"}


def promote_to_admin(group_jid: str, participant: str) -> dict[str, Any]:
    """Promote a group member to admin.

    Args:
        group_jid: The JID of the group
        participant: The JID of the participant to promote

    Returns:
        Structured dict with success, group_jid, participant, action, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/promote"
        payload = {"group_jid": group_jid, "participant": participant}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "participant": participant,
                "action": "promoted",
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {
                "success": False,
                "group_jid": group_jid,
                "participant": participant,
                "error": f"HTTP {response.status_code} - {response.text}",
            }

    except requests.RequestException as e:
        return {
            "success": False,
            "group_jid": group_jid,
            "participant": participant,
            "error": f"Request error: {str(e)}",
        }


def demote_admin(group_jid: str, participant: str) -> dict[str, Any]:
    """Demote a group admin to regular member.

    Args:
        group_jid: The JID of the group
        participant: The JID of the admin to demote

    Returns:
        Structured dict with success, group_jid, participant, action, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/demote"
        payload = {"group_jid": group_jid, "participant": participant}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "participant": participant,
                "action": "demoted",
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {
                "success": False,
                "group_jid": group_jid,
                "participant": participant,
                "error": f"HTTP {response.status_code} - {response.text}",
            }

    except requests.RequestException as e:
        return {
            "success": False,
            "group_jid": group_jid,
            "participant": participant,
            "error": f"Request error: {str(e)}",
        }


def leave_group(group_jid: str) -> dict[str, Any]:
    """Leave a WhatsApp group.

    Args:
        group_jid: The JID of the group to leave

    Returns:
        Structured dict with success, group_jid, action, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/leave"
        payload = {"group_jid": group_jid}

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "action": "left",
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "group_jid": group_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "group_jid": group_jid, "error": f"Request error: {str(e)}"}


def update_group(group_jid: str, name: str | None = None, topic: str | None = None) -> dict[str, Any]:
    """Update group name and/or topic/description.

    Args:
        group_jid: The JID of the group
        name: Optional new name for the group
        topic: Optional new topic/description for the group

    Returns:
        Structured dict with success, group_jid, error
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/group/update"
        payload: dict[str, Any] = {"group_jid": group_jid}
        if name:
            payload["name"] = name
        if topic:
            payload["topic"] = topic

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "group_jid": group_jid,
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "group_jid": group_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "group_jid": group_jid, "error": f"Request error: {str(e)}"}


# Phase 3: Polls


def create_poll(
    chat_jid: str,
    question: str,
    options: list[str],
    multi_select: bool = False,
    idempotency_key: str | None = None,
) -> dict[str, Any]:
    """Create and send a poll to a chat.

    Args:
        chat_jid: The JID of the chat to send the poll to
        question: The poll question
        options: List of poll options (2-12 options)
        multi_select: If True, allows multiple selections; if False, single selection only
        idempotency_key: Dedupe key; a fresh random one per call when omitted

    Returns:
        Structured dict with success, message_id, timestamp, chat_jid, question, options
    """
    try:
        if len(options) < 2:
            return {"success": False, "error": "At least 2 options are required"}
        if len(options) > 12:
            return {"success": False, "error": "Maximum 12 options allowed"}

        url = f"{WHATSAPP_API_BASE_URL}/poll/create"
        payload = {
            "chat_jid": chat_jid,
            "question": question,
            "options": options,
            "multi_select": multi_select,
        }

        key = resolve_idempotency_key(
            idempotency_key, "create_poll", chat_jid, question, json.dumps(options), str(multi_select)
        )
        result, meta = _send_request(url, payload, key)
        if result is None:
            return {"chat_jid": chat_jid, **meta}
        return {
            "success": result.get("success", False),
            "message_id": result.get("message_id"),
            "timestamp": result.get("timestamp"),
            "chat_jid": chat_jid,
            "question": question,
            "options": options,
            "multi_select": multi_select,
            "error": result.get("error") if not result.get("success") else None,
            **meta,
        }

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def vote_poll(chat_jid: str, message_id: str, options: list[str], idempotency_key: str | None = None) -> dict[str, Any]:
    """Set our own answer on a poll. `options` is the whole selection by option text; an empty list takes it back.

    Not offered as an MCP tool: an answer in someone's poll is the user's to give. wa-app calls it.
    """
    key = resolve_idempotency_key(idempotency_key, "vote_poll", chat_jid, message_id, json.dumps(options))
    payload = {"chat_jid": chat_jid, "message_id": message_id, "options": options}
    try:
        result, meta = _send_request(f"{WHATSAPP_API_BASE_URL}/poll/vote", payload, key)
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}
    if result is None:
        return {"chat_jid": chat_jid, "message_id": message_id, **meta}
    return {"success": result.get("success", False), "chat_jid": chat_jid, "message_id": message_id, **meta}


def get_poll_results(chat_jid: str, message_id: str) -> dict[str, Any]:
    """Get the current votes on a poll, plus a per-option tally.

    A voter who retracted their vote is listed with an empty selected_options;
    someone who never voted does not appear at all.
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/poll/results"
        params = {"chat_jid": chat_jid, "message_id": message_id}
        response = requests.get(url, params=params, headers=_get_headers(), timeout=30)
        if response.status_code != 200:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}

        result = response.json()
        votes = result.get("votes") or []
        tally: dict[str, int] = {}
        for vote in votes:
            for option in vote.get("selected_options") or []:
                tally[option] = tally.get(option, 0) + 1
        return {
            "success": result.get("success", False),
            "chat_jid": chat_jid,
            "message_id": message_id,
            "tally": tally,
            "votes": votes,
        }
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


# Phase 4: History Sync


def request_chat_history(
    chat_jid: str,
    oldest_msg_id: str | None = None,
    oldest_msg_timestamp: int | None = None,
    oldest_msg_from_me: bool = False,
    count: int = 50,
) -> dict[str, Any]:
    """Request older messages for a specific chat (on-demand history sync).

    This sends a request to your phone to sync older messages.
    The messages will arrive asynchronously via the HistorySync event handler.

    Args:
        chat_jid: The JID of the chat to request history for
        oldest_msg_id: Anchor message; omit to use the oldest stored message,
            which the bridge looks up together with its sender
        oldest_msg_timestamp: Unix timestamp in milliseconds of the anchor message
        oldest_msg_from_me: Whether the anchor message was sent by you
        count: Number of messages to request (max 50)

    Returns:
        Structured dict with success, message, chat_jid, count
    """
    try:
        if count <= 0 or count > 50:
            count = 50

        url = f"{WHATSAPP_API_BASE_URL}/history/request"
        payload: dict[str, Any] = {"chat_jid": chat_jid, "count": count}
        if oldest_msg_id:
            payload.update(
                {
                    "oldest_msg_id": oldest_msg_id,
                    "oldest_msg_from_me": oldest_msg_from_me,
                    "oldest_msg_timestamp": oldest_msg_timestamp or 0,
                }
            )

        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            result = response.json()
            return {
                "success": result.get("success", False),
                "message": result.get("message", "History request sent"),
                "chat_jid": chat_jid,
                "count": count,
                "oldest_msg_before": result.get("oldest_msg_before"),
                "error": result.get("error") if not result.get("success") else None,
            }
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}

    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def start_history_backfill(chat_jid: str, until: str | None = None, max_batches: int = 40) -> dict[str, Any]:
    """Start a background backfill that keeps requesting older history for a chat.

    It stops when the phone has nothing older, the oldest message predates
    `until` (YYYY-MM-DD), or after max_batches requests of 50 messages.
    """
    try:
        payload: dict[str, Any] = {"chat_jid": chat_jid, "max_batches": max_batches}
        if until:
            payload["until"] = until
        response = requests.post(
            f"{WHATSAPP_API_BASE_URL}/history/backfill", json=payload, headers=_get_headers(), timeout=30
        )
        if response.status_code in (200, 409):
            return response.json()
        return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def history_backfill_status() -> dict[str, Any]:
    """List the background backfills started since the bridge came up."""
    try:
        response = requests.get(f"{WHATSAPP_API_BASE_URL}/history/backfill", headers=_get_headers(), timeout=30)
        if response.status_code == 200:
            return response.json()
        return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


# Phase 5: Advanced Features


def set_presence(presence: str) -> dict[str, Any]:
    """Set your own presence status (available/unavailable).

    Args:
        presence: Either "available" or "unavailable"

    Returns:
        Dict with success status and presence
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/presence/set"
        payload = {"presence": presence}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def subscribe_presence(jid: str) -> dict[str, Any]:
    """Subscribe to presence updates for a contact.

    After subscribing, you'll receive presence events for this contact.

    Args:
        jid: The JID of the contact to subscribe to

    Returns:
        Dict with success status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/presence/subscribe"
        payload = {"jid": jid}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def get_profile_picture(jid: str, preview: bool = False) -> dict[str, Any]:
    """Get the profile picture URL for a user or group.

    Args:
        jid: The JID of the user or group
        preview: If True, get thumbnail instead of full resolution

    Returns:
        Dict with url, id, type, direct_path (or has_picture=False if none)
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/profile-picture"
        params = {"jid": jid}
        if preview:
            params["preview"] = "true"
        response = requests.get(url, params=params, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def get_blocklist() -> dict[str, Any]:
    """Get the list of blocked users.

    Returns:
        Dict with users list and count
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/blocklist"
        response = requests.get(url, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def update_blocklist(jid: str, action: str) -> dict[str, Any]:
    """Block or unblock a user.

    Args:
        jid: The JID of the user
        action: Either "block" or "unblock"

    Returns:
        Dict with success status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/blocklist/update"
        payload = {"jid": jid, "action": action}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def follow_newsletter(jid: str) -> dict[str, Any]:
    """Follow (join) a WhatsApp newsletter/channel.

    Args:
        jid: The JID of the newsletter

    Returns:
        Dict with success status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/newsletter/follow"
        payload = {"jid": jid}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def unfollow_newsletter(jid: str) -> dict[str, Any]:
    """Unfollow a WhatsApp newsletter/channel.

    Args:
        jid: The JID of the newsletter

    Returns:
        Dict with success status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/newsletter/unfollow"
        payload = {"jid": jid}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def create_newsletter(name: str, description: str = "") -> dict[str, Any]:
    """Create a new WhatsApp newsletter/channel.

    Args:
        name: The name for the newsletter
        description: Optional description

    Returns:
        Dict with jid, name, description of created newsletter
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/newsletter/create"
        payload = {"name": name}
        if description:
            payload["description"] = description
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


# Phase 6: Chat Features


def send_typing(chat_jid: str, state: str = "typing") -> dict[str, Any]:
    """Send typing indicator to a WhatsApp chat.

    This shows "typing..." or "recording audio..." in the chat.
    The indicator automatically clears after a few seconds of inactivity.

    Args:
        chat_jid: The JID of the chat to send typing indicator to
        state: The typing state - "typing" (text), "paused" (stopped), or "recording" (audio)

    Returns:
        Dict with success, chat_jid, state
    """
    try:
        if state not in ("typing", "paused", "recording"):
            return {"success": False, "error": "state must be 'typing', 'paused', or 'recording'"}

        url = f"{WHATSAPP_API_BASE_URL}/typing"
        payload = {"chat_jid": chat_jid, "state": state}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def set_about_text(text: str) -> dict[str, Any]:
    """Set your WhatsApp profile "About" status text.

    This updates the text shown in your profile's "About" section,
    visible to your contacts. This is NOT a disappearing status story.

    Args:
        text: The new about text to set (can be empty to clear)

    Returns:
        Dict with success status and the text that was set
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/set-about"
        payload = {"text": text}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def set_disappearing_timer(chat_jid: str, duration: str) -> dict[str, Any]:
    """Set disappearing messages timer for a WhatsApp chat.

    Controls how long messages remain visible before being automatically deleted.
    In groups, only admins can change this setting.

    Args:
        chat_jid: The JID of the chat to configure
        duration: Timer duration - "off" (disabled), "24h", "7d", or "90d"

    Returns:
        Dict with success status, chat_jid, and duration
    """
    try:
        valid_durations = ("off", "24h", "7d", "90d")
        if duration not in valid_durations:
            return {"success": False, "error": f"duration must be one of: {', '.join(valid_durations)}"}

        url = f"{WHATSAPP_API_BASE_URL}/disappearing"
        payload = {"chat_jid": chat_jid, "duration": duration}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def send_paused(chat_jid: str) -> dict[str, Any]:
    """Send a "paused typing" indicator to a WhatsApp chat.

    This clears the typing indicator, showing the user has stopped typing.
    Usually called after sending a typing indicator to signal the end of typing.

    Args:
        chat_jid: The JID of the chat to send paused indicator to

    Returns:
        Dict with success status, chat_jid, and state
    """
    return send_typing(chat_jid, "paused")


def get_privacy_settings() -> dict[str, Any]:
    """Fetch your WhatsApp privacy settings.

    Returns the current settings for who can add you to groups, see your status,
    last seen time, profile picture, read receipts, call you, and online status.

    Returns:
        Dict with success status and settings dict containing:
        - group_add: "all", "contacts", "contact_blacklist", or "none"
        - last_seen: "all", "contacts", "contact_blacklist", or "none"
        - status: "all", "contacts", "contact_blacklist", or "none"
        - profile: "all", "contacts", "contact_blacklist", or "none"
        - read_receipts: "all" or "none"
        - call_add: "all" or "known"
        - online: "all" or "match_last_seen"
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/privacy"
        response = requests.get(url, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "error": f"Request error: {str(e)}"}


def pin_chat(chat_jid: str, pin: bool = True) -> dict[str, Any]:
    """Pin or unpin a WhatsApp chat.

    Pinned chats appear at the top of your chat list. You can pin up to 3 chats.

    Args:
        chat_jid: The JID of the chat to pin/unpin
        pin: True to pin the chat, False to unpin (default: True)

    Returns:
        Dict with success status, chat_jid, and pin status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/pin"
        payload = {"chat_jid": chat_jid, "pin": pin}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def mute_chat(chat_jid: str, mute: bool = True, duration: str = "forever") -> dict[str, Any]:
    """Mute or unmute a WhatsApp chat.

    Muted chats won't produce notifications. Mute durations apply relative to when you unmute.

    Args:
        chat_jid: The JID of the chat to mute/unmute
        mute: True to mute the chat, False to unmute (default: True)
        duration: Mute duration - "forever", "15m", "1h", "8h", "1w" (default: "forever", ignored if mute=False)

    Returns:
        Dict with success status, chat_jid, mute, and duration
    """
    try:
        valid_durations = ("forever", "15m", "1h", "8h", "1w")
        if mute and duration not in valid_durations:
            return {"success": False, "error": f"duration must be one of: {', '.join(valid_durations)}"}

        url = f"{WHATSAPP_API_BASE_URL}/mute"
        payload = {"chat_jid": chat_jid, "mute": mute, "duration": duration}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def archive_chat(chat_jid: str, archive: bool = True) -> dict[str, Any]:
    """Archive or unarchive a WhatsApp chat.

    Archived chats don't appear in the chat list by default but can be restored.
    Note: Archiving a chat also unpins it automatically.

    Args:
        chat_jid: The JID of the chat to archive/unarchive
        archive: True to archive the chat, False to unarchive (default: True)

    Returns:
        Dict with success status, chat_jid, and archive status
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/archive"
        payload = {"chat_jid": chat_jid, "archive": archive}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def star_message(
    chat_jid: str,
    message_id: str,
    star: bool = True,
    sender_jid: str | None = None,
    from_me: bool = False,
) -> dict[str, Any]:
    """Star or unstar a WhatsApp message.

    Args:
        chat_jid: The chat the message is in
        message_id: The message to star/unstar
        star: True to star, False to unstar (default: True)
        sender_jid: Author of the message in a group, only needed for a message
            the bridge never stored (a LID author stays a LID)
        from_me: True when the message is your own

    Returns:
        Dict with success status, chat_jid, message_id and star
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/star"
        payload: dict[str, Any] = {"chat_jid": chat_jid, "message_id": message_id, "star": star, "from_me": from_me}
        if sender_jid:
            payload["sender_jid"] = sender_jid
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}


def mark_chat_unread(chat_jid: str, unread: bool = True) -> dict[str, Any]:
    """Mark a WhatsApp chat unread (or read again).

    Args:
        chat_jid: The JID of the chat
        unread: True to mark unread, False to mark read (default: True)

    Returns:
        Dict with success status, chat_jid and unread
    """
    try:
        url = f"{WHATSAPP_API_BASE_URL}/mark-unread"
        payload = {"chat_jid": chat_jid, "unread": unread}
        response = requests.post(url, json=payload, headers=_get_headers(), timeout=30)

        if response.status_code == 200:
            return response.json()
        else:
            return {"success": False, "chat_jid": chat_jid, "error": f"HTTP {response.status_code} - {response.text}"}
    except requests.RequestException as e:
        return {"success": False, "chat_jid": chat_jid, "error": f"Request error: {str(e)}"}
