"""Polls: creating one, voting, and the tally changing live. The bridge is always monkeypatched."""

import json
import sqlite3
import uuid

import pytest
from starlette.testclient import TestClient

from tests import conftest as fx
from wa_app import live, mcp_lib
from wa_app.config import Settings

CLIENT_ID = "2f6f0c1e-8a53-4d0e-9a53-1b1c9a3a0001"
MATE, SANDWICH = "Konoba kod Mate", "Nosimo sendviče"


@pytest.fixture
def bridge(monkeypatch: pytest.MonkeyPatch) -> tuple[list, dict]:
    calls: list = []
    answer: dict = {"success": True, "message_id": "NEWPOLL"}

    def record(*args: object) -> dict:
        calls.append(args)
        return dict(answer)

    monkeypatch.setattr(mcp_lib, "create_poll", record)
    monkeypatch.setattr(mcp_lib, "vote_poll", record)
    return calls, answer


def poll_of(client: TestClient) -> dict:
    return client.get(f"/api/chats/{fx.EKIPA}/messages/E06").json()["message"]["poll"]


def write(settings: Settings, sql: str, args: tuple = ()) -> None:
    conn = sqlite3.connect(settings.store_path / "messages.db")
    conn.execute(sql, args)
    conn.commit()
    conn.close()


def test_my_answer_and_the_limit_are_shown(logged_in: TestClient) -> None:
    poll = poll_of(logged_in)
    assert [o["text"] for o in poll["options"] if o["mine"]] == [SANDWICH]
    assert poll["max_choices"] == 1


def test_a_store_from_before_the_limit_still_reads(logged_in: TestClient, settings: Settings) -> None:
    write(settings, "ALTER TABLE poll_options DROP COLUMN selectable_count")
    assert poll_of(logged_in)["max_choices"] == 0


def vote(client: TestClient, options: object, mid: str = "E06"):  # noqa: ANN201
    return client.post(f"/api/chats/{fx.EKIPA}/messages/{mid}/vote", json={"options": options, "client_key": CLIENT_ID})


def test_vote_and_take_back(logged_in: TestClient, bridge) -> None:
    calls, _ = bridge
    assert vote(logged_in, [MATE]).json() == {"ok": True}
    assert vote(logged_in, []).status_code == 200
    assert calls == [(fx.EKIPA, "E06", [MATE], CLIENT_ID), (fx.EKIPA, "E06", [], CLIENT_ID)]


@pytest.mark.parametrize(
    ("options", "mid"),
    [(["Nema me"], "E06"), ([MATE, SANDWICH], "E06"), ([MATE, MATE], "E06"), (None, "E06"), ([1], "E06"), ([MATE], "E01")],
)  # fmt: skip
def test_bad_votes_never_reach_the_bridge(logged_in: TestClient, bridge, options: object, mid: str) -> None:
    assert vote(logged_in, options, mid).status_code == 422
    assert bridge[0] == []


def test_a_refused_vote_says_why(logged_in: TestClient, bridge) -> None:
    bridge[1].clear()
    bridge[1].update({"success": False, "http_status": 429, "code": "rate_limited", "retryable": True})
    response = vote(logged_in, [MATE])
    assert response.status_code == 502
    assert response.json()["ok"] is False


def create(client: TestClient, **body: object):  # noqa: ANN201
    return client.post(f"/api/chats/{fx.EKIPA}/poll", json={"client_key": CLIENT_ID, **body})


def test_create(logged_in: TestClient, bridge) -> None:
    response = create(logged_in, question=" Kad \n idemo? ", options=["Pet", " Sub ", "", "Ned"], multi=True)
    assert response.json() == {"ok": True, "message_id": "NEWPOLL"}
    assert bridge[0] == [(fx.EKIPA, "Kad idemo?", ["Pet", "Sub", "Ned"], True, CLIENT_ID)]


@pytest.mark.parametrize(
    "body",
    [
        {"question": " ", "options": ["a", "b"]},
        {"question": "q", "options": ["a", " "]},
        {"question": "q", "options": ["a", "a "]},
        {"question": "q", "options": [str(i) for i in range(13)]},
        {"question": "q" * 256, "options": ["a", "b"]},
        {"question": "q", "options": ["a", "b" * 101]},
    ],
)
def test_bad_polls_never_reach_the_bridge(logged_in: TestClient, bridge, body: dict) -> None:
    assert create(logged_in, **body).status_code == 422
    assert bridge[0] == []


def test_votes_need_a_login(client: TestClient, bridge) -> None:
    assert vote(client, [MATE]).status_code == 401
    assert create(client, question="q", options=["a", "b"]).status_code == 401
    assert bridge[0] == []


def test_someone_elses_vote_updates_the_poll_live(settings: Settings) -> None:
    poller = live.Poller(settings)
    poller.poll_once()
    change = "UPDATE poll_current_votes SET selected_options = ?, vote_timestamp_ms = vote_timestamp_ms + 1, updated_at = CURRENT_TIMESTAMP WHERE voter_jid = ?"
    for picked in ([SANDWICH], [MATE]):  # two changes, most likely within the same second
        write(settings, change, (json.dumps(picked), fx.ANA))
        assert [(e.name, e.data) for e in poller.poll_once()] == [
            ("message_changed", {"chat_jid": fx.EKIPA, "id": "E06"})
        ]
    assert poller.poll_once() == []


def test_keys_are_uuids(logged_in: TestClient, bridge) -> None:
    assert uuid.UUID(CLIENT_ID)
    assert create(logged_in, question="q", options=["a", "b"], client_key="x").status_code == 422
