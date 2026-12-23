-- Users of the database, one for each part. Each part can open only its own tables.
-- Passwords are set by `migrate` from the environment, never written in a file.
DO $$
DECLARE part text;
BEGIN
  FOREACH part IN ARRAY ARRAY['accounts_app','vault_app','catalogue_app','mail_app','platform_app','copies_app'] LOOP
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
  one            boolean PRIMARY KEY DEFAULT true CHECK (one),
  generation     uuid NOT NULL DEFAULT gen_random_uuid(),
  began          timestamptz NOT NULL DEFAULT now(),  -- when this generation did
  copy_wanted_at timestamptz,  -- since then a copy should be made soon, see cmd/backup
  copied_at      timestamptz,  -- only in a copy: when it was made. The server doesn't start on it until `backup` has made it ready
  joined_with    uuid          -- the generation of the database whose last changes a restore has taken over
);

-- What this database was before a restore brought it back, and what it knows of that. With it `backup restore` sees
-- when somebody first brought back a wrong copy, and when the journal has forgotten something that it would need.
CREATE TABLE platform.earlier_life (
  generation uuid PRIMARY KEY,
  began      timestamptz NOT NULL,
  until      timestamptz,  -- it still holds everything up to then
  joined     timestamptz,  -- and what people did up to then, but not their entries: a restore took it over
  CHECK (until IS NOT NULL OR joined IS NOT NULL)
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
  kind       text NOT NULL CHECK (kind IN ('account_deleted','vault_removed','vault_put','password_changed','email_changed','email_change_dropped')),
  state      jsonb NOT NULL DEFAULT '{}',   -- the row as it is afterwards: wrapped keys and hashes, never an entry
  created_at timestamptz NOT NULL DEFAULT clock_timestamp()  -- not now(): of two changes, the one that was saved later has the later time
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
  IF what = 'vault_put' THEN
    -- The way from each key to the one before it, for 8 days and the rest of the first of them, as long as a copy
    -- may be restored. After two new keys in a row a restore may bring
    -- back records of the first one. Each is locked with the key that came after, so it opens nothing alone.
    SELECT state INTO before FROM platform.journal WHERE user_id = who AND kind = what ORDER BY id DESC LIMIT 1;
    present := present || jsonb_build_object('wraps', (SELECT jsonb_agg(w ORDER BY (w->>'key_number')::int DESC) FROM (
      SELECT jsonb_build_object('key_number', present->'key_number', 'previous_wrap', present->'previous_wrap', 'since', (now() AT TIME ZONE 'UTC')::date) AS w
      UNION ALL SELECT w FROM jsonb_array_elements(coalesce(before->'wraps', '[]')) w
        WHERE w->'key_number' <> present->'key_number' AND (w->>'since')::date > (now() AT TIME ZONE 'UTC')::date - 9) every));
  END IF;
  IF what IN ('vault_put','password_changed','email_changed','email_change_dropped') THEN
    DELETE FROM platform.journal WHERE user_id = who AND kind = what;
  END IF;
  IF what = 'vault_removed' THEN
    DELETE FROM platform.journal WHERE user_id = who AND kind = 'vault_put';
  END IF;
  INSERT INTO platform.journal (user_id, kind, state) VALUES (who, what, present);
END $$;
REVOKE ALL ON FUNCTION platform.note(text, text, jsonb) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION platform.note(text, text, jsonb) TO accounts_app, vault_app;
GRANT SELECT ON platform.meta TO platform_app, vault_app;
GRANT UPDATE (copy_wanted_at) ON platform.meta TO vault_app;
