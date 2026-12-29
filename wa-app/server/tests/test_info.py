"""The info panel: contact details, group members and recent photos."""

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from wa_app import mcp_lib
from wa_app.config import Settings

PETRA = "385910000026@s.whatsapp.net"
STRANGER = "385910000777@s.whatsapp.net"


@pytest.fixture
def group(monkeypatch: pytest.MonkeyPatch) -> dict:
    data = {
        "topic": "Izleti subotom",
        "participants": [
            {"jid": PETRA, "is_admin": False, "is_owner": False},
            {"jid": fx.ANA, "is_admin": False, "is_owner": False},
            {"jid": fx.TOMO_LID, "is_admin": True, "is_owner": False},
            {"jid": STRANGER, "is_admin": False, "is_owner": False},
            {"jid": "888@lid", "is_admin": False, "is_owner": False},
            {"jid": fx.ME_LID, "is_admin": False, "is_owner": True},
        ],
    }
    monkeypatch.setattr(mcp_lib, "group_info", lambda jid: data)
    return data


def test_contact(logged_in: TestClient) -> None:
    body = logged_in.get(f"/api/chats/{fx.ANA}/info").json()
    assert body["contact"]["phone"] == "+385910000001"
    assert body["chat"]["name"] == "Ana Kovačević"
    assert body["group"] is None


def test_a_contact_asked_by_lid_shows_the_phone_number_not_the_lid(logged_in: TestClient) -> None:
    body = logged_in.get(f"/api/chats/{fx.TOMO_LID}/info").json()
    assert body["contact"]["phone"] == f"+{fx.TOMO_PHONE.split('@')[0]}"


def test_group_members(logged_in: TestClient, group: dict) -> None:
    body = logged_in.get(f"/api/chats/{fx.EKIPA}/info").json()
    assert body["contact"] is None
    assert body["group"]["description"] == "Izleti subotom"
    members = {m["jid"]: m for m in body["group"]["members"]}
    order = [m["jid"] for m in body["group"]["members"]]
    assert order[:2] == [fx.ME_LID, fx.TOMO_LID]  # me, then admins
    assert members[fx.ME_LID] | {"phone": None} == {
        "jid": fx.ME_LID, "name": "You", "phone": None, "admin": True, "me": True, "chat_jid": None,
    }  # fmt: skip
    assert members[fx.ANA]["name"] == "Ana Kovačević"
    assert members[fx.ANA]["chat_jid"] == fx.ANA
    assert members[fx.TOMO_LID]["chat_jid"] == fx.TOMO_PHONE
    # Petra has no directory row but has written here, so her chat can be opened; a stranger's cannot.
    assert members[PETRA]["chat_jid"] == PETRA
    assert logged_in.get(f"/api/chats/{PETRA}").status_code == 200
    assert members[STRANGER]["chat_jid"] is None
    assert members[STRANGER]["name"] == "+385910000777"
    # Nobody we know: no invented phone number from the LID, and nothing to open.
    assert members["888@lid"]["name"] == "Unknown"
    assert members["888@lid"]["phone"] is None
    assert members["888@lid"]["chat_jid"] is None


def test_group_without_the_bridge_still_answers(logged_in: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    def down(jid: str) -> dict:
        raise ConnectionError("no bridge")

    monkeypatch.setattr(mcp_lib, "group_info", down)
    response = logged_in.get(f"/api/chats/{fx.EKIPA}/info")
    assert response.status_code == 200
    assert response.json()["group"] == {"description": None, "members": None, "left": False}


def test_a_group_i_left_says_so(logged_in: TestClient, monkeypatch: pytest.MonkeyPatch) -> None:
    class Answer:
        status_code = 500
        text = '{"success":false,"error":"Failed to get group info: you\'re not participating in that group"}'

    import requests

    monkeypatch.setattr(requests, "get", lambda *a, **k: Answer())
    body = logged_in.get(f"/api/chats/{fx.EKIPA}/info").json()
    assert body["group"] == {"description": None, "members": None, "left": True}


def test_only_stored_photos_are_listed(logged_in: TestClient, group: dict, settings: Settings) -> None:
    url = f"/api/chats/{fx.EKIPA}/info"
    assert logged_in.get(url).json()["photos"] == []  # E05 has no file: the panel must not fetch it
    folder = settings.store_path / fx.EKIPA.replace("@", "_")
    folder.mkdir(exist_ok=True)
    (folder / "E05_image_route.jpg").write_bytes(b"x")
    (folder / "image_route.jpg").write_bytes(b"x")
    assert logged_in.get(url).json()["photos"] == [{"id": "E05", "chat_jid": fx.EKIPA}]


def test_unknown_chat_and_no_login(logged_in: TestClient) -> None:
    assert logged_in.get("/api/chats/385919999999@s.whatsapp.net/info").status_code == 404
    logged_in.post("/api/auth/logout")
    assert logged_in.get(f"/api/chats/{fx.ANA}/info").status_code == 401
