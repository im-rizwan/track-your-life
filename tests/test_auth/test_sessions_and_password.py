"""Tests for sessions, change-password, immediate access-token revocation and
the two-step (reset token) password reset."""

import pytest

from utils.assertions import (
    assert_error,
    assert_success,
    assert_unauthorized,
    assert_validation_error,
)
from utils.db import get_latest_otp

pytestmark = pytest.mark.auth

SESSIONS = "/api/v1/auth/sessions"
CHANGE_PASSWORD = "/api/v1/auth/password"
VERIFY_RESET_OTP = "/api/v1/auth/verify-reset-otp"


def bearer(access_token):
    return {"Authorization": f"Bearer {access_token}"}


def second_session(api_client, user):
    """Log in again to create a second session; returns the tokens."""
    return assert_success(api_client.login(user["email"], user["password"]))["data"]["tokens"]


class TestLogoutAllRevokesAccessTokens:
    def test_access_token_dies_immediately(self, api_client, registered_user):
        headers = bearer(registered_user["tokens"]["accessToken"])
        assert_success(api_client.get_session(headers))

        assert_success(api_client.logout_all(headers))

        body = assert_unauthorized(api_client.get_session(headers))
        assert body["error"]["code"] == "SESSION_REVOKED"

    def test_other_devices_access_tokens_die_too(self, api_client, registered_user):
        other = second_session(api_client, registered_user)
        assert_success(api_client.get_session(bearer(other["accessToken"])))

        api_client.logout_all(bearer(registered_user["tokens"]["accessToken"]))

        assert_unauthorized(api_client.get_session(bearer(other["accessToken"])))
        assert_unauthorized(api_client.refresh(other["refreshToken"]))

    def test_can_log_in_again_afterwards(self, api_client, registered_user):
        api_client.logout_all(bearer(registered_user["tokens"]["accessToken"]))
        tokens = second_session(api_client, registered_user)
        assert_success(api_client.get_session(bearer(tokens["accessToken"])))

    def test_refresh_after_logout_all_issues_nothing(self, api_client, registered_user):
        api_client.logout_all(bearer(registered_user["tokens"]["accessToken"]))
        assert_unauthorized(api_client.refresh(registered_user["tokens"]["refreshToken"]))

    def test_user_payload_never_exposes_token_version(self, api_client, registered_user):
        body = assert_success(api_client.get_session(bearer(registered_user["tokens"]["accessToken"])))
        assert "tokenVersion" not in body["data"]
        assert "password" not in body["data"]


class TestChangePassword:
    def test_requires_auth(self, api_client):
        resp = api_client.put(CHANGE_PASSWORD, json={"currentPassword": "x", "newPassword": "NewP@ss123"})
        assert_unauthorized(resp)

    def test_success_returns_working_session(self, api_client, registered_user):
        headers = bearer(registered_user["tokens"]["accessToken"])
        body = assert_success(api_client.put(
            CHANGE_PASSWORD, headers=headers,
            json={"currentPassword": registered_user["password"], "newPassword": "NewP@ss123"},
        ))
        tokens = body["data"]["tokens"]
        assert "password" not in body["data"]["user"]
        assert_success(api_client.get_session(bearer(tokens["accessToken"])))

    def test_old_password_stops_working_new_one_works(self, api_client, registered_user):
        api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]),
            json={"currentPassword": registered_user["password"], "newPassword": "NewP@ss123"},
        )
        assert_unauthorized(api_client.login(registered_user["email"], registered_user["password"]))
        assert_success(api_client.login(registered_user["email"], "NewP@ss123"))

    def test_all_previous_sessions_are_revoked(self, api_client, registered_user):
        other = second_session(api_client, registered_user)
        old_access = registered_user["tokens"]["accessToken"]

        assert_success(api_client.put(
            CHANGE_PASSWORD, headers=bearer(old_access),
            json={"currentPassword": registered_user["password"], "newPassword": "NewP@ss123"},
        ))

        assert_unauthorized(api_client.get_session(bearer(old_access)))
        assert_unauthorized(api_client.get_session(bearer(other["accessToken"])))
        assert_unauthorized(api_client.refresh(other["refreshToken"]))

    def test_wrong_current_password_is_403(self, api_client, registered_user):
        resp = api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]),
            json={"currentPassword": "Wr0ng@Pass!", "newPassword": "NewP@ss123"},
        )
        assert_error(resp, 403, "INVALID_PASSWORD")

    def test_same_password_rejected(self, api_client, registered_user):
        resp = api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]),
            json={"currentPassword": registered_user["password"], "newPassword": registered_user["password"]},
        )
        assert_error(resp, 422, "PASSWORD_UNCHANGED")

    def test_weak_new_password_rejected(self, api_client, registered_user):
        resp = api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]),
            json={"currentPassword": registered_user["password"], "newPassword": "short"},
        )
        assert_validation_error(resp)

    def test_new_password_over_72_bytes_rejected(self, api_client, registered_user):
        resp = api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]),
            json={"currentPassword": registered_user["password"], "newPassword": "Aa1!" + "x" * 69},
        )
        assert_validation_error(resp)

    def test_missing_fields_rejected(self, api_client, registered_user):
        resp = api_client.put(
            CHANGE_PASSWORD, headers=bearer(registered_user["tokens"]["accessToken"]), json={},
        )
        assert_validation_error(resp)


