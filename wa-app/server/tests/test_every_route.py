"""Every API route, the ones added later too: closed without a login, and closed to other sites."""

import re

from starlette.applications import Starlette
from starlette.routing import Route
from starlette.testclient import TestClient

OPEN = {"/api/health", "/api/auth/state", "/api/auth/setup", "/api/auth/login", "/api/auth/logout"}


def _calls(client: TestClient) -> list[tuple[str, str, str]]:
    app = client.app
    assert isinstance(app, Starlette)
    return [
        (method, route.path, re.sub(r"\{[^}]+\}", "a", route.path))
        for route in app.routes
        if isinstance(route, Route)
        and route.path.startswith("/api/")
        and route.path not in OPEN
        and not route.path.startswith("/api/agent/")
        for method in sorted((route.methods or {"GET"}) - {"HEAD"})
    ]


def test_no_route_answers_without_a_login(client: TestClient) -> None:
    calls = _calls(client)
    assert len(calls) > 50
    assert [(m, path) for m, path, url in calls if client.request(m, url, json={}).status_code != 401] == []


def test_no_write_is_accepted_from_another_site_or_port(logged_in: TestClient) -> None:
    host = logged_in.base_url.host
    for origin in ("https://evil.example", f"https://{host}:8443"):
        refused = {
            (m, path): logged_in.request(m, url, json={}, headers={"origin": origin}).status_code
            for m, path, url in _calls(logged_in)
            if m != "GET"
        }
        assert set(refused.values()) == {403}, origin
