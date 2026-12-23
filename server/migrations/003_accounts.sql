-- While the old server runs, Accounts uses its four tables where they are, unchanged, so that both
-- servers accept the same passwords, codes and sessions. Prisma stays in charge of their shape.
GRANT USAGE ON SCHEMA public TO accounts_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON "User", "OtpToken", "FailedLoginAttempt", "RefreshToken" TO accounts_app;

CREATE SCHEMA accounts;

-- Failed sign-ins for emails that have no account, so that they are answered exactly like real ones.
CREATE UNLOGGED TABLE accounts.unknown_attempt (
  email_hash   bytea NOT NULL,        -- keyed hash, never the address
  attempted_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON accounts.unknown_attempt (email_hash, attempted_at);
CREATE INDEX ON accounts.unknown_attempt (attempted_at);

-- The one way to delete a person. In one step it also leaves the goodbye notice and the journal row.
-- The vault's nightly job uses it too, for deletions that had to wait, and has no other right here.
CREATE FUNCTION accounts.delete_user(who text) RETURNS boolean
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE address text;
BEGIN
  DELETE FROM public."User" WHERE id = who RETURNING email INTO address;
  IF address IS NULL THEN
    RETURN false;
  END IF;
  INSERT INTO mail.outbox (to_address, kind) VALUES (address, 'account_deleted');
  -- The earlier rows hold an email or a password's hash, and a restore needs only this last one.
  DELETE FROM platform.journal WHERE user_id = who;
  INSERT INTO platform.journal (user_id, kind) VALUES (who, 'account_deleted');
  RETURN true;
END $$;
REVOKE ALL ON FUNCTION accounts.delete_user(text) FROM PUBLIC;

GRANT USAGE ON SCHEMA accounts TO accounts_app, vault_app;
GRANT SELECT, INSERT, DELETE ON accounts.unknown_attempt TO accounts_app;
GRANT EXECUTE ON FUNCTION accounts.delete_user(text) TO accounts_app, vault_app;