class TestSessions:
    def test_requires_auth(self, api_client):
        assert_unauthorized(api_client.get(SESSIONS))
        assert_unauthorized(api_client.delete(f"{SESSIONS}/abc"))

    def test_lists_sessions_and_marks_current(self, api_client, registered_user):
        other = second_session(api_client, registered_user)

        body = assert_success(api_client.get(
            SESSIONS, headers=bearer(registered_user["tokens"]["accessToken"])
        ))
        sessions = body["data"]
        assert len(sessions) == 2
        assert sum(1 for s in sessions if s["current"]) == 1

        # The other device's view marks a different session as current
        body2 = assert_success(api_client.get(SESSIONS, headers=bearer(other["accessToken"])))
        current_a = next(s["id"] for s in sessions if s["current"])
        current_b = next(s["id"] for s in body2["data"] if s["current"])
        assert current_a != current_b

    def test_session_fields_and_no_secrets(self, api_client, registered_user):
        body = assert_success(api_client.get(
            SESSIONS, headers=bearer(registered_user["tokens"]["accessToken"])
        ))
        session = body["data"][0]
        assert set(session) == {
            "id", "deviceName", "appVersion", "userAgent", "ipAddress",
            "createdAt", "lastUsedAt", "current",
        }
        assert registered_user["tokens"]["refreshToken"] not in str(body)

    def test_session_id_is_stable_across_refresh(self, api_client, registered_user):
        tokens = registered_user["tokens"]
        before = assert_success(api_client.get(SESSIONS, headers=bearer(tokens["accessToken"])))
        sid = next(s["id"] for s in before["data"] if s["current"])

        new = assert_success(api_client.refresh(tokens["refreshToken"]))["data"]
        after = assert_success(api_client.get(SESSIONS, headers=bearer(new["accessToken"])))
        assert next(s["id"] for s in after["data"] if s["current"]) == sid
        assert len(after["data"]) == 1

    def test_revoke_other_session_takes_effect_immediately(self, api_client, registered_user):
        mine = bearer(registered_user["tokens"]["accessToken"])
        other = second_session(api_client, registered_user)
        listing = assert_success(api_client.get(SESSIONS, headers=mine))["data"]
        other_id = next(s["id"] for s in listing if not s["current"])

        assert_success(api_client.delete(f"{SESSIONS}/{other_id}", headers=mine))

        body = assert_unauthorized(api_client.get_session(bearer(other["accessToken"])))
        assert body["error"]["code"] == "SESSION_REVOKED"
        assert_unauthorized(api_client.refresh(other["refreshToken"]))
        # my own session is untouched
        assert_success(api_client.get_session(mine))
        assert len(assert_success(api_client.get(SESSIONS, headers=mine))["data"]) == 1

    def test_revoke_current_session(self, api_client, registered_user):
        mine = bearer(registered_user["tokens"]["accessToken"])
        listing = assert_success(api_client.get(SESSIONS, headers=mine))["data"]
        my_id = next(s["id"] for s in listing if s["current"])

        assert_success(api_client.delete(f"{SESSIONS}/{my_id}", headers=mine))
        assert_unauthorized(api_client.get_session(mine))

    def test_unknown_session_is_404(self, api_client, registered_user):
        resp = api_client.delete(
            f"{SESSIONS}/does-not-exist", headers=bearer(registered_user["tokens"]["accessToken"])
        )
        assert_error(resp, 404, "SESSION_NOT_FOUND")

    def test_cannot_revoke_another_users_session(self, api_client, registered_user, db_connection):
        from utils.auth_helpers import create_verified_user
        other_user = create_verified_user(api_client, db_connection)
        theirs = bearer(other_user["tokens"]["accessToken"])
        their_id = assert_success(api_client.get(SESSIONS, headers=theirs))["data"][0]["id"]

        resp = api_client.delete(
            f"{SESSIONS}/{their_id}", headers=bearer(registered_user["tokens"]["accessToken"])
        )
        assert_error(resp, 404, "SESSION_NOT_FOUND")
        assert_success(api_client.get_session(theirs))

    def test_logout_removes_session_from_list(self, api_client, registered_user):
        other = second_session(api_client, registered_user)
        api_client.logout(other["refreshToken"])
        listing = assert_success(api_client.get(
            SESSIONS, headers=bearer(registered_user["tokens"]["accessToken"])
        ))["data"]
        assert len(listing) == 1


