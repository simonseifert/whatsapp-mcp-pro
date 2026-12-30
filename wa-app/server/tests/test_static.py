"""How the web build and the JSON answers travel: compression and browser caching."""

from pathlib import Path

import pytest
from starlette.testclient import TestClient

from wa_app.config import Settings
from wa_app.main import create_app

IMMUTABLE = "public, max-age=31536000, immutable"


@pytest.fixture
def web(settings: Settings, tmp_path: Path) -> TestClient:
    dist = tmp_path / "dist"
    (dist / "assets").mkdir(parents=True)
    (dist / "index.html").write_text("<!doctype html><title>wa</title>" + "<!-- fill -->" * 200)
    (dist / "sw.js").write_text("self")
    (dist / "assets" / "main-abc.js").write_text("console.log(1);" * 500)
    (dist / "assets" / "font.woff2").write_bytes(b"\0" * 5000)
    return TestClient(create_app(settings, dist))


def test_hashed_files_are_kept_and_pages_are_asked_for_again(web: TestClient) -> None:
    assert web.get("/assets/main-abc.js").headers["cache-control"] == IMMUTABLE
    for path in ("/", "/sw.js", "/chat/x", "/assets/gone-old.js"):
        response = web.get(path)
        assert response.status_code == 200, path
        assert response.headers["cache-control"] == "no-cache", path
    etag = web.get("/sw.js").headers["etag"]
    assert web.get("/sw.js", headers={"If-None-Match": etag}).status_code == 304


def test_text_is_compressed_and_fonts_are_not(web: TestClient) -> None:
    script = web.get("/assets/main-abc.js", headers={"Accept-Encoding": "gzip"})
    assert script.headers["content-encoding"] == "gzip"
    assert script.text.startswith("console.log")
    assert "content-encoding" not in web.get("/assets/font.woff2").headers
    assert "content-encoding" not in web.get("/assets/main-abc.js", headers={"Accept-Encoding": "identity"}).headers


def test_chat_pages_take_a_limit(logged_in: TestClient) -> None:
    everything = logged_in.get("/api/chats").json()
    page = logged_in.get("/api/chats?limit=2").json()
    assert page["chats"] == everything["chats"][: len(page["chats"])]
    assert 2 <= len(page["chats"]) < len(everything["chats"])
    assert page["has_more"] is True
    for bad in ("0", "201", "-1", "x", "", "9999999999"):
        assert logged_in.get(f"/api/chats?limit={bad}").status_code == 400, bad
