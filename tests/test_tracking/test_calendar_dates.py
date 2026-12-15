"""Dates that don't exist on the calendar are refused with 422 (QA bug B1).

Before the fix, 2026-02-30 was saved as 2026-03-02 on logs, and dates such as
0000-01-01 or 9999-12-31 on intentions and list filters gave a 500.
"""

from datetime import date

import pytest

from utils.assertions import assert_created, assert_success, assert_validation_error
from utils.factories import dhikr_log_payload, intention_log_payload, today_str

pytestmark = pytest.mark.tracking

DHIKR = "/api/v1/tracking/dhikr"
INTENTIONS = "/api/v1/tracking/intentions"
SUMMARY = "/api/v1/tracking/summary"
SUMMARY_DAYS = "/api/v1/tracking/summary/days"


def _impossible_dates():
    """February 30 and April 31 of a year that keeps them inside the allowed window."""
    today = date.today()
    feb_year = today.year if today.month >= 3 else today.year - 1
    apr_year = today.year if today.month >= 5 else today.year - 1
    return [f"{feb_year}-02-30", f"{apr_year}-04-31"]


def _says_not_a_date(resp):
    assert "not a real calendar date" in resp.text, resp.text


@pytest.mark.parametrize("bad", _impossible_dates())
def test_log_date_must_exist(api_client, auth_headers, dhikr_type_id, bad):
    resp = api_client.post(DHIKR, json=dhikr_log_payload(dhikr_type_id, date=bad), headers=auth_headers)
    assert_validation_error(resp)
    _says_not_a_date(resp)


@pytest.mark.parametrize("bad", _impossible_dates())
def test_update_date_must_exist(api_client, auth_headers, dhikr_type_id, bad):
    log = assert_created(
        api_client.post(DHIKR, json=dhikr_log_payload(dhikr_type_id), headers=auth_headers)
    )["data"]
    resp = api_client.put(f"{DHIKR}/{log['id']}", json={"date": bad}, headers=auth_headers)
    assert_validation_error(resp)


@pytest.mark.parametrize("param", ["startDate", "endDate"])
@pytest.mark.parametrize("bad", ["2026-02-30", "0000-01-01", "9999-12-31", "2026-13-01"])
def test_list_filters_must_be_real_dates(api_client, auth_headers, param, bad):
    resp = api_client.get(DHIKR, params={param: bad}, headers=auth_headers)
    assert_validation_error(resp)


def test_real_leap_day_is_fine_as_a_filter(api_client, auth_headers):
    resp = api_client.get(DHIKR, params={"startDate": "2024-02-29"}, headers=auth_headers)
    assert_success(resp)


@pytest.mark.parametrize("field", ["startDate", "endDate"])
@pytest.mark.parametrize("bad", ["0000-01-01", "9999-12-31", "2026-02-30"])
def test_intention_hold_dates_must_be_real(api_client, auth_headers, intention_id, field, bad):
    payload = intention_log_payload(intention_id, **{field: bad})
    resp = api_client.post(INTENTIONS, json=payload, headers=auth_headers)
    assert_validation_error(resp)


def test_intention_with_real_hold_dates_is_saved(api_client, auth_headers, intention_id):
    payload = intention_log_payload(intention_id, startDate=today_str(), endDate=today_str())
    assert_created(api_client.post(INTENTIONS, json=payload, headers=auth_headers))


@pytest.mark.parametrize("bad", ["2026-02-30", "0000-01-01"])
def test_day_summary_date_must_be_real(api_client, auth_headers, bad):
    resp = api_client.get(SUMMARY, params={"date": bad}, headers=auth_headers)
    assert_validation_error(resp)


def test_days_summary_dates_must_be_real(api_client, auth_headers):
    resp = api_client.get(
        SUMMARY_DAYS,
        params={"startDate": "2026-02-27", "endDate": "2026-02-30"},
        headers=auth_headers,
    )
    assert_validation_error(resp)
