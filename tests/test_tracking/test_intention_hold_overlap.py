"""The intention log date filter keeps holds whose range overlaps it (API check row 32)."""

from datetime import date, timedelta

import pytest

from utils.factories import intention_log_payload

pytestmark = pytest.mark.tracking

URL = "/api/v1/tracking/intentions"


def _day(offset):
    return (date.today() + timedelta(days=offset)).isoformat()


def _log(api_client, headers, intention_id, **fields):
    resp = api_client.post(
        URL, json=intention_log_payload(intention_id, **fields), headers=headers
    )
    assert resp.status_code == 201, resp.text
    return resp.json()["data"]["id"]


def test_holding_on_a_day_lists_every_hold_covering_it(
    api_client, auth_headers, intention_id
):
    covers = _log(
        api_client, auth_headers, intention_id,
        date=_day(-20), startDate=_day(-20), endDate=_day(-2),
    )
    ended = _log(
        api_client, auth_headers, intention_id,
        date=_day(-20), startDate=_day(-20), endDate=_day(-10),
    )
    ongoing = _log(api_client, auth_headers, intention_id, date=_day(-30), startDate=_day(-30))
    that_day = _log(api_client, auth_headers, intention_id, date=_day(-5))
    other_day = _log(api_client, auth_headers, intention_id, date=_day(-6))
    not_started = _log(
        api_client, auth_headers, intention_id,
        date=_day(-6), startDate=_day(-4), endDate=_day(-1),
    )

    resp = api_client.get(
        URL,
        params={"startDate": _day(-5), "endDate": _day(-5), "limit": 100},
        headers=auth_headers,
    )

    assert resp.status_code == 200, resp.text
    ids = {item["id"] for item in resp.json()["data"]["items"]}
    assert {covers, ongoing, that_day} <= ids
    assert not ids & {ended, other_day, not_started}


def test_range_filter_without_end_lists_holds_still_running(
    api_client, auth_headers, intention_id
):
    running = _log(
        api_client, auth_headers, intention_id,
        date=_day(-40), startDate=_day(-40), endDate=_day(-3),
    )
    finished = _log(
        api_client, auth_headers, intention_id,
        date=_day(-40), startDate=_day(-40), endDate=_day(-8),
    )

    resp = api_client.get(URL, params={"startDate": _day(-7)}, headers=auth_headers)

    ids = {item["id"] for item in resp.json()["data"]["items"]}
    assert running in ids
    assert finished not in ids
