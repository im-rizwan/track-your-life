"""Age can be cleared from the profile, since it's optional (QA finding)."""

import pytest

from utils.assertions import assert_success, assert_validation_error

pytestmark = pytest.mark.users

PROFILE_URL = "/api/v1/users/profile"


def test_age_can_be_cleared_with_null(api_client, auth_headers):
    assert_success(api_client.put(PROFILE_URL, json={"age": 30}, headers=auth_headers))
    data = assert_success(api_client.put(PROFILE_URL, json={"age": None}, headers=auth_headers))["data"]
    assert data["age"] is None
    again = assert_success(api_client.get(PROFILE_URL, headers=auth_headers))["data"]
    assert again["age"] is None


def test_leaving_age_out_keeps_it(api_client, auth_headers):
    assert_success(api_client.put(PROFILE_URL, json={"age": 41}, headers=auth_headers))
    data = assert_success(api_client.put(PROFILE_URL, json={"displayName": "Name Only"}, headers=auth_headers))["data"]
    assert data["age"] == 41


@pytest.mark.parametrize("bad", [0, -1, "thirty", 30.5])
def test_bad_ages_are_still_refused(api_client, auth_headers, bad):
    assert_validation_error(api_client.put(PROFILE_URL, json={"age": bad}, headers=auth_headers))
