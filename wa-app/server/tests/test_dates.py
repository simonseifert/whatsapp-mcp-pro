"""Go to date, and reading on from a window around an older message."""

from tests import conftest as fx
from tests.test_live import add, bridge


def test_reading_on_from_a_window_reaches_the_end_without_gaps(logged_in, settings) -> None:
    with bridge(settings) as b:
        for i in range(150):  # three per second, so page and window edges fall between equal instants
            add(b, fx.ANA, f"W{i:03d}", f"m {i}", ts=f"2999-03-01 09:00:{i // 3:02d}+00:00")
    url = f"/api/chats/{fx.ANA}/messages"
    body = logged_in.get(url, params={"around": "W040"}).json()
    got = [m["id"] for m in body["messages"] if m["id"].startswith("W")]
    newest, rounds = body["messages"][-1]["timestamp_iso"], 0
    while body["has_newer"]:
        body = logged_in.get(url, params={"after": newest}).json()
        got += [m["id"] for m in body["messages"] if m["id"] not in got]
        newest, rounds = body["messages"][-1]["timestamp_iso"], rounds + 1
        assert rounds < 10
    assert got == [f"W{i:03d}" for i in range(10, 150)]


def test_after_bad_timestamp_is_400(logged_in) -> None:
    assert logged_in.get(f"/api/chats/{fx.ANA}/messages", params={"after": "soon"}).status_code == 400


def test_date_lands_on_the_day_the_next_one_or_the_last(logged_in, settings) -> None:
    with bridge(settings) as b:
        add(b, fx.ANA, "D0", "first", ts="2001-01-05 23:30:00+00:00")
        add(b, fx.ANA, "D1", "next day in Zagreb", ts="2001-01-09 23:30:00+00:00")
        add(b, fx.ANA, "D9", "last", ts="2999-01-01 08:00:00+00:00")

    def go(at: str | None) -> str:
        params = {"at": at} if at else {}
        return logged_in.get(f"/api/chats/{fx.ANA}/date", params=params).json()["id"]

    assert go(None) == "D0"
    assert go("1990-01-01T00:00:00.000Z") == "D0"  # before the chat began
    assert go("2001-01-07T00:00:00.000Z") == "D1"  # nothing that day
    assert go("2001-01-09T23:00:00.000Z") == "D1"  # 10 January starts at 23:00 UTC in Zagreb
    assert go("2999-06-01T00:00:00.000Z") == "D9"  # past the end


def test_date_skips_system_notes(logged_in, settings) -> None:
    with bridge(settings) as b:
        add(b, fx.ANA, "S0", "Ana changed the subject", ts="2001-01-01 08:00:00+00:00")
        add(b, fx.ANA, "S1", "Bok", ts="2001-01-01 09:00:00+00:00")
        b.execute("UPDATE messages SET is_system_message = 1 WHERE id = 'S0'")
    assert logged_in.get(f"/api/chats/{fx.ANA}/date").json()["id"] == "S1"


def test_date_errors(logged_in, client) -> None:
    assert logged_in.get(f"/api/chats/{fx.ANA}/date", params={"at": "+012026-01-01"}).status_code == 400
    assert logged_in.get("/api/chats/385999999999@s.whatsapp.net/date").status_code == 404
