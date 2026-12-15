"""Request validation errors name each bad field (API check row 21).

The design shows each error under its field, so a 422 from request
validation carries code VALIDATION_ERROR and one details entry per field.
"""

import pytest

from utils.assertions import assert_error

pytestmark = pytest.mark.cross_cutting


def test_body_errors_carry_field_paths(api_client, auth_headers):
    resp = api_client.put(
        "/api/v1/prayer-times/config",
        json={
            "calculationMode": "MANUAL",
            "manualTimes": {
                "fajr": "5am",
                "zuhr": "12:15",
                "asr": "15:45",
                "maghrib": "18:30",
                "isha": "20:00",
            },
        },
        headers=auth_headers,
    )
    body = assert_error(resp, 422, "VALIDATION_ERROR")
    details = body["error"]["details"]
    assert isinstance(details, list) and details
    fajr = [d for d in details if d["path"] == "manualTimes.fajr"]
    assert fajr, details
    assert fajr[0]["location"] == "body"
    assert fajr[0]["message"]
    # The joined message is still there for older clients
    assert fajr[0]["message"] in body["error"]["message"]


def test_every_bad_field_is_listed(api_client, auth_headers):
    resp = api_client.put(
        "/api/v1/users/profile",
        json={"age": 2, "latitude": 200, "longitude": 10},
        headers=auth_headers,
    )
    body = assert_error(resp, 422, "VALIDATION_ERROR")
    paths = {d["path"] for d in body["error"]["details"]}
    assert {"age", "latitude"} <= paths


def test_query_errors_say_query(api_client, auth_headers):
    resp = api_client.get(
        "/api/v1/tracking/prayers/daily",
        params={"limit": 1000},
        headers=auth_headers,
    )
    body = assert_error(resp, 422, "VALIDATION_ERROR")
    entry = body["error"]["details"][0]
    assert entry["location"] == "query"
    assert entry["path"] == "limit"


def test_non_validation_errors_have_no_details(api_client, auth_headers):
    resp = api_client.get("/api/v1/prayer-times/config", headers=auth_headers)
    body = assert_error(resp, 404)
    assert "details" not in body["error"]


def test_a_badly_formatted_date_gets_one_error(api_client, auth_headers):
    """The format error alone, not also 'not a real date' and 'out of range'."""
    resp = api_client.get("/api/v1/tracking/dhikr", params={"startDate": "2026/12/01"}, headers=auth_headers)
    body = assert_error(resp, 422, "VALIDATION_ERROR")
    on_field = [d for d in body["error"]["details"] if d["path"] == "startDate"]
    assert len(on_field) == 1, on_field
    assert "YYYY-MM-DD" in on_field[0]["message"]
