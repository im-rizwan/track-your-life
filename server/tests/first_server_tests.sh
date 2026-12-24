#!/bin/bash
# Runs the first server's own tests for signing in, sessions, codes and limits against this server.
# They were written before it and don't know it, which is what makes them worth running.
#
#   TEST_DATABASE_URL   an empty database whose name ends in _test
#   TEST_GO_SERVER, TEST_GO_MIGRATE   the two built programs (go build -o … ./cmd/server ./cmd/migrate)
#
# Left out are tests of what no longer exists: a readable profile, and requests about readable entries. And
# five that want a stranger to be told that an address has an account (internal/app/stranger_test.go). And two
# that want a code by email after five wrong passwords: with that, anybody could use up everyone's emails. And one that
# chooses a new password before the address is confirmed: until then there is no account, and they sign up again.
set -e
cd "$(dirname "$0")/../../tests"
exec python -m pytest -q test_auth test_health test_users/test_email_change.py \
  test_cross_cutting/test_{malformed_requests,rate_limiting,security_headers,cors,404_handling}.py \
  --deselect test_auth/test_user_payload.py \
  --deselect test_auth/test_login.py::TestLoginVerificationAfterFailures::test_code_is_emailed_automatically \
  --deselect test_auth/test_login.py::TestLoginVerificationAfterFailures::test_verifying_by_email_and_resetting_clears_it \
  --deselect test_auth/test_password_reset.py::TestResetPassword::test_reset_password_marks_unverified_email_verified \
  --deselect test_auth/test_register.py::TestRegisterDuplicate::test_register_duplicate_email_returns_409 \
  --deselect test_auth/test_register.py::TestRegisterDuplicate::test_register_duplicate_email_case_insensitive \
  --deselect test_auth/test_register.py::TestRegisterConcurrency::test_concurrent_duplicate_registrations_never_500 \
  --deselect test_auth/test_verify_email.py::TestVerifyEmailFailure::test_verify_email_already_verified_returns_409 \
  --deselect test_users/test_email_change.py::TestEmailChangeRequest::test_email_change_request_taken_email_returns_409 \
  --deselect test_users/test_email_change.py::TestEmailChangeConfirm::test_email_change_confirm_valid_otp_updates_email "$@"
