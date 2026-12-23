-- Only for tests: the names that the first server's tables have, so that its tests for signing in can
-- run against this server too (tests/conftest.py, TEST_GO_SERVER). Never part of a real database.
CREATE VIEW public."User" AS SELECT id, email, email_verified AS "isEmailVerified", active AS "isActive",
  token_version AS "tokenVersion", last_sign_in_at AS "lastLoginAt", password, created_at AS "createdAt" FROM accounts.account;
CREATE VIEW public."OtpToken" AS SELECT id, user_id AS "userId", code_hash AS token, purpose, used_at AS "usedAt",
  used_at IS NOT NULL AS "isUsed", expires_at AS "expiresAt", created_at AS "createdAt" FROM accounts.code;
CREATE VIEW public."RefreshToken" AS SELECT id, user_id AS "userId", expires_at AS "expiresAt" FROM accounts.session;
