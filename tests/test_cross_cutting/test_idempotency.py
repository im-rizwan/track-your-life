"""POSTs with an Idempotency-Key can be retried without saving twice (API check row 34)."""

import uuid

import pytest

from utils.factories import dhikr_log_payload, task_payload

URL = "/api/v1/tracking/tasks"


def _headers(auth_headers, key):
    return {**auth_headers, "Idempotency-Key": key}


def _count_tasks(api_client, auth_headers):
    resp = api_client.get(URL, params={"limit": 100}, headers=auth_headers)
    return resp.json()["data"]["total"]


def test_retry_with_same_key_returns_first_response_and_saves_once(api_client, auth_headers):
    key = str(uuid.uuid4())
    payload = task_payload(title="Offline task")

    first = api_client.post(URL, json=payload, headers=_headers(auth_headers, key))
    again = api_client.post(URL, json=payload, headers=_headers(auth_headers, key))

    assert first.status_code == 201, first.text
    assert again.status_code == 201, again.text
    assert again.json() == first.json()
    assert again.headers.get("Idempotent-Replayed") == "true"
    assert "Idempotent-Replayed" not in first.headers
    assert _count_tasks(api_client, auth_headers) == 1


def test_different_keys_save_twice(api_client, auth_headers):
    payload = task_payload(title="Two tasks")
    for _ in range(2):
        resp = api_client.post(URL, json=payload, headers=_headers(auth_headers, str(uuid.uuid4())))
        assert resp.status_code == 201, resp.text
    assert _count_tasks(api_client, auth_headers) == 2


def test_no_key_keeps_old_behaviour(api_client, auth_headers):
    payload = task_payload(title="No key")
    api_client.post(URL, json=payload, headers=auth_headers)
    api_client.post(URL, json=payload, headers=auth_headers)
    assert _count_tasks(api_client, auth_headers) == 2


def test_same_key_with_different_body_returns_422(api_client, auth_headers):
    key = str(uuid.uuid4())
    api_client.post(URL, json=task_payload(title="First"), headers=_headers(auth_headers, key))
    resp = api_client.post(URL, json=task_payload(title="Second"), headers=_headers(auth_headers, key))
    assert resp.status_code == 422, resp.text
    assert resp.json()["error"]["code"] == "IDEMPOTENCY_KEY_REUSED"


def test_keys_belong_to_one_person(api_client, auth_headers, second_auth_headers):
    key = str(uuid.uuid4())
    payload = task_payload(title="Shared key")
    api_client.post(URL, json=payload, headers=_headers(auth_headers, key))
    resp = api_client.post(URL, json=payload, headers=_headers(second_auth_headers, key))
    assert resp.status_code == 201, resp.text
    assert "Idempotent-Replayed" not in resp.headers
    assert _count_tasks(api_client, second_auth_headers) == 1


def test_validation_error_is_replayed_too(api_client, auth_headers):
    key = str(uuid.uuid4())
    first = api_client.post(URL, json={"title": ""}, headers=_headers(auth_headers, key))
    again = api_client.post(URL, json={"title": ""}, headers=_headers(auth_headers, key))
    assert first.status_code == 422
    assert again.status_code == 422
    assert again.headers.get("Idempotent-Replayed") == "true"


@pytest.mark.parametrize("key", ["", "x" * 256])
def test_bad_key_returns_400(api_client, auth_headers, key):
    resp = api_client.post(URL, json=task_payload(), headers=_headers(auth_headers, key))
    assert resp.status_code == 400, resp.text
    assert resp.json()["error"]["code"] == "INVALID_IDEMPOTENCY_KEY"


def test_works_on_other_tracking_lists(api_client, auth_headers, db_connection):
    resp = api_client.get("/api/v1/customization/dhikr-types", headers=auth_headers)
    dhikr_type_id = resp.json()["data"][0]["id"]
    key = str(uuid.uuid4())
    payload = dhikr_log_payload(dhikr_type_id)
    first = api_client.post("/api/v1/tracking/dhikr", json=payload, headers=_headers(auth_headers, key))
    again = api_client.post("/api/v1/tracking/dhikr", json=payload, headers=_headers(auth_headers, key))
    assert first.json()["data"]["id"] == again.json()["data"]["id"]
