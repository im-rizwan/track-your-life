"""Caps on dhikr count, study minutes and sleep length, and the movement units list.

API check rows 37 and 40.
"""

from datetime import datetime, timedelta, timezone

import pytest

from utils.factories import dhikr_log_payload, today_str

pytestmark = pytest.mark.tracking


def _first_id(api_client, headers, slug):
    resp = api_client.get(f"/api/v1/customization/{slug}", headers=headers)
    assert resp.status_code == 200, resp.text
    return resp.json()["data"][0]["id"]


def test_dhikr_count_cap(api_client, auth_headers):
    type_id = _first_id(api_client, auth_headers, "dhikr-types")
    url = "/api/v1/tracking/dhikr"
    ok = api_client.post(url, json=dhikr_log_payload(type_id, count=100000), headers=auth_headers)
    assert ok.status_code == 201, ok.text
    too_many = api_client.post(
        url, json=dhikr_log_payload(type_id, count=100001), headers=auth_headers
    )
    assert too_many.status_code == 422, too_many.text


def test_study_minutes_cap(api_client, auth_headers):
    body = {
        "subjectId": _first_id(api_client, auth_headers, "islamic-study-subjects"),
        "studyModeId": _first_id(api_client, auth_headers, "study-modes"),
        "date": today_str(),
    }
    url = "/api/v1/tracking/islamic-study"
    ok = api_client.post(url, json={**body, "durationMins": 1440}, headers=auth_headers)
    assert ok.status_code == 201, ok.text
    too_long = api_client.post(url, json={**body, "durationMins": 1441}, headers=auth_headers)
    assert too_long.status_code == 422, too_long.text


def test_sleep_longer_than_a_day_is_refused(api_client, auth_headers):
    bed = datetime.now(timezone.utc).replace(microsecond=0) - timedelta(hours=30)
    body = {
        "bedtime": bed.isoformat().replace("+00:00", "Z"),
        "wakeupTime": (bed + timedelta(hours=25)).isoformat().replace("+00:00", "Z"),
        "date": today_str(),
    }
    resp = api_client.post("/api/v1/tracking/sleep", json=body, headers=auth_headers)
    assert resp.status_code == 400, resp.text


@pytest.mark.parametrize("unit,status", [("reps", 201), ("mins", 422)])
def test_movement_units(api_client, auth_headers, unit, status):
    body = {
        "fitnessActivityId": _first_id(api_client, auth_headers, "fitness-activities"),
        "quantity": 10,
        "quantityUnit": unit,
        "date": today_str(),
    }
    resp = api_client.post("/api/v1/tracking/fitness", json=body, headers=auth_headers)
    assert resp.status_code == status, resp.text