class TestDeviceNames:
    """Readable device names in the sessions list, derived from the User-Agent."""

    def _login_as(self, api_client, user, user_agent):
        resp = api_client.post(
            "/api/v1/auth/login",
            json={"email": user["email"], "password": user["password"]},
            headers={"User-Agent": user_agent},
        )
        return assert_success(resp)["data"]["tokens"]

    def _names_for(self, api_client, user, tokens):
        listing = assert_success(api_client.get(SESSIONS, headers=bearer(tokens["accessToken"])))
        return {s["id"]: s for s in listing["data"]}

    @pytest.mark.parametrize(
        "user_agent,device_name,app_version",
        [
            ("Muhasabah/1.0 (iPhone; iOS 18)", "iPhone · iOS 18", "1.0"),
            ("Muhasabah/1.2.3 (Pixel 8; Android 15)", "Pixel 8 · Android 15", "1.2.3"),
            (
                "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) "
                "Chrome/120.0.0.0 Safari/537.36",
                "Chrome on Windows",
                None,
            ),
            (
                "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) "
                "Chrome/120.0.0.0 Safari/537.36 Edg/120.0.0.0",
                "Edge on Windows",
                None,
            ),
            (
                "Mozilla/5.0 (iPhone; CPU iPhone OS 17_2 like Mac OS X) AppleWebKit/605.1.15 "
                "(KHTML, like Gecko) Version/17.2 Mobile/15E148 Safari/604.1",
                "Safari on iOS",
                None,
            ),
            (
                "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:121.0) Gecko/20100101 Firefox/121.0",
                "Firefox on macOS",
                None,
            ),
            ("okhttp/4.12.0", "Unknown device", None),
            ("curl/8.4.0", "Unknown device", None),
        ],
    )
    def test_device_name(self, api_client, registered_user, user_agent, device_name, app_version):
        # Log in with the user agent under test; it's the newest session
        tokens = self._login_as(api_client, registered_user, user_agent)
        sessions = self._names_for(api_client, registered_user, tokens)
        newest = max(sessions.values(), key=lambda s: s["createdAt"])
        assert newest["deviceName"] == device_name
        assert newest["appVersion"] == app_version
        assert newest["userAgent"] == user_agent

    def test_oversized_user_agent_is_truncated_safely(self, api_client, registered_user):
        tokens = self._login_as(api_client, registered_user, "Muhasabah/1.0 (" + "A" * 500 + "; iOS 18)")
        sessions = self._names_for(api_client, registered_user, tokens)
        newest = max(sessions.values(), key=lambda s: s["createdAt"])
        assert len(newest["userAgent"]) <= 255
        assert isinstance(newest["deviceName"], str) and newest["deviceName"]

    def test_user_agent_updates_on_refresh(self, api_client, registered_user):
        tokens = self._login_as(api_client, registered_user, "Muhasabah/1.0 (iPhone; iOS 17)")
        resp = api_client.post(
            "/api/v1/auth/refresh",
            json={"refreshToken": tokens["refreshToken"]},
            headers={"User-Agent": "Muhasabah/1.1 (iPhone; iOS 18)"},
        )
        new = assert_success(resp)["data"]
        sessions = self._names_for(api_client, registered_user, new)
        assert any(
            s["deviceName"] == "iPhone · iOS 18" and s["appVersion"] == "1.1" and s["current"]
            for s in sessions.values()
        )


