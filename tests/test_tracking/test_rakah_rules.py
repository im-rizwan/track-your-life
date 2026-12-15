"""Rakah count rules for other prayers (API check row 25).

Witr is often one rakah, and a type marked requiresRakahCount can't be
logged without a count.
"""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import other_prayer_payload

pytestmark = pytest.mark.tracking

OTHER = "/api/v1/tracking/prayers/other"
TYPES = "/api/v1/customization/other-prayer-types"


@pytest.fixture
def counted_type_id(api_client, auth_headers):
    resp = api_client.post(TYPES, json={"name": "Counted Nafl", "requiresRakahCount": True}, headers=auth_headers)
    return assert_created(resp)["data"]["id"]


@pytest.fixture
def uncounted_type_id(api_client, auth_headers):
    resp = api_client.post(TYPES, json={"name": "Uncounted Nafl", "requiresRakahCount": False}, headers=auth_headers)
    return assert_created(resp)["data"]["id"]


def test_one_rakah_is_allowed(api_client, auth_headers, counted_type_id):
    body = assert_created(
        api_client.post(OTHER, json=other_prayer_payload(counted_type_id, rakahs=1), headers=auth_headers)
    )
    assert body["data"]["rakahs"] == 1


def test_counted_type_without_rakahs_is_400(api_client, auth_headers, counted_type_id):
    payload = other_prayer_payload(counted_type_id)
    del payload["rakahs"]
    resp = api_client.post(OTHER, json=payload, headers=auth_headers)
    assert_error(resp, 400, "RAKAHS_REQUIRED")


def test_uncounted_type_without_rakahs_is_fine(api_client, auth_headers, uncounted_type_id):
    payload = other_prayer_payload(uncounted_type_id)
    del payload["rakahs"]
    body = assert_created(api_client.post(OTHER, json=payload, headers=auth_headers))
    assert body["data"]["rakahs"] is None


def test_clearing_rakahs_on_a_counted_type_is_400(api_client, auth_headers, counted_type_id):
    created = assert_created(
        api_client.post(OTHER, json=other_prayer_payload(counted_type_id, rakahs=3), headers=auth_headers)
    )
    resp = api_client.put(f"{OTHER}/{created['data']['id']}", json={"rakahs": None}, headers=auth_headers)
    assert_error(resp, 400, "RAKAHS_REQUIRED")


def test_switching_to_a_counted_type_needs_rakahs(
    api_client, auth_headers, counted_type_id, uncounted_type_id
):
    payload = other_prayer_payload(uncounted_type_id)
    del payload["rakahs"]
    created = assert_created(api_client.post(OTHER, json=payload, headers=auth_headers))
    log_id = created["data"]["id"]

    resp = api_client.put(f"{OTHER}/{log_id}", json={"otherPrayerTypeId": counted_type_id}, headers=auth_headers)
    assert_error(resp, 400, "RAKAHS_REQUIRED")

    resp = api_client.put(
        f"{OTHER}/{log_id}", json={"otherPrayerTypeId": counted_type_id, "rakahs": 2}, headers=auth_headers
    )
    assert_success(resp)
