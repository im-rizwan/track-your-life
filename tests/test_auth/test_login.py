"""Tests for POST /api/v1/auth/login."""

import pytest
from concurrent.futures import ThreadPoolExecutor

from utils.auth_helpers import unique_email
from utils.db import get_latest_otp
from utils.assertions import (
    assert_success,
    assert_unauthorized,
    assert_validation_error,
)

pytestmark = pytest.mark.auth


class TestLoginSuccess:
    """Successful login scenarios."""

    def test_login_with_valid_credentials_returns_200(self, api_client, registered_user):
        """Login with correct email and password returns 200."""
        resp = api_client.login(registered_user["email"], registered_user["password"])
        assert_success(resp)

    def test_login_returns_user_and_tokens(self, api_client, registered_user):
        """Successful login returns user object and tokens."""
        resp = api_client.login(registered_user["email"], registered_user["password"])
        body = assert_success(resp)

        data = body["data"]
        assert "user" in data
        assert "tokens" in data
        assert "accessToken" in data["tokens"]
        assert "refreshToken" in data["tokens"]

    def test_login_user_excludes_password(self, api_client, registered_user):
        """Returned user object does not contain the password field."""
        resp = api_client.login(registered_user["email"], registered_user["password"])
        body = assert_success(resp)

        assert "password" not in body["data"]["user"]

    def test_login_email_case_insensitive(self, api_client, registered_user):
        """Login works with different email casing."""
        resp = api_client.login(
            registered_user["email"].upper(), registered_user["password"]
        )
        assert_success(resp)


class TestLoginFailure:
    """Failed login scenarios."""

    def test_login_wrong_password_returns_401(self, api_client, registered_user):
        """Incorrect password returns 401."""
        resp = api_client.login(registered_user["email"], "Wr0ng@Pass!")
        assert_unauthorized(resp)

    def test_login_nonexistent_email_returns_401(self, api_client):
        """Login with an email that does not exist returns 401."""
        resp = api_client.login("nobody@nowhere.com", "Test@12345")
        assert_unauthorized(resp)

    def test_login_unverified_email_returns_401(self, api_client, unverified_user):
        """Login with an unverified email returns 401."""
        resp = api_client.login(unverified_user["email"], unverified_user["password"])
        assert_unauthorized(resp)

    def test_login_unverified_email_message(self, api_client, unverified_user):
        """Login with unverified email mentions email verification."""
        resp = api_client.login(unverified_user["email"], unverified_user["password"])
        body = assert_unauthorized(resp)
        assert "verify" in body["error"]["message"].lower()


class TestLoginErrorCodes:
    """Machine-readable error codes, and no account-state leak before the password."""

    def test_wrong_password_code(self, api_client, registered_user):
        resp = api_client.login(registered_user["email"], "Wr0ng@Pass!")
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "INVALID_CREDENTIALS"

    def test_unknown_email_code(self, api_client):
        resp = api_client.login("nobody@nowhere.com", "Test@12345")
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "INVALID_CREDENTIALS"

    def test_unverified_email_correct_password_code(self, api_client, unverified_user):
        """Correct password + unverified email -> EMAIL_NOT_VERIFIED."""
        resp = api_client.login(unverified_user["email"], unverified_user["password"])
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "EMAIL_NOT_VERIFIED"

    def test_unverified_email_wrong_password_reveals_nothing(self, api_client, unverified_user):
        """Wrong password for an unverified account must look like any other
        failed login, not reveal that the account exists and is unverified."""
        resp = api_client.login(unverified_user["email"], "Wr0ng@Pass!")
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "INVALID_CREDENTIALS"
        assert "verify" not in body["error"]["message"].lower()

    def test_deactivated_account_correct_password_code(
        self, api_client, registered_user, db_connection
    ):
        cur = db_connection.cursor()
        cur.execute('UPDATE "User" SET "isActive" = false WHERE email = %s', (registered_user["email"],))
        db_connection.commit()
        cur.close()

        resp = api_client.login(registered_user["email"], registered_user["password"])
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "ACCOUNT_DEACTIVATED"

        # Wrong password must not reveal deactivation
        resp = api_client.login(registered_user["email"], "Wr0ng@Pass!")
        body = assert_unauthorized(resp)
        assert body["error"]["code"] == "INVALID_CREDENTIALS"

    def test_fifth_wrong_password_requires_verification(self, api_client, registered_user):
        """Wrong passwords 1-4 are plain failures; the 5th switches to
        PASSWORD_RESET_REQUIRED."""
        for _ in range(4):
            body = assert_unauthorized(api_client.login(registered_user["email"], "Wr0ng@Pass!"))
            assert body["error"]["code"] == "INVALID_CREDENTIALS"
        body = assert_unauthorized(api_client.login(registered_user["email"], "Wr0ng@Pass!"))
        assert body["error"]["code"] == "PASSWORD_RESET_REQUIRED"