class TestTwoStepPasswordReset:
    def _request_code(self, api_client, db_connection, email):
        api_client.forgot_password(email)
        db_connection.commit()
        return get_latest_otp(db_connection, email, "PASSWORD_RESET")

    def test_verify_then_reset_with_token(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        otp = self._request_code(api_client, db_connection, email)

        data = assert_success(api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp}))["data"]
        assert data["expiresInSeconds"] == 600

        body = assert_success(api_client.post(
            "/api/v1/auth/reset-password",
            json={"resetToken": data["resetToken"], "newPassword": "NewP@ss123"},
        ))
        tokens = body["data"]["tokens"]
        assert_success(api_client.get_session(bearer(tokens["accessToken"])))
        assert_success(api_client.login(email, "NewP@ss123"))

    def test_wrong_code_rejected(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        otp = self._request_code(api_client, db_connection, email)
        wrong = "000000" if otp != "000000" else "111111"
        assert_validation_error(api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": wrong}))

    def test_unknown_email_looks_like_wrong_code(self, api_client):
        resp = api_client.post(VERIFY_RESET_OTP, json={"email": "nobody@nowhere.com", "otp": "123456"})
        body = assert_validation_error(resp)
        assert "Invalid" in body["error"]["message"]

    def test_code_is_consumed_by_verification(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        otp = self._request_code(api_client, db_connection, email)
        assert_success(api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp}))

        # Same code can't be verified again, nor used for the single-step reset
        assert_validation_error(api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp}))
        assert_validation_error(api_client.reset_password(email, otp, "NewP@ss123"))

    def test_reset_token_is_single_use(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        otp = self._request_code(api_client, db_connection, email)
        token = assert_success(
            api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp})
        )["data"]["resetToken"]

        assert_success(api_client.post(
            "/api/v1/auth/reset-password", json={"resetToken": token, "newPassword": "NewP@ss123"}
        ))
        resp = api_client.post(
            "/api/v1/auth/reset-password", json={"resetToken": token, "newPassword": "Other@pass1"}
        )
        assert_error(resp, 422, "INVALID_RESET_TOKEN")
        # and the password from the second attempt was NOT applied
        assert_unauthorized(api_client.login(email, "Other@pass1"))

    def test_garbage_token_rejected(self, api_client):
        resp = api_client.post(
            "/api/v1/auth/reset-password", json={"resetToken": "not-a-jwt", "newPassword": "NewP@ss123"}
        )
        assert_error(resp, 422, "INVALID_RESET_TOKEN")

    def test_reset_token_is_not_an_access_token(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        otp = self._request_code(api_client, db_connection, email)
        token = assert_success(
            api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp})
        )["data"]["resetToken"]
        assert_unauthorized(api_client.get_session(bearer(token)))

    def test_access_token_is_not_a_reset_token(self, api_client, registered_user):
        resp = api_client.post(
            "/api/v1/auth/reset-password",
            json={"resetToken": registered_user["tokens"]["accessToken"], "newPassword": "NewP@ss123"},
        )
        assert_error(resp, 422, "INVALID_RESET_TOKEN")

    def test_must_provide_token_or_email_and_otp(self, api_client):
        assert_validation_error(api_client.post(
            "/api/v1/auth/reset-password", json={"newPassword": "NewP@ss123"}
        ))
        assert_validation_error(api_client.post(
            "/api/v1/auth/reset-password", json={"email": "a@b.com", "newPassword": "NewP@ss123"}
        ))

    def test_reset_with_token_revokes_existing_sessions(self, api_client, registered_user, db_connection):
        email = registered_user["email"]
        old = registered_user["tokens"]
        otp = self._request_code(api_client, db_connection, email)
        token = assert_success(
            api_client.post(VERIFY_RESET_OTP, json={"email": email, "otp": otp})
        )["data"]["resetToken"]
        assert_success(api_client.post(
            "/api/v1/auth/reset-password", json={"resetToken": token, "newPassword": "NewP@ss123"}
        ))
        assert_unauthorized(api_client.get_session(bearer(old["accessToken"])))
        assert_unauthorized(api_client.refresh(old["refreshToken"]))
