"""GET /tracking/summary returns one day across all tracking lists (API check row 31)."""

from datetime import date, timedelta

import pytest

from utils.factories import (
    daily_prayer_payload,
    dhikr_log_payload,
    intention_log_payload,
    quran_log_payload,
    sleep_log_payload,
    task_payload,
)

pytestmark = pytest.mark.tracking

URL = "/api/v1/tracking/summary"
LISTS = [
    "dailyPrayers",
    "otherPrayers",
    "quran",
    "dhikr",
    "fasting",
    "charity",
    "islamicStudy",
    "skills",
    "fitness",
    "nutrition",
    "sleep",
    "fitrahPractices",
    "tasks",
    "intentions",
]


def _day(offset=0):
    return (date.today() + timedelta(days=offset)).isoformat()


def _post(api_client, headers, path, payload):
    resp = api_client.post(f"/api/v1/tracking/{path}", json=payload, headers=headers)
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]["id"]


def test_empty_day_has_all_lists(api_client, auth_headers):
    resp = api_client.get(URL, params={"date": _day()}, headers=auth_headers)
    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert data["date"] == _day()
    for key in LISTS:
        assert data[key] == [], key


def test_summary_holds_that_days_logs_only(
    api_client,
    auth_headers,
    prayer_status_id,
    quran_activity_type_id,
    dhikr_type_id,
    intention_id,
):
    day = _day(-3)
    prayer = _post(api_client, auth_headers, "prayers/daily", daily_prayer_payload(prayer_status_id, date=day))
    quran = _post(api_client, auth_headers, "quran", quran_log_payload(quran_activity_type_id, date=day))
    dhikr = _post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=day))
    task = _post(api_client, auth_headers, "tasks", task_payload(date=day))
    other_day = _post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=_day(-2)))
    hold = _post(
        api_client, auth_headers, "intentions",
        intention_log_payload(intention_id, date=_day(-10), startDate=_day(-10)),
    )

    resp = api_client.get(URL, params={"date": day}, headers=auth_headers)

    assert resp.status_code == 200, resp.text
    data = resp.json()["data"]
    assert [p["id"] for p in data["dailyPrayers"]] == [prayer]
    assert data["dailyPrayers"][0]["prayerStatus"]["id"] == prayer_status_id
    assert [q["id"] for q in data["quran"]] == [quran]
    assert [d["id"] for d in data["dhikr"]] == [dhikr]
    assert other_day not in [d["id"] for d in data["dhikr"]]
    assert [t["id"] for t in data["tasks"]] == [task]
    assert [i["id"] for i in data["intentions"]] == [hold]


def test_summary_is_per_person(
    api_client, auth_headers, second_auth_headers, dhikr_type_id
):
    _post(api_client, auth_headers, "dhikr", dhikr_log_payload(dhikr_type_id, date=_day()))
    resp = api_client.get(URL, params={"date": _day()}, headers=second_auth_headers)
    assert resp.json()["data"]["dhikr"] == []


@pytest.mark.parametrize("params", [{}, {"date": "15-12-2026"}, {"date": "2026-02-31x"}])
def test_bad_or_missing_date_returns_422(api_client, auth_headers, params):
    resp = api_client.get(URL, params=params, headers=auth_headers)
    assert resp.status_code == 422, resp.text


def test_requires_auth(api_client):
    assert api_client.get(URL, params={"date": _day()}).status_code == 401
