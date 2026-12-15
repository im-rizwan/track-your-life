"""A wrong email takes about as long as a wrong password (QA finding: login timing).

Before the fix, an unknown email answered in a few milliseconds and a known one
in about 300, which told anyone whether an address had an account.
"""

import statistics
import time
import uuid

import pytest

pytestmark = [pytest.mark.auth, pytest.mark.slow]

LOGIN = "/api/v1/auth/login"


def _median_ms(api_client, email, tries=3):
    times = []
    for _ in range(tries):
        start = time.perf_counter()
        resp = api_client.post(LOGIN, json={"email": email, "password": "Wrong-password-1!"})
        times.append((time.perf_counter() - start) * 1000)
        assert resp.status_code == 401, resp.text
    return statistics.median(times)


def test_unknown_email_is_not_much_faster(api_client, registered_user):
    known = _median_ms(api_client, registered_user["email"])
    unknown = _median_ms(api_client, f"nobody_{uuid.uuid4().hex[:10]}@example.com")
    # Generous margin: both paths run one bcrypt compare, so they should be close.
    assert unknown > known * 0.5, f"unknown {unknown:.0f}ms vs known {known:.0f}ms"


def _fifth_attempt_ms(api_client, email):
    for _ in range(4):
        api_client.post(LOGIN, json={"email": email, "password": "Wrong-password-1!"})
    start = time.perf_counter()
    resp = api_client.post(LOGIN, json={"email": email, "password": "Wrong-password-1!"})
    return (time.perf_counter() - start) * 1000, resp


def test_the_attempt_that_locks_is_not_faster_for_an_unknown_email(api_client, registered_user):
    """The 5th wrong password locks the account; an unknown email must take as long there too."""
    known_ms, known = _fifth_attempt_ms(api_client, registered_user["email"])
    unknown_ms, unknown = _fifth_attempt_ms(api_client, f"nobody_{uuid.uuid4().hex[:10]}@example.com")
    assert known.status_code == unknown.status_code == 401
    assert known.json()["error"]["code"] == unknown.json()["error"]["code"] == "PASSWORD_RESET_REQUIRED"
    assert unknown_ms > known_ms * 0.5, f"unknown {unknown_ms:.0f}ms vs known {known_ms:.0f}ms"