class TestLoginVerificationAfterFailures:
    """After 5 wrong passwords: verify by email and choose a new password."""

    def _fail(self, api_client, email, times):
        for _ in range(times):
            api_client.login(email, "Wr0ng@Pass!")

    def test_code_is_emailed_automatically(self, api_client, registered_user, db_connection):
        db_connection.commit()
        before = get_latest_otp(db_connection, registered_user["email"], "PASSWORD_RESET")
        assert before is None

        self._fail(api_client, registered_user["email"], 5)

        db_connection.commit()
        assert get_latest_otp(db_connection, registered_user["email"], "PASSWORD_RESET") is not None

    def test_no_code_before_the_threshold(self, api_client, registered_user, db_connection):
        self._fail(api_client, registered_user["email"], 4)
        db_connection.commit()
        assert get_latest_otp(db_connection, registered_user["email"], "PASSWORD_RESET") is None

    def test_correct_password_is_refused_while_verification_is_required(
        self, api_client, registered_user
    ):
        self._fail(api_client, registered_user["email"], 5)
        body = assert_unauthorized(
            api_client.login(registered_user["email"], registered_user["password"])
        )
        assert body["error"]["code"] == "PASSWORD_RESET_REQUIRED"

    def test_refused_attempts_do_not_send_more_emails(
        self, api_client, registered_user, db_connection
    ):
        self._fail(api_client, registered_user["email"], 5)
        db_connection.commit()
        first = get_latest_otp(db_connection, registered_user["email"], "PASSWORD_RESET")

        self._fail(api_client, registered_user["email"], 6)
        db_connection.commit()
        assert get_latest_otp(db_connection, registered_user["email"], "PASSWORD_RESET") == first

    def test_verifying_by_email_and_resetting_clears_it(
        self, api_client, registered_user, db_connection
    ):
        email = registered_user["email"]
        self._fail(api_client, email, 5)
        db_connection.commit()
        otp = get_latest_otp(db_connection, email, "PASSWORD_RESET")

        # The code emailed automatically works for the normal reset flow
        token = assert_success(
            api_client.post("/api/v1/auth/verify-reset-otp", json={"email": email, "otp": otp})
        )["data"]["resetToken"]
        body = assert_success(api_client.post(
            "/api/v1/auth/reset-password", json={"resetToken": token, "newPassword": "NewP@ss123"}
        ))
        assert body["data"]["tokens"]["accessToken"]

        # Signing in works again immediately, and the old failures are gone
        assert_success(api_client.login(email, "NewP@ss123"))
        self._fail(api_client, email, 4)
        assert_success(api_client.login(email, "NewP@ss123"))

    def test_successful_login_forgets_earlier_typos(self, api_client, registered_user):
        email = registered_user["email"]
        self._fail(api_client, email, 4)
        assert_success(api_client.login(email, registered_user["password"]))
        # 4 more typos would have crossed the line if the first 4 still counted
        self._fail(api_client, email, 4)
        body = assert_unauthorized(api_client.login(email, "Wr0ng@Pass!"))
        assert body["error"]["code"] == "PASSWORD_RESET_REQUIRED"

    def test_unknown_email_behaves_identically(self, api_client):
        """No difference in codes between a real account and an unknown email,
        so the response can't be used to discover which emails have accounts."""
        email = unique_email()
        codes = []
        for _ in range(7):
            body = assert_unauthorized(api_client.login(email, "Wr0ng@Pass!"))
            codes.append(body["error"]["code"])
        assert codes == ["INVALID_CREDENTIALS"] * 4 + ["PASSWORD_RESET_REQUIRED"] * 3

    def test_other_accounts_are_not_affected(self, api_client, registered_user, db_connection):
        """Failures on one account don't affect another one."""
        from utils.auth_helpers import create_verified_user

        other = create_verified_user(api_client, db_connection)
        self._fail(api_client, registered_user["email"], 5)
        assert_success(api_client.login(other["email"], other["password"]))


