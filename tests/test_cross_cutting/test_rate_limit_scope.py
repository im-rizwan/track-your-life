"""The general API limit is counted per account once signed in, per address otherwise.

tests/.env.test sets 100000 per address and 50000 per account, so the
RateLimit-Limit header shows which budget a request was counted against.
"""

import pytest

pytestmark = pytest.mark.cross_cutting

PROFILE = "/api/v1/users/profile"
PER_ADDRESS = 100000
PER_ACCOUNT = 50000


def _limit(resp):
    return int(resp.headers["RateLimit-Limit"]), int(resp.headers["RateLimit-Remaining"])


def test_signed_in_requests_use_the_account_budget(api_client, auth_headers):
    resp = api_client.get(PROFILE, headers=auth_headers)
    assert resp.status_code == 200, resp.text
    assert _limit(resp)[0] == PER_ACCOUNT


def test_requests_without_a_token_use_the_address_budget(api_client):
    resp = api_client.get(PROFILE)
    assert resp.status_code == 401
    assert _limit(resp)[0] == PER_ADDRESS


def test_a_bad_token_uses_the_address_budget(api_client):
    resp = api_client.get(PROFILE, headers={"Authorization": "Bearer not-a-real-token"})
    assert resp.status_code == 401
    assert _limit(resp)[0] == PER_ADDRESS


def test_each_account_has_its_own_count(api_client, auth_headers, second_auth_headers):
    for _ in range(3):
        api_client.get(PROFILE, headers=auth_headers)
    first = _limit(api_client.get(PROFILE, headers=auth_headers))[1]
    second = _limit(api_client.get(PROFILE, headers=second_auth_headers))[1]
    assert second > first


def test_health_is_not_limited(api_client):
    resp = api_client.get("/api/v1/health")
    assert resp.status_code == 200
    assert "RateLimit-Limit" not in resp.headers
