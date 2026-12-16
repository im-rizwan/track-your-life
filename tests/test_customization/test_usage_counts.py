"""List items carry usageCount, and a blocked remove says how many logs use the item.

API check row 35.
"""

import uuid

import pytest

from utils.factories import dhikr_log_payload

pytestmark = pytest.mark.customization

DHIKR_TYPES = "/api/v1/customization/dhikr-types"


def _new_dhikr_type(api_client, headers):
    resp = api_client.post(
        DHIKR_TYPES, json={"name": f"Usage {uuid.uuid4().hex[:8]}"}, headers=headers
    )
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]["id"]


def _usage(api_client, headers, item_id):
    resp = api_client.get(DHIKR_TYPES, headers=headers)
    assert resp.status_code == 200, resp.text
    return next(i["usageCount"] for i in resp.json()["data"] if i["id"] == item_id)


def test_list_counts_only_your_own_logs(api_client, auth_headers):
    item_id = _new_dhikr_type(api_client, auth_headers)
    assert _usage(api_client, auth_headers, item_id) == 0

    for _ in range(2):
        resp = api_client.post(
            "/api/v1/tracking/dhikr", json=dhikr_log_payload(item_id), headers=auth_headers
        )
        assert resp.status_code == 201, resp.text

    assert _usage(api_client, auth_headers, item_id) == 2


def test_every_built_in_item_has_a_count(api_client, auth_headers):
    resp = api_client.get(DHIKR_TYPES, headers=auth_headers)
    assert resp.status_code == 200, resp.text
    assert all(isinstance(i["usageCount"], int) for i in resp.json()["data"])


def test_remove_in_use_returns_count(api_client, auth_headers):
    item_id = _new_dhikr_type(api_client, auth_headers)
    resp = api_client.post(
        "/api/v1/tracking/dhikr", json=dhikr_log_payload(item_id), headers=auth_headers
    )
    assert resp.status_code == 201, resp.text

    resp = api_client.delete(f"{DHIKR_TYPES}/{item_id}", headers=auth_headers)
    assert resp.status_code == 409, resp.text
    error = resp.json()["error"]
    assert error["code"] == "ITEM_IN_USE"
    assert error["details"] == {"usageCount": 1, "canArchive": True}
