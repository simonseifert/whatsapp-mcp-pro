"""The log must not carry phone numbers, chat ids or data that an error quotes."""

import logging

from lib.utils import _RedactingFormatter, redact


def test_long_numbers_are_shortened() -> None:
    assert redact("chat 15550001234@s.whatsapp.net") == "chat …1234@s.whatsapp.net"
    assert redact("group 120363000000009876@g.us") == "group …9876@g.us"
    assert redact("HTTP 503 after 30 s, message 3EB0AA11BB22CC33") == "HTTP 503 after 30 s, message 3EB0AA11BB22CC33"


def test_quoted_data_is_cut() -> None:
    assert redact("Could not decode to UTF-8 column 'content' with text 'secret words'").endswith("with text '…")
    assert "secret" not in redact("bad [type=x, input_value='secret', input_type=str]")


def test_the_formatter_covers_tracebacks() -> None:
    try:
        raise ValueError("no chat 15550001234@s.whatsapp.net")
    except ValueError as exc:
        record = logging.LogRecord("x", logging.ERROR, __file__, 1, "failed", (), (type(exc), exc, exc.__traceback__))
    line = _RedactingFormatter("%(message)s").format(record)
    assert "15550001234" not in line
    assert "…1234@s.whatsapp.net" in line
