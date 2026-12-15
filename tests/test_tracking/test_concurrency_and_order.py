"""Parallel prayer logs and stable paging (QA bugs B7 and B8)."""

from concurrent.futures import ThreadPoolExecutor

import pytest
import requests

from utils.assertions import assert_created, assert_success
from utils.factories import daily_prayer_payload, dhikr_log_payload

pytestmark = pytest.mark.tracking

DAILY = "/api/v1/tracking/prayers/daily"
DHIKR = "/api/v1/tracking/dhikr"


def test_parallel_logs_for_one_prayer_save_once(api_client, auth_headers, prayer_status_id):
    """Six taps at once used to save three Fajr logs for the same day."""
    url = f"{api_client.base_url}{DAILY}"
    payload = daily_prayer_payload(prayer_status_id, prayerName="FAJR")

    def post(_):
        return requests.post(url, json=payload, headers=auth_headers, timeout=30).status_code

    with ThreadPoolExecutor(max_workers=6) as pool:
        codes = sorted(pool.map(post, range(6)))

    assert codes.count(201) == 1, codes
    assert codes.count(409) == 5, codes
    listed = assert_success(api_client.get(DAILY, params={"limit": 100}, headers=auth_headers))
    fajr = [log for log in listed["data"]["items"] if log["prayerName"] == "FAJR"]
    assert len(fajr) == 1


def test_parallel_moves_into_one_slot_save_once(api_client, auth_headers, prayer_status_id):
    url = f"{api_client.base_url}{DAILY}"
    ids = [
        assert_created(
            api_client.post(DAILY, json=daily_prayer_payload(prayer_status_id, prayerName=name), headers=auth_headers)
        )["data"]["id"]
        for name in ["ZUHR", "ASR", "MAGHRIB"]
    ]

    def move(log_id):
        return requests.put(f"{url}/{log_id}", json={"prayerName": "ISHA"}, headers=auth_headers, timeout=30).status_code

    with ThreadPoolExecutor(max_workers=3) as pool:
        codes = sorted(pool.map(move, ids))
    assert codes == [200, 409, 409], codes


def test_paging_through_same_day_logs_shows_each_once(api_client, auth_headers, dhikr_type_id):
    """30 logs on one day, paged 7 at a time, used to repeat some and skip others."""
    created = {
        assert_created(
            api_client.post(DHIKR, json=dhikr_log_payload(dhikr_type_id, count=i + 1), headers=auth_headers)
        )["data"]["id"]
        for i in range(30)
    }

    seen = []
    for page in range(1, 6):
        resp = api_client.get(DHIKR, params={"page": page, "limit": 7}, headers=auth_headers)
        seen += [log["id"] for log in assert_success(resp)["data"]["items"]]

    assert len(seen) == 30
    assert set(seen) == created

    whole = assert_success(api_client.get(DHIKR, params={"limit": 100}, headers=auth_headers))
    assert [log["id"] for log in whole["data"]["items"]] == seen
