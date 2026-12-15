"""Input the server used to choke on now gets a clean 4xx (QA bugs B2, B11 and the request id)."""

import json
import uuid

import pytest

from utils.assertions import assert_created, assert_error, assert_validation_error
from utils.factories import task_payload

pytestmark = pytest.mark.cross_cutting

TASKS = "/api/v1/tracking/tasks"
REGISTER = "/api/v1/auth/register"


def test_nul_character_in_body_is_422(api_client, auth_headers):
    resp = api_client.post(TASKS, json=task_payload(title="milk\u0000bread"), headers=auth_headers)
    body = assert_validation_error(resp)
    assert body["error"]["code"] == "VALIDATION_ERROR"
    assert "NUL" in resp.text


def test_nul_character_in_query_is_422(api_client, auth_headers):
    resp = api_client.get(TASKS, params={"startDate": "2026-01-01\u0000"}, headers=auth_headers)
    assert_validation_error(resp)


def test_nul_character_before_sign_in_is_422(api_client):
    resp = api_client.post(
        REGISTER,
        json={"email": f"nul_{uuid.uuid4().hex[:8]}@example.com", "password": "Secret\u0000123!"},
    )
    assert_validation_error(resp)


def test_deeply_nested_json_is_not_a_500(api_client, auth_headers):
    """The NUL check walks the whole body, so it must cope with deep nesting."""
    deep = "[" * 5000 + "]" * 5000
    raw = '{"title":"Deep","date":"%s","extra":%s}' % (task_payload()["date"], deep)
    resp = api_client.post(TASKS, data=raw, headers={**auth_headers, "Content-Type": "application/json"})
    assert resp.status_code < 500, resp.text


def test_nul_character_deep_inside_is_found(api_client, auth_headers):
    nested = {"a": [{"b": ["ok", "bad\u0000"]}]}
    resp = api_client.post(TASKS, json=task_payload(extra=nested), headers=auth_headers)
    body = assert_validation_error(resp)
    assert body["error"]["details"][0]["path"] == "extra.a.0.b.1"


def test_other_unicode_is_still_fine(api_client, auth_headers):
    assert_created(
        api_client.post(TASKS, json=task_payload(title="Read Sūrat al-Kahf ✓"), headers=auth_headers)
    )


def test_body_over_the_limit_is_413(api_client, auth_headers):
    big = json.dumps(task_payload(title="x", description="y" * (1_100_000)))
    resp = api_client.post(
        TASKS, data=big, headers={**auth_headers, "Content-Type": "application/json"}
    )
    assert_error(resp, 413, "PAYLOAD_TOO_LARGE")


def test_broken_json_is_still_400(api_client, auth_headers):
    resp = api_client.post(
        TASKS, data="{not json", headers={**auth_headers, "Content-Type": "application/json"}
    )
    assert resp.status_code == 400, resp.text
    assert resp.json()["success"] is False


def test_safe_request_id_is_echoed(api_client):
    rid = "client-req.123:abc"
    resp = api_client.get("/api/v1/health", headers={"X-Request-ID": rid})
    assert resp.headers.get("X-Request-ID") == rid


@pytest.mark.parametrize("rid", ["a" * 5000, "has spaces in it", "<script>"])
def test_unsafe_request_id_is_replaced(api_client, rid):
    resp = api_client.get("/api/v1/health", headers={"X-Request-ID": rid})
    echoed = resp.headers.get("X-Request-ID")
    assert echoed and echoed != rid
    assert len(echoed) <= 128


def test_cors_preflight_allows_idempotency_key(api_client):
    resp = api_client.session.options(
        f"{api_client.base_url}{TASKS}",
        headers={
            "Origin": "http://example.com",
            "Access-Control-Request-Method": "POST",
            "Access-Control-Request-Headers": "authorization,content-type,idempotency-key,x-request-id",
        },
    )
    allowed = resp.headers.get("access-control-allow-headers", "").lower()
    assert "idempotency-key" in allowed
    assert "x-request-id" in allowed


def test_cors_exposes_replay_and_rate_limit_headers(api_client):
    resp = api_client.get("/api/v1/health", headers={"Origin": "http://example.com"})
    exposed = resp.headers.get("access-control-expose-headers", "").lower()
    for name in ["idempotent-replayed", "x-request-id", "ratelimit-remaining"]:
        assert name in exposed
