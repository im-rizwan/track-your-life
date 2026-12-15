"""Latitude or longitude of exactly 0 is a real location (API check row 23).

Someone on the equator or the Greenwich meridian must not be told their
location isn't set.
"""

import pytest

from utils.assertions import assert_success

pytestmark = pytest.mark.prayer_times

CONFIG_ENDPOINT = "/api/v1/prayer-times/config"


@pytest.mark.parametrize(
    "latitude,longitude",
    [(0, 0), (0, 32.58), (51.48, 0)],
    ids=["null-island", "equator", "greenwich"],
)
def test_calculated_mode_accepts_zero_coordinates(api_client, auth_headers, latitude, longitude):
    resp = api_client.put(
        "/api/v1/users/profile",
        json={"latitude": latitude, "longitude": longitude},
        headers=auth_headers,
    )
    assert_success(resp)

    resp = api_client.put(
        CONFIG_ENDPOINT,
        json={"calculationMode": "AUTOMATIC", "apiMethod": "MWL"},
        headers=auth_headers,
    )
    body = assert_success(resp)
    assert body["data"]["calculationMode"] == "AUTOMATIC"
