"""Manual prayer times have to be in the order the prayers happen."""

import pytest

from utils.assertions import assert_error

pytestmark = pytest.mark.prayer_times

CONFIG = "/api/v1/prayer-times/config"
GOOD = {"fajr": "05:30", "zuhr": "12:15", "asr": "15:45", "maghrib": "18:30", "isha": "20:00"}


def _put(api_client, headers, **changes):
    return api_client.put(
        CONFIG,
        json={"calculationMode": "MANUAL", "manualTimes": {**GOOD, **changes}},
        headers=headers,
    )


def test_times_in_order_are_fine(api_client, auth_headers):
    assert _put(api_client, auth_headers).status_code == 200


@pytest.mark.parametrize(
    "changes,bad_field",
    [
        ({"zuhr": "05:00"}, "zuhr"),
        ({"asr": "12:15"}, "asr"),
        ({"maghrib": "15:00"}, "maghrib"),
        ({"isha": "18:00"}, "isha"),
        ({"isha": "18:30"}, "isha"),
        ({"isha": "05:30"}, "isha"),
    ],
)
def test_times_out_of_order_are_422(api_client, auth_headers, changes, bad_field):
    body = assert_error(_put(api_client, auth_headers, **changes), 422, "VALIDATION_ERROR")
    paths = [d["path"] for d in body["error"]["details"]]
    assert f"manualTimes.{bad_field}" in paths, paths


@pytest.mark.parametrize("isha", ["23:59", "00:30", "02:10"])
def test_isha_after_midnight_and_before_fajr_is_fine(api_client, auth_headers, isha):
    """In high latitudes in summer Isha can fall after midnight."""
    resp = _put(api_client, auth_headers, isha=isha)
    assert resp.status_code == 200, resp.text
