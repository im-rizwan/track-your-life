"""The date of birth and the switch for "The time ahead": optional, off until chosen."""

from datetime import date

import pytest

pytestmark = pytest.mark.users
URL = "/api/v1/users/profile"


def test_off_and_empty_at_first(api_client, auth_headers):
    user = api_client.get(URL, headers=auth_headers).json()["data"]
    assert user["birthDate"] is None and user["timeAhead"] is False


def test_turned_on_kept_and_cleared(api_client, auth_headers):
    r = api_client.put(URL, json={"birthDate": "1996-04-12", "timeAhead": True}, headers=auth_headers)
    assert r.status_code == 200, r.text
    assert r.json()["data"]["birthDate"].startswith("1996-04-12") and r.json()["data"]["timeAhead"] is True
    # An older app saves the profile without knowing about either
    user = api_client.put(URL, json={"displayName": "Aisha", "age": 30}, headers=auth_headers).json()["data"]
    assert user["birthDate"].startswith("1996-04-12") and user["timeAhead"] is True
    user = api_client.put(URL, json={"birthDate": None, "timeAhead": False}, headers=auth_headers).json()["data"]
    assert user["birthDate"] is None and user["timeAhead"] is False


@pytest.mark.parametrize("day", [f"{date.today().year - 5}-01-01", "1890-01-01", "1996-02-30", "12/04/1996", ""])
def test_dates_that_are_refused(api_client, auth_headers, day):
    assert api_client.put(URL, json={"birthDate": day}, headers=auth_headers).status_code == 422
