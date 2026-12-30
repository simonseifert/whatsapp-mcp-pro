"""The shared server must free its port quickly when stopped, whatever a client or a tool is stuck on."""

import signal
import socket
import subprocess
import sys
import time
from pathlib import Path

import pytest

import serve_http

# The app the child serves: every request ends up in a thread that does not come back.
CHILD = """
import asyncio, sys, time
from serve_http import serve

async def app(scope, receive, send):
    if scope["type"] == "lifespan":
        while True:
            message = await receive()
            await send({"type": message["type"] + ".complete"})
            if message["type"] == "lifespan.shutdown":
                return
    await asyncio.to_thread(time.sleep, 60)

sys.exit(serve(app, "127.0.0.1", int(sys.argv[1])))
"""


@pytest.mark.skipif(sys.platform == "win32", reason="services are stopped with SIGTERM on POSIX only")
def test_a_stuck_request_does_not_hold_up_a_stop() -> None:
    with socket.socket() as s:
        s.bind(("127.0.0.1", 0))
        port = s.getsockname()[1]
    child = subprocess.Popen([sys.executable, "-c", CHILD, str(port)], cwd=Path(serve_http.__file__).parent)
    try:
        deadline = time.monotonic() + 30
        while True:
            try:
                client = socket.create_connection(("127.0.0.1", port), 1)
                break
            except OSError:
                assert time.monotonic() < deadline and child.poll() is None, "server did not start"
                time.sleep(0.1)
        with client:
            client.sendall(b"GET / HTTP/1.1\r\nHost: x\r\n\r\n")
            time.sleep(0.5)
            child.send_signal(signal.SIGTERM)
            # Either the deadline (0) or uvicorn passing the signal on: systemd counts both as a clean stop.
            assert child.wait(timeout=serve_http.EXIT_SECONDS + 10) in (0, -signal.SIGTERM)
    finally:
        child.kill()
        child.wait()
