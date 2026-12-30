-- Somebody who has lost their key starts again, and gets a new key and a new recovery code on the same day. Their old
-- vault still waits 14 days. So until then an account can have a second vault beside it (internal/vault/beside.go).
--
-- It lies in the same tables. The user_id of a vault beside is the account's id, a plus sign and the vault's own id, and
-- account says whose it is. When the account's vault is erased, one beside it takes over its user_id, and the
-- rows in the other tables follow. For the server's version before this one, nothing has changed.
--
-- IF NOT EXISTS and IF EXISTS, because bringing back a copy from before this runs it too (internal/backup/join.go).

ALTER TABLE vault.vault ADD COLUMN IF NOT EXISTS account text NOT NULL GENERATED ALWAYS AS (split_part(user_id, '+', 1)) STORED;
ALTER TABLE vault.vault ADD COLUMN IF NOT EXISTS turn int NOT NULL DEFAULT 0;     -- 0 for the account's vault, and which of those beside it is next. From 1000 on they are from before it began to wait
ALTER TABLE vault.vault ADD COLUMN IF NOT EXISTS kept_until timestamptz;          -- of one beside: its own device stopped its erasing, and until then nobody asks again. It stays when it moves, for a restore
ALTER TABLE vault.vault DROP CONSTRAINT IF EXISTS vault_user_id_fkey, DROP CONSTRAINT IF EXISTS vault_account_fkey;
ALTER TABLE vault.vault ADD CONSTRAINT vault_account_fkey FOREIGN KEY (account) REFERENCES accounts.account(id) ON DELETE CASCADE;
CREATE INDEX IF NOT EXISTS vault_account ON vault.vault (account, turn);

ALTER TABLE vault.removal DROP CONSTRAINT IF EXISTS removal_user_id_fkey,
  ADD CONSTRAINT removal_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.record DROP CONSTRAINT IF EXISTS record_user_id_fkey,
  ADD CONSTRAINT record_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.older DROP CONSTRAINT IF EXISTS older_user_id_id_fkey,
  ADD CONSTRAINT older_user_id_id_fkey FOREIGN KEY (user_id, id) REFERENCES vault.record(user_id, id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.now DROP CONSTRAINT IF EXISTS now_user_id_fkey,
  ADD CONSTRAINT now_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.now_older DROP CONSTRAINT IF EXISTS now_older_user_id_fkey,
  ADD CONSTRAINT now_older_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.next DROP CONSTRAINT IF EXISTS next_user_id_fkey,
  ADD CONSTRAINT next_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.next_record DROP CONSTRAINT IF EXISTS next_record_user_id_fkey,
  ADD CONSTRAINT next_record_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.next(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.aside DROP CONSTRAINT IF EXISTS aside_user_id_fkey,
  ADD CONSTRAINT aside_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.aside_record DROP CONSTRAINT IF EXISTS aside_record_user_id_vault_key_fkey,
  ADD CONSTRAINT aside_record_user_id_vault_key_fkey FOREIGN KEY (user_id, vault_key) REFERENCES vault.aside(user_id, key_number) ON UPDATE CASCADE ON DELETE CASCADE;
ALTER TABLE vault.transfer DROP CONSTRAINT IF EXISTS transfer_user_id_fkey,
  ADD CONSTRAINT transfer_user_id_fkey FOREIGN KEY (user_id) REFERENCES vault.vault(user_id) ON UPDATE CASCADE ON DELETE CASCADE;

-- One email tells about all of an account's vaults that are to be erased on the same day, and Mail notes it for each.
ALTER TABLE vault.removal ADD COLUMN IF NOT EXISTS account text NOT NULL GENERATED ALWAYS AS (split_part(user_id, '+', 1)) STORED;
GRANT SELECT (account) ON vault.removal TO mail_app;

-- A new one began beside a vault that isn't waiting to be erased. So no other email has told the account's owner.
ALTER TABLE mail.outbox DROP CONSTRAINT IF EXISTS outbox_kind_check;
ALTER TABLE mail.outbox ADD CONSTRAINT outbox_kind_check CHECK (kind IN ('email_changed','account_deleted','account_deletion_waiting',
  'vault_removal_waiting','email_change_waiting','vault_put_back_waiting','removal_stopped','key_changed','began_beside'));

-- The journal: as in 001, and a vault that has moved to its account's place leaves no line behind under its earlier one.
-- Otherwise an old recovery code could be tried on what lies here.
CREATE OR REPLACE FUNCTION platform.note(who text, what text, present jsonb) RETURNS void
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE before jsonb;
BEGIN
  IF what = 'vault_put' THEN
    -- The way from each key to the one before it, for 8 days and the rest of the first of them, as long as a copy
    -- may be restored. After two new keys in a row a restore may bring
    -- back records of the first one. Each is locked with the key that came after, so it opens nothing alone.
    SELECT state INTO before FROM platform.journal WHERE kind = what AND (user_id = who OR split_part(user_id, '+', 1) = who AND state->'vault_id' = present->'vault_id')
      ORDER BY id DESC LIMIT 1;
    present := present || jsonb_build_object('wraps', (SELECT jsonb_agg(w ORDER BY (w->>'key_number')::int DESC) FROM (
      SELECT jsonb_build_object('key_number', present->'key_number', 'previous_wrap', present->'previous_wrap', 'since', (now() AT TIME ZONE 'UTC')::date) AS w
      UNION ALL SELECT w FROM jsonb_array_elements(coalesce(before->'wraps', '[]')) w
        WHERE w->'key_number' <> present->'key_number' AND (w->>'since')::date > (now() AT TIME ZONE 'UTC')::date - 9) every));
    DELETE FROM platform.journal WHERE kind = what AND split_part(user_id, '+', 1) = who AND state->'vault_id' = present->'vault_id';
  END IF;
  IF what IN ('vault_put','password_changed','email_changed','email_change_dropped') THEN
    DELETE FROM platform.journal WHERE user_id = who AND kind = what;
  END IF;
  IF what = 'vault_removed' THEN
    DELETE FROM platform.journal WHERE user_id = who AND kind = 'vault_put';
  END IF;
  INSERT INTO platform.journal (user_id, kind, state) VALUES (who, what, present);
END $$;

-- As in 002, and the lines about vaults beside go too.
CREATE OR REPLACE FUNCTION accounts.delete_user(gone text) RETURNS boolean
  LANGUAGE plpgsql SECURITY DEFINER SET search_path = pg_catalog, pg_temp
AS $$
DECLARE address text;
BEGIN
  DELETE FROM accounts.account WHERE id = gone RETURNING email INTO address;
  IF address IS NULL THEN
    RETURN false;
  END IF;
  DELETE FROM accounts.failed_sign_in WHERE who = gone;
  INSERT INTO mail.outbox (to_address, kind) VALUES (address, 'account_deleted');
  -- The earlier rows hold an email or a password's hash, and a restore needs only this last one.
  DELETE FROM platform.journal WHERE split_part(user_id, '+', 1) = gone;
  INSERT INTO platform.journal (user_id, kind) VALUES (gone, 'account_deleted');
  RETURN true;
END $$;
