-- Users of the database, one for each part. Each part can open only its own tables.
-- Passwords are set by `migrate` from the environment, never written in a file.
DO $$
DECLARE part text;
BEGIN
  FOREACH part IN ARRAY ARRAY['accounts_app','vault_app','catalogue_app','mail_app','platform_app'] LOOP
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = part) THEN
      EXECUTE format('CREATE ROLE %I LOGIN', part);
    END IF;
  END LOOP;
END $$;

-- The platform schema itself is made by the migrate command, which keeps its list there.

-- Strict limits (codes, passwords, emails, sign-ups), shared by every copy of the server.
-- UNLOGGED: quicker, and may be lost in a crash.
CREATE UNLOGGED TABLE platform.rate_limit (
  key_hash     bytea NOT NULL,        -- keyed hash of the account, email or address, never the thing itself
  window_start timestamptz NOT NULL,
  used         int NOT NULL,
  PRIMARY KEY (key_hash, window_start)
);
CREATE INDEX ON platform.rate_limit (window_start);

-- Changed after a restore from a backup, so that devices read everything again.
CREATE TABLE platform.meta (
  one        boolean PRIMARY KEY DEFAULT true CHECK (one),
  generation uuid NOT NULL DEFAULT gen_random_uuid()
);
INSERT INTO platform.meta DEFAULT VALUES;

CREATE TABLE platform.job_run (
  job        text PRIMARY KEY,
  last_ok_at timestamptz,
  last_error text
);

-- What a restore from a backup must not undo. Written in the same step as each change it describes.
-- Rows stay for eight days, one more than the oldest copy that may be restored.
CREATE TABLE platform.journal (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  user_id    text NOT NULL,           -- no foreign key: it has to outlive the account
  kind       text NOT NULL CHECK (kind IN ('account_deleted','vault_removed','removal_stopped','vault_put',
                                           'password_changed','email_changed')),
  state      jsonb NOT NULL DEFAULT '{}',   -- the row as it is afterwards: wrapped keys and hashes, never an entry
  created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX ON platform.journal (created_at);

GRANT USAGE ON SCHEMA platform TO platform_app, accounts_app, vault_app, mail_app;
GRANT SELECT, INSERT, UPDATE, DELETE ON platform.rate_limit TO platform_app;
GRANT SELECT, INSERT, UPDATE ON platform.job_run TO platform_app, accounts_app, vault_app, mail_app;
GRANT SELECT (created_at), DELETE ON platform.journal TO platform_app;

-- The one way to write in the journal. It keeps only what a restore needs: of a vault's locked keys, a
-- password's hash and an email, just the newest. So an old recovery code or an old password can't be
-- tried on what lies here.
CREATE FUNCTION platform.note(who text, what text, present jsonb) RETURNS void
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE before jsonb;
BEGIN
  IF what IN ('vault_put','password_changed','email_changed') THEN
    SELECT state INTO before FROM platform.journal WHERE user_id = who AND kind = what ORDER BY id DESC LIMIT 1;
    DELETE FROM platform.journal WHERE user_id = who AND kind = what;
  END IF;
  IF what = 'vault_put' THEN
    -- The account key before this one, locked with this one. A restore may bring back records that need
    -- it. It opens nothing for anyone who doesn't hold the present key.
    present := present || jsonb_build_object('last_wrap', coalesce(nullif(present->'previous_wrap', 'null'), before->'last_wrap', 'null'));
  END IF;
  IF what = 'vault_removed' THEN
    DELETE FROM platform.journal WHERE user_id = who AND kind = 'vault_put';
  END IF;
  INSERT INTO platform.journal (user_id, kind, state) VALUES (who, what, present);
END $$;
REVOKE ALL ON FUNCTION platform.note(text, text, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.note(text, text, jsonb) TO accounts_app, vault_app;
GRANT SELECT ON platform.meta TO platform_app, vault_app;