class TestLoginAccountLocking:
    """Refusing passwords after repeated failures."""

    def test_login_locked_after_5_failed_attempts(self, api_client, registered_user):
        """Account is locked after 5 consecutive wrong-password attempts."""
        email = registered_user["email"]

        for _ in range(5):
            api_client.login(email, "Wr0ng@Pass!")

        # 6th attempt should indicate lockout
        resp = api_client.login(email, "Wr0ng@Pass!")
        body = assert_unauthorized(resp)
        assert "locked" in body["error"]["message"].lower() or \
               "too many" in body["error"]["message"].lower()

    def test_login_locked_even_with_correct_password(self, api_client, registered_user):
        """After lockout, even correct password is rejected."""
        email = registered_user["email"]
        password = registered_user["password"]

        for _ in range(5):
            api_client.login(email, "Wr0ng@Pass!")

        resp = api_client.login(email, password)
        assert_unauthorized(resp)

    def test_login_failed_attempt_error_message(self, api_client, registered_user):
        """Wrong password gives a generic 'invalid credentials' message (no info leak)."""
        resp = api_client.login(registered_user["email"], "Wr0ng@Pass!")
        body = assert_unauthorized(resp)
        message = body["error"]["message"].lower()
        assert "invalid" in message or "incorrect" in message


class TestLoginConcurrency:
    """Concurrent token issuance for the same account."""

    def test_concurrent_logins_all_succeed_with_distinct_tokens(
        self, api_client, registered_user
    ):
        """10 parallel logins with the same valid credentials, all within the same
        wall-clock second, must all succeed — each a legitimate independent session
        (e.g. multiple devices logging in near-simultaneously). Regression test:
        generateRefreshToken() previously signed {userId, email} with no random
        claim, so two tokens issued for the same user in the same second were
        byte-identical, colliding on RefreshToken.token's unique constraint and
        causing spurious 409s for what should be independent successful logins."""
        email = registered_user["email"]
        password = registered_user["password"]

        def attempt():
            return api_client.login(email, password)

        with ThreadPoolExecutor(max_workers=10) as pool:
            responses = list(pool.map(lambda _: attempt(), range(10)))

        status_codes = [r.status_code for r in responses]
        assert status_codes.count(200) == 10, f"Expected all ten 200s, got: {status_codes}"

        tokens = [r.json()["data"]["tokens"]["refreshToken"] for r in responses]
        assert len(set(tokens)) == 10, "Expected ten distinct refresh tokens, got duplicates"

    def test_concurrent_wrong_password_attempts_never_500(self, api_client, registered_user):
        """10 parallel wrong-password attempts (racing the failed-attempt counter
        and potentially crossing the lockout threshold mid-flight) must never 500."""
        email = registered_user["email"]

        def attempt():
            return api_client.login(email, "Wr0ng@Pass!")

        with ThreadPoolExecutor(max_workers=10) as pool:
            responses = list(pool.map(lambda _: attempt(), range(10)))

        status_codes = [r.status_code for r in responses]
        assert 500 not in status_codes, f"Got a 500 in concurrent login attempts: {status_codes}"
        assert all(c == 401 for c in status_codes), f"Expected all 401s, got: {status_codes}"


class TestLoginInputValidation:
    """Input validation for login endpoint."""

    def test_login_missing_email(self, api_client):
        """Missing email returns 422."""
        resp = api_client.post("/api/v1/auth/login", json={"password": "Test@12345"})
        assert_validation_error(resp)

    def test_login_missing_password(self, api_client):
        """Missing password returns 422."""
        resp = api_client.post("/api/v1/auth/login", json={"email": unique_email()})
        assert_validation_error(resp)

    def test_login_empty_body(self, api_client):
        """Empty body returns 422."""
        resp = api_client.post("/api/v1/auth/login", json={})
        assert_validation_error(resp)
