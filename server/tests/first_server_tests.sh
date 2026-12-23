#!/bin/bash
# Runs the first server's own tests for signing in, sessions, codes and limits against this server.
# They were written before it and don't know it, which is what makes them worth running.
#
#   TEST_DATABASE_URL   an empty database whose name ends in _test
#   TEST_GO_SERVER, TEST_GO_MIGRATE   the two built programs (go build -o … ./cmd/server ./cmd/migrate)
#
# Left out are tests of what no longer exists: a readable profile, and requests about readable entries.
set -e
cd "$(dirname "$0")/../../tests"
exec python -m pytest -q test_auth test_health test_users/test_email_change.py \
  test_cross_cutting/test_{malformed_requests,rate_limiting,security_headers,cors,404_handling}.py \
  --deselect test_auth/test_user_payload.py \
  --deselect test_users/test_email_change.py::TestEmailChangeConfirm::test_email_change_confirm_valid_otp_updates_email "$@"
