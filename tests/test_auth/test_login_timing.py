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
