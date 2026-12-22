"""Contract test: the user object returned by the API has exactly the fields
documented in the OpenAPI `User` schema (profile data and the onboarding flag
included), and never leaks secrets."""

import pytest

from utils.assertions import assert_success
from utils.factories import onboarding_payload

pytestmark = pytest.mark.auth

DOCUMENTED_USER_FIELDS = {
    "id", "email", "isEmailVerified", "isOnboarded", "displayName", "age", "birthDate", "timeAhead", "city",
    "country", "latitude", "longitude", "timezone", "isActive", "lastLoginAt",
    "createdAt", "updatedAt",
}


def bearer(tokens):
    return {"Authorization": f"Bearer {tokens['accessToken']}"}


class TestUserPayloadContract:
    def test_session_returns_documented_user_fields(self, api_client, registered_user):
        body = assert_success(api_client.get_session(bearer(registered_user["tokens"])))
        assert set(body["data"]) == DOCUMENTED_USER_FIELDS

    def test_login_returns_documented_user_fields(self, api_client, registered_user):
        body = assert_success(api_client.login(registered_user["email"], registered_user["password"]))
        assert set(body["data"]["user"]) == DOCUMENTED_USER_FIELDS

    def test_profile_reflects_onboarding_data(self, api_client, registered_user):
        headers = bearer(registered_user["tokens"])
        before = assert_success(api_client.get("/api/v1/users/profile", headers=headers))["data"]
        assert before["isOnboarded"] is False
        assert before["displayName"] is None

        payload = onboarding_payload(displayName="Ā'ishah", city="London", country="United Kingdom")
        assert_success(api_client.post("/api/v1/users/onboarding", json=payload, headers=headers))

        for url in ("/api/v1/users/profile", "/api/v1/auth/session"):
            data = assert_success(api_client.get(url, headers=headers))["data"]
            assert set(data) == DOCUMENTED_USER_FIELDS
            assert data["isOnboarded"] is True
            assert data["displayName"] == "Ā'ishah"
            assert data["city"] == "London"
            assert data["country"] == "United Kingdom"
            assert data["age"] == payload["age"]

    def test_no_secret_fields(self, api_client, registered_user):
        body = assert_success(api_client.get_session(bearer(registered_user["tokens"])))
        for secret in ("password", "tokenVersion"):
            assert secret not in body["data"]
