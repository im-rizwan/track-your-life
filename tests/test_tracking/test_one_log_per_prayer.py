"""One daily prayer log per prayer and date (API check row 24)."""

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import daily_prayer_payload, today_str, yesterday_str

pytestmark = pytest.mark.tracking

DAILY = "/api/v1/tracking/prayers/daily"


def _log(api_client, headers, status_id, **overrides):
    return api_client.post(DAILY, json=daily_prayer_payload(status_id, **overrides), headers=headers)


def test_second_log_for_same_prayer_and_day_is_409(api_client, auth_headers, prayer_status_id):
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ASR"))
    resp = _log(api_client, auth_headers, prayer_status_id, prayerName="ASR")
    assert_error(resp, 409, "PRAYER_ALREADY_LOGGED")


def test_other_prayers_and_days_are_fine(api_client, auth_headers, prayer_status_id):
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ASR"))
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ISHA"))
    assert_created(
        _log(api_client, auth_headers, prayer_status_id, prayerName="ASR", date=yesterday_str())
    )


def test_other_users_do_not_conflict(
    api_client, auth_headers, second_auth_headers, prayer_status_id
):
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="FAJR"))
    assert_created(_log(api_client, second_auth_headers, prayer_status_id, prayerName="FAJR"))


def test_update_into_an_existing_slot_is_409(api_client, auth_headers, prayer_status_id):
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="MAGHRIB"))
    other = assert_created(
        _log(api_client, auth_headers, prayer_status_id, prayerName="MAGHRIB", date=yesterday_str())
    )
    resp = api_client.put(
        f"{DAILY}/{other['data']['id']}", json={"date": today_str()}, headers=auth_headers
    )
    assert_error(resp, 409, "PRAYER_ALREADY_LOGGED")


def test_update_keeping_its_own_slot_is_fine(api_client, auth_headers, prayer_status_id):
    created = assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ZUHR"))
    resp = api_client.put(
        f"{DAILY}/{created['data']['id']}",
        json={"prayerName": "ZUHR", "date": today_str(), "khushuRating": 3},
        headers=auth_headers,
    )
    assert_success(resp)


def test_delete_frees_the_slot(api_client, auth_headers, prayer_status_id):
    created = assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ISHA"))
    assert api_client.delete(f"{DAILY}/{created['data']['id']}", headers=auth_headers).status_code in (200, 204)
    assert_created(_log(api_client, auth_headers, prayer_status_id, prayerName="ISHA"))
