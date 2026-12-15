"""Entry counts per day over a range, for the Rhythm views. API check row 31."""

from datetime import date, timedelta

import pytest

from utils.factories import dhikr_log_payload

pytestmark = pytest.mark.tracking

URL = "/api/v1/tracking/summary/days"


def test_counts_per_day(api_client, auth_headers):
    types = api_client.get("/api/v1/customization/dhikr-types", headers=auth_headers)
    type_id = types.json()["data"][0]["id"]
    d1 = (date.today() - timedelta(days=3)).isoformat()
    d2 = (date.today() - timedelta(days=1)).isoformat()
    for day in (d1, d1, d2):
        r = api_client.post(
            "/api/v1/tracking/dhikr",
            json={**dhikr_log_payload(type_id), "date": day},
            headers=auth_headers,
        )
        assert r.status_code == 201, r.text
    resp = api_client.get(URL, params={"startDate": d1, "endDate": d2}, headers=auth_headers)
    assert resp.status_code == 200, resp.text
    days = {d["date"]: d for d in resp.json()["data"]["days"]}
    assert set(days) == {d1, d2}
    assert days[d1]["counts"]["dhikr"] == 2
    assert days[d1]["total"] == 2
    assert days[d2]["counts"] == {"dhikr": 1}


@pytest.mark.parametrize(
    "start,end",
    [("2026-02-10", "2026-02-01"), ("2025-01-01", "2026-01-02"), ("2026-13-01", "2026-12-31")],
)
def test_bad_ranges(api_client, auth_headers, start, end):
    resp = api_client.get(URL, params={"startDate": start, "endDate": end}, headers=auth_headers)
    assert resp.status_code == 422, resp.text


def test_full_year_allowed(api_client, auth_headers):
    resp = api_client.get(
        URL, params={"startDate": "2024-01-01", "endDate": "2024-12-31"}, headers=auth_headers
    )
    assert resp.status_code == 200, resp.text
