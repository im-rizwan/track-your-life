"""Jumu'ah is only on Fridays, and on a Friday it takes Zuhr's place."""

from datetime import date, timedelta

import pytest

from utils.assertions import assert_created, assert_error, assert_success
from utils.factories import daily_prayer_payload

pytestmark = pytest.mark.tracking

DAILY = "/api/v1/tracking/prayers/daily"


def _last_friday():
    today = date.today()
    return (today - timedelta(days=(today.weekday() - 4) % 7)).isoformat()


def _thursday_before():
    return (date.fromisoformat(_last_friday()) - timedelta(days=1)).isoformat()


def _log(api_client, headers, status_id, name, day):
    return api_client.post(
        DAILY, json=daily_prayer_payload(status_id, prayerName=name, date=day), headers=headers
    )


def test_jummah_on_a_friday_is_fine(api_client, auth_headers, prayer_status_id):
    assert_created(_log(api_client, auth_headers, prayer_status_id, "JUMMAH", _last_friday()))


def test_jummah_on_another_day_is_400(api_client, auth_headers, prayer_status_id):
    resp = _log(api_client, auth_headers, prayer_status_id, "JUMMAH", _thursday_before())
    assert_error(resp, 400, "JUMMAH_NOT_FRIDAY")


@pytest.mark.parametrize("first,second", [("JUMMAH", "ZUHR"), ("ZUHR", "JUMMAH")])
def test_zuhr_and_jummah_share_one_slot_on_friday(
    api_client, auth_headers, prayer_status_id, first, second
):
    friday = _last_friday()
    assert_created(_log(api_client, auth_headers, prayer_status_id, first, friday))
    resp = _log(api_client, auth_headers, prayer_status_id, second, friday)
    assert_error(resp, 409, "PRAYER_ALREADY_LOGGED")


def test_zuhr_on_thursday_does_not_block_friday_jummah(api_client, auth_headers, prayer_status_id):
    assert_created(_log(api_client, auth_headers, prayer_status_id, "ZUHR", _thursday_before()))
    assert_created(_log(api_client, auth_headers, prayer_status_id, "JUMMAH", _last_friday()))


def test_renaming_to_jummah_off_a_friday_is_400(api_client, auth_headers, prayer_status_id):
    log = assert_created(
        _log(api_client, auth_headers, prayer_status_id, "ZUHR", _thursday_before())
    )["data"]
    resp = api_client.put(f"{DAILY}/{log['id']}", json={"prayerName": "JUMMAH"}, headers=auth_headers)
    assert_error(resp, 400, "JUMMAH_NOT_FRIDAY")


def test_moving_jummah_off_friday_is_400(api_client, auth_headers, prayer_status_id):
    log = assert_created(
        _log(api_client, auth_headers, prayer_status_id, "JUMMAH", _last_friday())
    )["data"]
    resp = api_client.put(f"{DAILY}/{log['id']}", json={"date": _thursday_before()}, headers=auth_headers)
    assert_error(resp, 400, "JUMMAH_NOT_FRIDAY")


def test_moving_zuhr_onto_a_friday_with_jummah_is_409(api_client, auth_headers, prayer_status_id):
    friday = _last_friday()
    assert_created(_log(api_client, auth_headers, prayer_status_id, "JUMMAH", friday))
    zuhr = assert_created(
        _log(api_client, auth_headers, prayer_status_id, "ZUHR", _thursday_before())
    )["data"]
    resp = api_client.put(f"{DAILY}/{zuhr['id']}", json={"date": friday}, headers=auth_headers)
    assert_error(resp, 409, "PRAYER_ALREADY_LOGGED")


def test_switching_friday_zuhr_to_jummah_is_fine(api_client, auth_headers, prayer_status_id):
    """The log keeps its own slot, so it doesn't conflict with itself."""
    log = assert_created(
        _log(api_client, auth_headers, prayer_status_id, "ZUHR", _last_friday())
    )["data"]
    resp = api_client.put(f"{DAILY}/{log['id']}", json={"prayerName": "JUMMAH"}, headers=auth_headers)
    assert_success(resp)
    assert resp.json()["data"]["prayerName"] == "JUMMAH"
